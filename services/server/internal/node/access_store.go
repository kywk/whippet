package node

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"

	"github.com/lib/pq"
	"github.com/whippet/whippet/services/server/internal/core"
)

type Principal struct {
	ID, TokenID     string
	DeploymentToken bool
}

type principalKey struct{}

func PrincipalFromContext(ctx context.Context) Principal {
	node, _ := ctx.Value(principalKey{}).(Principal)
	return node
}

func (p store) authorize(ctx context.Context, secret string, deploymentToken bool) (Principal, error) {
	if deploymentToken {
		node := Principal{DeploymentToken: true}
		var allowed bool
		err := p.db.QueryRowContext(ctx, `SELECT id,deployment_token_enabled FROM managers WHERE deployment_token_node`).Scan(&node.ID, &allowed)
		if errors.Is(err, sql.ErrNoRows) {
			return node, nil // The deployment token may enroll the deployment node.
		}
		if err == nil && !allowed {
			err = core.ErrNotFound
		}
		return node, err
	}
	if len(secret) != base64.RawURLEncoding.EncodedLen(32) {
		return Principal{}, core.ErrNotFound
	}
	digest := sha256.Sum256([]byte(secret))
	var node Principal
	err := p.db.QueryRowContext(ctx, `SELECT id,access_token_id FROM managers WHERE access_token_hash=$1`, digest[:]).Scan(&node.ID, &node.TokenID)
	return node, core.DBError(err)
}

func (p store) register(ctx context.Context, principal Principal, id string, capacity int, revision *string) error {
	if !principal.DeploymentToken {
		if id != principal.ID || principal.TokenID == "" {
			return core.ErrForbidden
		}
		return affected(p.db.ExecContext(ctx, `UPDATE managers SET capacity=$3,worker_revision=$4,last_seen_at=now()
 WHERE id=$1 AND access_token_id=$2 AND access_token_hash IS NOT NULL`, id, principal.TokenID, capacity, revision))
	}
	if principal.ID != "" && principal.ID != id {
		return core.ErrForbidden
	}
	return p.registerManager(ctx, id, capacity, revision)
}

func nodeSessionAuthorized(ctx context.Context, q core.QueryDB, s *Session, lock bool) (bool, error) {
	query := `SELECT id FROM managers WHERE id=$1 AND
 (CASE WHEN $2 THEN deployment_token_enabled ELSE access_token_id=NULLIF($3,'')::uuid AND access_token_hash IS NOT NULL END)`
	if lock {
		query += ` FOR SHARE`
	}
	var id string
	err := q.QueryRowContext(ctx, query, s.managerID, s.node.DeploymentToken, s.tokenID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (p store) targetAllowed(ctx context.Context, runID, sessionID string, node Principal) bool {
	var target *string
	switch {
	case runID != "" && core.ValidID(runID):
		err := p.db.QueryRowContext(ctx, `SELECT manager_id FROM runs WHERE id=$1`, runID).Scan(&target)
		if err != nil {
			return errors.Is(err, sql.ErrNoRows)
		}
	case sessionID != "" && core.ValidID(sessionID):
		err := p.db.QueryRowContext(ctx, `SELECT manager_id FROM agent_browser_leases WHERE session_id=$1`, sessionID).Scan(&target)
		if err != nil {
			return errors.Is(err, sql.ErrNoRows)
		}
	default:
		return true
	}
	return target == nil || *target == node.ID
}

func (p store) registerManager(ctx context.Context, id string, capacity int, revision *string) error {
	res, err := p.db.ExecContext(ctx, `INSERT INTO managers(id,capacity,deployment_token_node,deployment_token_enabled,worker_revision)
 VALUES($1,$2,true,true,$3) ON CONFLICT (deployment_token_node) WHERE deployment_token_node DO UPDATE
 SET capacity=EXCLUDED.capacity,worker_revision=EXCLUDED.worker_revision,last_seen_at=now() WHERE managers.id=EXCLUDED.id AND managers.deployment_token_enabled`, id, capacity, revision)
	var pg *pq.Error
	if errors.As(err, &pg) && pg.Code == "23505" {
		return core.ErrConflict
	}
	return affected(res, err)
}

func affected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return core.ErrConflict
	}
	return nil
}

func WithPrincipal(ctx context.Context, principal Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, principal)
}

func (s *Service) Authorize(ctx context.Context, secret string, deploymentToken bool) (Principal, error) {
	return s.store.authorize(ctx, secret, deploymentToken)
}

func (s *Service) TargetAllowed(ctx context.Context, runID, sessionID string, principal Principal) bool {
	return s.store.targetAllowed(ctx, runID, sessionID, principal)
}

func (s *Service) RegisterManager(ctx context.Context, id string, capacity int) error {
	return s.store.registerManager(ctx, id, capacity, nil)
}

func (p store) heartbeat(ctx context.Context, id string) error {
	_, err := p.db.ExecContext(ctx, `UPDATE managers SET last_heartbeat_at=now() WHERE id=$1`, id)
	return err
}
