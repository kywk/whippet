package author

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/whippet/whippet/services/server/internal/core"
)

// ExternalReadTool is the shared execution core for the claim-scoped read
// tools. MCP task_tool_call and the Bridge tool endpoint both call it after
// they have authorised the call, so one implementation serves both entrances.
// handled is false for tools that need the MCP-only token machinery (platform
// and browser tools).
func (p *Service[R]) ExternalReadTool(ctx context.Context, c ExternalClaim, name string, canonical []byte) (ExternalToolReceipt, bool) {
	fail := ExternalToolReceipt{Error: "tool_unavailable"}
	switch name {
	case "read_draft":
		task, err := p.ExternalTask(ctx, p.store.db, c)
		if err != nil {
			return fail, true
		}
		raw, _ := json.Marshal(map[string]any{"script": task.ContextBundle.Script, "baseRevision": task.ContextBundle.Author.BaseRevision})
		return ExternalToolReceipt{Value: raw}, true
	case "read_author_snapshot":
		task, err := p.ExternalTask(ctx, p.store.db, c)
		if err != nil {
			return fail, true
		}
		page, err := ReadAuthorSnapshot(task.ContextBundle.Script, task.ContextBundle.Author, canonical)
		if err != nil {
			return fail, true
		}
		raw, _ := json.Marshal(page)
		return ExternalToolReceipt{Value: raw}, true
	case "read_validation_report":
		task, err := p.ExternalTask(ctx, p.store.db, c)
		if err != nil {
			return fail, true
		}
		var value any = map[string]any{"status": "none"}
		if task.ContextBundle.Author.Validation != nil {
			value = task.ContextBundle.Author.Validation
		}
		raw, _ := json.Marshal(value)
		return ExternalToolReceipt{Value: raw}, true
	case "read_conversation_history":
		cursor, err := HarnessCursor(canonical)
		if err != nil {
			return fail, true
		}
		page, err := p.ExternalConversationHistory(ctx, c, cursor)
		if err != nil {
			return fail, true
		}
		raw, _ := json.Marshal(map[string]any{"items": page.Items, "nextCursor": page.NextCursor})
		return ExternalToolReceipt{Value: raw}, true
	}
	return ExternalToolReceipt{}, false
}

// ExternalReadTools lists the tools ExternalReadTool serves.
var ExternalReadTools = []string{"read_draft", "read_author_snapshot", "read_validation_report", "read_conversation_history"}

// ApplyExternalSubmission applies a remote candidate inside the caller's
// transaction through the same completion path MCP task_submit uses. The Run
// must be running under attemptID; the caller already holds the lease.
func (p *Service[R]) ApplyExternalSubmission(ctx context.Context, tx *sql.Tx, workspaceID, runID, attemptID string, raw []byte) error {
	testID, err := p.validateExternalSubmission(ctx, workspaceID, runID, raw)
	if err != nil {
		return err
	}
	lock := func(tx *sql.Tx) (string, error) {
		var status string
		var attempt *string
		if err := tx.QueryRowContext(ctx, `SELECT status,attempt_id FROM runs WHERE id=$1 AND workspace_id=$2 FOR UPDATE`, runID, workspaceID).Scan(&status, &attempt); err != nil {
			return "", core.DBError(err)
		}
		if status != "running" || attempt == nil || *attempt != attemptID {
			return "", core.ErrConflict
		}
		return status, nil
	}
	if testID == "" {
		return p.CompleteWorkspaceAuthorInTx(ctx, tx, workspaceID, runID, attemptID, CompletionResult{Status: "succeeded"}, lock, raw, nil)
	}
	return p.CompleteAuthorInTx(ctx, tx, testID, runID, attemptID, CompletionResult{Status: "succeeded"}, lock, raw, nil)
}
