package server

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"errors"
	"strings"
)

type teamRequest struct {
	kind, actorID, workspace, operation, id string
}

func adminTeamRequest(actor platformActor, workspace, operation, id string) teamRequest {
	return teamRequest{managementActorKind(actor), actor.user.ID, workspace, operation, id}
}

func (r teamRequest) lookup(ctx context.Context, tx *sql.Tx, input any) (string, []byte, error) {
	fingerprint, err := managementRequestDigest(input, nil)
	if err != nil {
		return "", nil, err
	}
	lock := strings.Join([]string{"team", r.kind, r.actorID, r.workspace, r.operation, r.id}, ":")
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, lock); err != nil {
		return "", nil, err
	}
	var id string
	var saved []byte
	err = tx.QueryRowContext(ctx, `SELECT target_id,fingerprint FROM team_requests
 WHERE actor_kind=$1 AND actor_id=$2 AND workspace_scope=$3 AND operation=$4 AND request_id=$5`,
		r.kind, r.actorID, r.workspace, r.operation, r.id).Scan(&id, &saved)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fingerprint, nil
	}
	if err != nil {
		return "", nil, err
	}
	if !hmac.Equal(saved, fingerprint) {
		return "", nil, errManagementIdempotency
	}
	return id, fingerprint, nil
}

func (r teamRequest) save(ctx context.Context, tx *sql.Tx, fingerprint []byte, target string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO team_requests(actor_kind,actor_id,workspace_scope,operation,request_id,fingerprint,target_id)
 VALUES($1,$2,$3,$4,$5,$6,$7)`, r.kind, r.actorID, r.workspace, r.operation, r.id, fingerprint, target)
	return err
}
