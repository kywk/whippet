package author

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
)

// BridgeSeat gives a Bridge attempt the same claim-scoped authority an MCP
// external claim has, so platform and browser tools can share one execution
// path. It creates, on first use, a hidden seat Token (never authenticates,
// never listed) and a mirrored active claim for exactly this run and attempt.
// The mirror lives until the Bridge closes the attempt; it expires at the hard
// deadline because lease liveness is the Bridge's own responsibility.
func (p *Service[R]) BridgeSeat(ctx context.Context, workspace, runID, attemptID, leaseID string, deadline time.Time, tools []string) (core.AgentToken, error) {
	tx, err := p.store.db.BeginTx(ctx, nil)
	if err != nil {
		return core.AgentToken{}, err
	}
	defer tx.Rollback()
	var existingAttempt, tokenID string
	err = tx.QueryRowContext(ctx, `SELECT attempt_id::text,token_id::text FROM external_author_claims WHERE run_id=$1 FOR UPDATE`, runID).Scan(&existingAttempt, &tokenID)
	switch {
	case err == nil:
		if existingAttempt != attemptID {
			return core.AgentToken{}, core.ErrConflict
		}
		var t core.AgentToken
		var revoked sql.NullTime
		if err = tx.QueryRowContext(ctx, `SELECT id,workspace_id,name,created_at,revoked_at FROM agent_tokens WHERE id=$1 AND seat`, tokenID).Scan(&t.ID, &t.WorkspaceID, &t.Name, &t.CreatedAt, &revoked); err != nil || revoked.Valid {
			return core.AgentToken{}, core.ErrConflict
		}
		return t, tx.Commit()
	case err != sql.ErrNoRows:
		return core.AgentToken{}, err
	}
	var raw []byte
	if err = readScopedAuthorPayload(ctx, tx, runID, workspace).Scan(&raw); err != nil {
		return core.AgentToken{}, core.DBError(err)
	}
	var input AuthorInput
	if json.Unmarshal(raw, &input) != nil {
		return core.AgentToken{}, core.ErrInvalid
	}
	hash := make([]byte, 32)
	if _, err = rand.Read(hash); err != nil {
		return core.AgentToken{}, err
	}
	t := core.AgentToken{ID: core.NewID(), WorkspaceID: workspace, Name: "Bridge seat"}
	if err = tx.QueryRowContext(ctx, `INSERT INTO agent_tokens(id,workspace_id,name,token_hash,claim_paused,seat) VALUES($1,$2,$3,$4,true,true) RETURNING created_at`,
		t.ID, workspace, t.Name, hash).Scan(&t.CreatedAt); err != nil {
		return core.AgentToken{}, core.DBError(err)
	}
	if _, err = insertClaim(ctx, tx, runID, attemptID, leaseID, t.ID, workspace, core.NewID(), deadline, deadline, input.ContextRevision, core.JSONText(tools)); err != nil {
		return core.AgentToken{}, core.DBError(err)
	}
	return t, tx.Commit()
}
