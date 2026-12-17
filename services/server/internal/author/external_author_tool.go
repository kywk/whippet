package author

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

type ExternalToolReceipt struct {
	Value json.RawMessage `json:"value,omitempty"`
	Error string          `json:"error,omitempty"`
	// Reason refines Error for surfaces that can show more than MCP's fixed
	// codes (Bridge): e.g. busy + browser_unavailable (no ready Manager seat).
	Reason    string `json:"reason,omitempty"`
	Retryable bool   `json:"-"`
}

func externalToolCallState(receipt ExternalToolReceipt) string {
	if receipt.Error == "unknown_result" {
		return "unknown"
	}
	if receipt.Error == "busy" && receipt.Retryable {
		return "pending"
	}
	return "replied"
}

func (p *Service[R]) ReserveExternalToolCall(ctx context.Context, token core.AgentToken, runID, attemptID, leaseID, callID, name string, args []byte, registry *toolregistry.ToolRegistry) (ExternalClaim, ExternalToolReceipt, bool, error) {
	var empty ExternalToolReceipt
	if !core.ValidID(callID) {
		return ExternalClaim{}, empty, false, core.ErrInvalid
	}
	tx, err := p.store.db.BeginTx(ctx, nil)
	if err != nil {
		return ExternalClaim{}, empty, false, err
	}
	defer tx.Rollback()
	c, err := p.LockExternalClaim(ctx, tx, token, runID, attemptID, leaseID)
	if err != nil {
		return c, empty, false, err
	}
	if err = p.ExternalLive(ctx, tx, c); err != nil {
		return c, empty, false, err
	}
	allowed := false
	for _, tool := range c.AllowedTools {
		if tool == name {
			allowed = true
			break
		}
	}
	if !allowed {
		return c, empty, false, core.ErrInvalid
	}
	tool, ok := registry.Tool(name)
	if !ok {
		return c, empty, false, core.ErrInvalid
	}
	if _, err = toolregistry.ValidateArguments(tool, args); err != nil {
		return c, empty, false, err
	}
	var rawInput []byte
	if err = readAuthorPayload(ctx, tx, runID).Scan(&rawInput); err != nil {
		return c, empty, false, err
	}
	var input AuthorInput
	if json.Unmarshal(rawInput, &input) != nil || input.Budget == nil {
		return c, empty, false, core.ErrInvalid
	}
	dispatch, err := p.ExternalGatewayAuthority(ctx, tx, c, input.Budget)
	if err != nil {
		return c, empty, false, err
	}
	if name == core.BrowserLoginAccountTool {
		account, target, err := workspacedomain.DecodeAccountToolArguments(args)
		if err != nil || !p.workspaces.ReadyForWorkspaceLogin() {
			return c, empty, false, workspacedomain.ErrCredentialUnavailable
		}
		var rawAuthor []byte
		if err := readAuthorPayload(ctx, tx, runID).Scan(&rawAuthor); err != nil {
			return c, empty, false, err
		}
		var author AuthorInput
		if json.Unmarshal(rawAuthor, &author) != nil || ValidateToolSnapshot(author, registry, name) != nil {
			return c, empty, false, workspacedomain.ErrCredentialUnavailable
		}
		w, proposal, err := p.workspaces.ReadCore(ctx, tx, token.WorkspaceID, false)
		if err != nil {
			return c, empty, false, err
		}
		w, err = p.workspaces.FillWorkspace(ctx, tx, w, proposal, false)
		if err != nil {
			return c, empty, false, err
		}
		snapshot, err := p.browser.Snapshot(ctx, tx, w, token.ID, runID, c.BrowserSessionID)
		if err != nil {
			return c, empty, false, workspacedomain.ErrCredentialUnavailable
		}
		binding := workspacedomain.SnapshotAccountBinding(snapshot, w.ID, account, target)
		if binding == nil {
			return c, empty, false, workspacedomain.ErrCredentialUnavailable
		}
		if err := p.workspaces.FormalAccountBindingAllowed(ctx, tx, w, *binding); err != nil {
			return c, empty, false, err
		}
	}
	digest := sha256.Sum256(append(append([]byte(name), 0), args...))
	var priorHash, raw []byte
	var state string
	err = readExternalToolReceipt(ctx, tx, runID, callID).Scan(&priorHash, &state, &raw)
	if err == nil {
		if !EqualBytes(priorHash, digest[:]) {
			return c, empty, false, core.ErrConflict
		}
		if err = p.gateway.AuthorizeTool(ctx, tx, dispatch, callID, name, core.ScriptHash(string(args)), true); err != nil {
			return c, empty, false, err
		}
		if state == "sent" {
			return c, ExternalToolReceipt{Error: "busy"}, true, tx.Commit()
		}
		if state == "pending" {
			if _, err = markExternalToolSent(ctx, tx, runID, callID); err != nil {
				return c, empty, false, err
			}
			return c, empty, false, tx.Commit()
		}
		if state == "unknown" {
			return c, ExternalToolReceipt{Error: "unknown_result"}, true, tx.Commit()
		}
		if json.Unmarshal(raw, &empty) != nil {
			return c, empty, false, core.ErrInvalid
		}
		return c, empty, true, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return c, empty, false, err
	}
	var used int
	if err = countExternalToolCalls(ctx, tx, runID).Scan(&used); err != nil {
		return c, empty, false, err
	}
	if used >= input.Budget.MaxToolCalls {
		return c, empty, false, core.ErrConflict
	}
	if err = p.gateway.AuthorizeTool(ctx, tx, dispatch, callID, name, core.ScriptHash(string(args)), false); err != nil {
		return c, empty, false, err
	}
	if _, err = insertExternalToolCall(ctx, tx, runID, callID, digest[:]); err != nil {
		return c, empty, false, err
	}
	return c, empty, false, tx.Commit()
}

func (p *Service[R]) CompleteExternalToolCall(ctx context.Context, runID, callID string, receipt ExternalToolReceipt) error {
	state := externalToolCallState(receipt)
	_, err := finishExternalToolCall(ctx, p.store.db, runID, callID, state, core.JSONText(receipt))
	return err
}

func (p *Service[R]) ExternalBrowser(ctx context.Context, token core.AgentToken, runID, attemptID, leaseID string) (*string, error) {
	tx, err := p.store.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	c, err := p.LockExternalClaim(ctx, tx, token, runID, attemptID, leaseID)
	if err != nil {
		return nil, err
	}
	if err = p.ExternalLive(ctx, tx, c); err != nil {
		return nil, err
	}
	return c.BrowserSessionID, tx.Commit()
}

func (p *Service[R]) ExternalConversationHistory(ctx context.Context, c ExternalClaim, cursor *string) (HistoryPage, error) {
	page := HistoryPage{RunID: c.RunID, AttemptID: c.AttemptID, WorkspaceID: c.WorkspaceID, Items: []HistoryItem{}}
	var raw []byte
	var testID, sessionID *string
	err := readExternalHistoryInput(ctx, p.store.db, c.RunID, c.AttemptID, c.WorkspaceID).Scan(&raw, &testID, &sessionID)
	if err != nil {
		return page, core.DBError(err)
	}
	var input AuthorInput
	if json.Unmarshal(raw, &input) != nil || input.History == nil || (input.SkillID != "test-author" && input.SkillID != "module-authoring" && input.SkillID != "usecase-planner" && input.SkillID != "workspace-author") {
		return page, ErrHistoryUnavailable
	}
	max, err := HistorySequence(input.History.MaxSequence)
	if err != nil {
		return page, err
	}
	seq, offset, err := historyCursor(cursor, max)
	if err != nil {
		return page, err
	}
	page.TestID = testID
	page.EditingSessionID = sessionID
	page.ConversationID = input.ConversationID
	page.MaxSequence = input.History.MaxSequence
	rows, err := queryHistoryFragments(ctx, p.store.db, input.ConversationID, seq, offset, historyPageBytes+4, historyPageItems+2)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	values := []historyRow{}
	for rows.Next() {
		var v historyRow
		if err = rows.Scan(&v.sequence, &v.role, &v.total, &v.content); err != nil {
			return page, err
		}
		values = append(values, v)
	}
	if err = rows.Err(); err != nil {
		return page, err
	}
	page.Items, page.NextCursor, err = historyFragments(values, seq, offset)
	return page, err
}

func (p *Service[R]) ExpireExternalClaims(ctx context.Context) error {
	tx, err := p.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := lockExpiredClaims(ctx, tx)
	if err != nil {
		return err
	}
	list := []ExternalClaim{}
	for rows.Next() {
		v, err := scanExternalClaim(rows)
		if err != nil {
			rows.Close()
			return err
		}
		list = append(list, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, v := range list {
		if _, err = expireClaim(ctx, tx, v.RunID); err != nil {
			return err
		}
		if _, err = expireClaimRun(ctx, tx, v.RunID, "AI authoring timed out. The saved draft is unchanged; you can retry."); err != nil {
			return err
		}
		if v.BrowserSessionID != nil {
			if err = p.browser.CloseUnreclaimed(ctx, tx, *v.BrowserSessionID); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func (p *Service[R]) RecoverExternalClaims(ctx context.Context) error {
	_, err := recoverExternalToolCalls(ctx, p.store.db)
	return err
}

func (p *Service[R]) RevokeExternalClaims(ctx context.Context, tx *sql.Tx, tokenID string) error {
	_, err := revokeExternalClaims(ctx, tx, tokenID)
	return err
}
