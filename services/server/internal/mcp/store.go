package mcp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/whippet/whippet/services/server/internal/core"
)

type store struct{ db *sql.DB }

type interactiveOperation struct {
	Name      string
	RequestID string
	Hash      [32]byte
}

func (store) priorInteractiveOperation(ctx context.Context, tx *sql.Tx, token core.AgentToken, op interactiveOperation) (json.RawMessage, error) {
	var hash, result []byte
	err := tx.QueryRowContext(ctx, `SELECT request_hash,result FROM agent_interactive_operations WHERE token_id=$1 AND tool_name=$2 AND request_id=$3`, token.ID, op.Name, op.RequestID).Scan(&hash, &result)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(hash, op.Hash[:]) {
		return nil, core.ErrConflict
	}
	return json.RawMessage(result), nil
}

func (store) saveInteractiveOperation(ctx context.Context, tx *sql.Tx, token core.AgentToken, op interactiveOperation, result any) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO agent_interactive_operations(token_id,tool_name,request_id,request_hash,result) VALUES($1,$2,$3,$4,$5)`, token.ID, op.Name, op.RequestID, op.Hash[:], core.JSONText(result))
	return err
}

func interactiveOp(name, requestID string, canonical []byte) interactiveOperation {
	return interactiveOperation{Name: name, RequestID: requestID, Hash: sha256.Sum256(canonical)}
}

func (store) recordDraftSource(ctx context.Context, tx *sql.Tx, token core.AgentToken, testID string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO agent_draft_sources(test_id,token_id,workspace_id) VALUES($1,$2,$3)`, testID, token.ID, token.WorkspaceID)
	return err
}
