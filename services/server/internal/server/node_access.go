package server

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"net/http"
)

type nodePrincipal struct {
	ID, TokenID     string
	DeploymentToken bool
}

type nodePrincipalKey struct{}

func nodeFromContext(ctx context.Context) nodePrincipal {
	node, _ := ctx.Value(nodePrincipalKey{}).(nodePrincipal)
	return node
}

func (p *Postgres) authorizeNode(ctx context.Context, secret string, deploymentToken bool) (nodePrincipal, error) {
	if deploymentToken {
		node := nodePrincipal{DeploymentToken: true}
		var allowed bool
		err := p.DB.QueryRowContext(ctx, `SELECT id,deployment_token_enabled FROM managers WHERE deployment_token_node`).Scan(&node.ID, &allowed)
		if errors.Is(err, sql.ErrNoRows) {
			return node, nil // The deployment token may enroll the deployment node.
		}
		if err == nil && !allowed {
			err = ErrNotFound
		}
		return node, err
	}
	if len(secret) != base64.RawURLEncoding.EncodedLen(32) {
		return nodePrincipal{}, ErrNotFound
	}
	digest := sha256.Sum256([]byte(secret))
	var node nodePrincipal
	err := p.DB.QueryRowContext(ctx, `SELECT id,access_token_id FROM managers WHERE access_token_hash=$1`, digest[:]).Scan(&node.ID, &node.TokenID)
	return node, dbError(err)
}

func (p *Postgres) registerNode(ctx context.Context, principal nodePrincipal, id string, capacity int) error {
	if !principal.DeploymentToken {
		if id != principal.ID || principal.TokenID == "" {
			return errForbidden
		}
		return affected(p.DB.ExecContext(ctx, `UPDATE managers SET capacity=$3,last_seen_at=now()
 WHERE id=$1 AND access_token_id=$2 AND access_token_hash IS NOT NULL`, id, principal.TokenID, capacity))
	}
	if principal.ID != "" && principal.ID != id {
		return errForbidden
	}
	return p.RegisterManager(ctx, id, capacity)
}

func nodeSessionAuthorized(ctx context.Context, q queryDB, s *Session, lock bool) (bool, error) {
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

func (p *Postgres) managerTargetAllowed(r *http.Request, node nodePrincipal) bool {
	var target *string
	switch {
	case r.PathValue("id") != "" && ValidID(r.PathValue("id")):
		err := p.DB.QueryRowContext(r.Context(), `SELECT manager_id FROM runs WHERE id=$1`, r.PathValue("id")).Scan(&target)
		if err != nil {
			return errors.Is(err, sql.ErrNoRows)
		}
	case r.PathValue("sessionId") != "" && ValidID(r.PathValue("sessionId")):
		err := p.DB.QueryRowContext(r.Context(), `SELECT manager_id FROM agent_browser_leases WHERE session_id=$1`, r.PathValue("sessionId")).Scan(&target)
		if err != nil {
			return errors.Is(err, sql.ErrNoRows)
		}
	default:
		return true
	}
	return target == nil || *target == node.ID
}
