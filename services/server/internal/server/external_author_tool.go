package server

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
)

type externalToolReceipt struct {
	Value     json.RawMessage `json:"value,omitempty"`
	Error     string          `json:"error,omitempty"`
	Retryable bool            `json:"-"`
}

func externalToolCallState(receipt externalToolReceipt) string {
	if receipt.Error == "unknown_result" {
		return "unknown"
	}
	if receipt.Error == "busy" && receipt.Retryable {
		return "pending"
	}
	return "replied"
}

func (p *Postgres) ReserveExternalToolCall(ctx context.Context, token AgentToken, runID, attemptID, leaseID, callID, name string, args []byte, registry *ToolRegistry) (externalClaim, externalToolReceipt, bool, error) {
	var empty externalToolReceipt
	if !ValidID(callID) {
		return externalClaim{}, empty, false, ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return externalClaim{}, empty, false, err
	}
	defer tx.Rollback()
	c, err := p.lockExternalClaim(ctx, tx, token, runID, attemptID, leaseID)
	if err != nil {
		return c, empty, false, err
	}
	if err = p.externalLive(ctx, tx, c); err != nil {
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
		return c, empty, false, ErrInvalid
	}
	tool, ok := registry.tool(name)
	if !ok {
		return c, empty, false, ErrInvalid
	}
	if _, err = validateToolArguments(tool, args); err != nil {
		return c, empty, false, err
	}
	var rawInput []byte
	if err = tx.QueryRowContext(ctx, `SELECT author_payload FROM runs WHERE id=$1`, runID).Scan(&rawInput); err != nil {
		return c, empty, false, err
	}
	var input AuthorInput
	if json.Unmarshal(rawInput, &input) != nil || input.Budget == nil {
		return c, empty, false, ErrInvalid
	}
	dispatch, err := p.externalGatewayAuthority(ctx, tx, c, input.Budget)
	if err != nil {
		return c, empty, false, err
	}
	if name == browserLoginAccountTool {
		account, target, err := decodeAccountToolArguments(args)
		if err != nil || !p.readyForWorkspaceLogin() {
			return c, empty, false, ErrCredentialUnavailable
		}
		var rawAuthor []byte
		if err := tx.QueryRowContext(ctx, `SELECT author_payload FROM runs WHERE id=$1`, runID).Scan(&rawAuthor); err != nil {
			return c, empty, false, err
		}
		var author AuthorInput
		if json.Unmarshal(rawAuthor, &author) != nil || validateToolSnapshot(author, registry, name) != nil {
			return c, empty, false, ErrCredentialUnavailable
		}
		w, proposal, err := readWorkspaceCore(ctx, tx, token.WorkspaceID, false)
		if err != nil {
			return c, empty, false, err
		}
		w, err = fillWorkspace(ctx, tx, w, proposal, false)
		if err != nil {
			return c, empty, false, err
		}
		snapshot, err := externalBrowserSnapshot(ctx, tx, w, token.ID, runID, c.BrowserSessionID)
		if err != nil {
			return c, empty, false, ErrCredentialUnavailable
		}
		binding := snapshotAccountBinding(snapshot, w.ID, account, target)
		if binding == nil {
			return c, empty, false, ErrCredentialUnavailable
		}
		if err := formalAccountBindingAllowed(ctx, tx, w, *binding); err != nil {
			return c, empty, false, err
		}
	}
	digest := sha256.Sum256(append(append([]byte(name), 0), args...))
	var priorHash, raw []byte
	var state string
	err = tx.QueryRowContext(ctx, `SELECT request_hash,state,result FROM external_author_tool_calls WHERE run_id=$1 AND call_id=$2`, runID, callID).Scan(&priorHash, &state, &raw)
	if err == nil {
		if !equalBytes(priorHash, digest[:]) {
			return c, empty, false, ErrConflict
		}
		if err = p.authorizeGatewayTool(ctx, tx, dispatch, callID, name, scriptHash(string(args)), true); err != nil {
			return c, empty, false, err
		}
		if state == "sent" {
			return c, externalToolReceipt{Error: "busy"}, true, tx.Commit()
		}
		if state == "pending" {
			if _, err = tx.ExecContext(ctx, `UPDATE external_author_tool_calls SET state='sent' WHERE run_id=$1 AND call_id=$2 AND state='pending'`, runID, callID); err != nil {
				return c, empty, false, err
			}
			return c, empty, false, tx.Commit()
		}
		if state == "unknown" {
			return c, externalToolReceipt{Error: "unknown_result"}, true, tx.Commit()
		}
		if json.Unmarshal(raw, &empty) != nil {
			return c, empty, false, ErrInvalid
		}
		return c, empty, true, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return c, empty, false, err
	}
	var used int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM external_author_tool_calls WHERE run_id=$1`, runID).Scan(&used); err != nil {
		return c, empty, false, err
	}
	if used >= input.Budget.MaxToolCalls {
		return c, empty, false, ErrConflict
	}
	if err = p.authorizeGatewayTool(ctx, tx, dispatch, callID, name, scriptHash(string(args)), false); err != nil {
		return c, empty, false, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO external_author_tool_calls(run_id,call_id,request_hash,state) VALUES($1,$2,$3,'sent')`, runID, callID, digest[:]); err != nil {
		return c, empty, false, err
	}
	return c, empty, false, tx.Commit()
}

func (p *Postgres) CompleteExternalToolCall(ctx context.Context, runID, callID string, receipt externalToolReceipt) error {
	state := externalToolCallState(receipt)
	_, err := p.DB.ExecContext(ctx, `UPDATE external_author_tool_calls SET state=$3,result=$4 WHERE run_id=$1 AND call_id=$2 AND state='sent'`, runID, callID, state, jsonText(receipt))
	return err
}

func (p *Postgres) ExternalBrowser(ctx context.Context, token AgentToken, runID, attemptID, leaseID string) (*string, error) {
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	c, err := p.lockExternalClaim(ctx, tx, token, runID, attemptID, leaseID)
	if err != nil {
		return nil, err
	}
	if err = p.externalLive(ctx, tx, c); err != nil {
		return nil, err
	}
	return c.BrowserSessionID, tx.Commit()
}

func (p *Postgres) ExternalConversationHistory(ctx context.Context, c externalClaim, cursor *string) (HistoryPage, error) {
	page := HistoryPage{RunID: c.RunID, AttemptID: c.AttemptID, WorkspaceID: c.WorkspaceID, Items: []HistoryItem{}}
	var raw []byte
	var testID, sessionID *string
	err := p.DB.QueryRowContext(ctx, `SELECT author_payload,test_id,editing_session_id FROM runs WHERE id=$1 AND attempt_id=$2 AND workspace_id=$3`, c.RunID, c.AttemptID, c.WorkspaceID).Scan(&raw, &testID, &sessionID)
	if err != nil {
		return page, dbError(err)
	}
	var input AuthorInput
	if json.Unmarshal(raw, &input) != nil || input.History == nil || (input.SkillID != "test-author" && input.SkillID != "module-authoring" && input.SkillID != "usecase-planner" && input.SkillID != "workspace-author") {
		return page, ErrHistoryUnavailable
	}
	max, err := historySequence(input.History.MaxSequence)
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
	rows, err := p.DB.QueryContext(ctx, `SELECT sequence,role,octet_length(content),substring(convert_to(content,'UTF8')
 FROM (CASE WHEN sequence=$2 THEN LEAST($3::bigint,octet_length(content)::bigint) ELSE 0 END)::integer+1 FOR $4)
 FROM messages WHERE conversation_id=$1 AND sequence<=$2 ORDER BY sequence DESC LIMIT $5`, input.ConversationID, seq, offset, historyPageBytes+4, historyPageItems+2)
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

func (p *Postgres) ExpireExternalClaims(ctx context.Context) error {
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT `+externalClaimColumns+` FROM external_author_claims
 WHERE state='active' AND (expires_at<=now() OR deadline_at<=now())
 AND NOT EXISTS(SELECT FROM gateway_external_candidates g WHERE g.run_id=external_author_claims.run_id)
 ORDER BY workspace_id,run_id FOR UPDATE SKIP LOCKED`)
	if err != nil {
		return err
	}
	list := []externalClaim{}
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
		if v.TeamWorkerID != nil {
			if err = finishTeamExternalAttempt(ctx, tx, v, false, "timed_out", "system", "server", "lease_expired"); err != nil {
				return err
			}
			continue
		}
		if _, err = tx.ExecContext(ctx, `UPDATE external_author_claims SET state='timed_out' WHERE run_id=$1 AND state='active'`, v.RunID); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE runs SET status=CASE WHEN EXISTS(SELECT FROM gateway_author_dispatches g WHERE g.run_id=runs.id) THEN 'cancelling'
 WHEN status='cancelling' THEN 'cancelled' ELSE 'timed_out' END,
 error=CASE WHEN status='cancelling' THEN error ELSE $2 END,finished_at=CASE WHEN slot_released THEN now() ELSE finished_at END
 WHERE id=$1 AND status IN ('running','cancelling')`, v.RunID, "AI authoring timed out. The saved draft is unchanged; you can retry."); err != nil {
			return err
		}
		if v.BrowserSessionID != nil {
			if _, err = tx.ExecContext(ctx, `UPDATE agent_browser_leases SET state='closing' WHERE session_id=$1 AND NOT reclaimed`, *v.BrowserSessionID); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func (p *Postgres) RecoverExternalClaims(ctx context.Context) error {
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// A team lease survives Server restart and is reconciled by its original
	// Worker or the regular lease expiry transaction.
	const legacyClaims = ` FROM external_author_claims c JOIN runs r ON r.id=c.run_id WHERE c.state='active' AND r.team_mode IS NULL
	AND NOT EXISTS(SELECT FROM gateway_author_dispatches g WHERE g.run_id=r.id)`
	if _, err = tx.ExecContext(ctx, `UPDATE external_author_tool_calls t SET state='unknown' WHERE t.state='sent'
		AND EXISTS (SELECT FROM gateway_author_dispatches g WHERE g.run_id=t.run_id AND g.settled_at IS NULL)`); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE runs SET status='interrupted',error='external author lease interrupted',finished_at=now()
 WHERE id IN (SELECT c.run_id`+legacyClaims+`) AND status='running'`); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE agent_browser_leases SET state='closing'
 WHERE session_id IN (SELECT c.browser_session_id`+legacyClaims+`) AND NOT reclaimed`); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE external_author_claims SET state='cancelled' WHERE run_id IN (SELECT c.run_id`+legacyClaims+`)`); err != nil {
		return err
	}
	return tx.Commit()
}

func (p *Postgres) RevokeExternalClaims(ctx context.Context, tx *sql.Tx, tokenID string) error {
	var worker *string
	if err := tx.QueryRowContext(ctx, `SELECT team_worker_id FROM agent_tokens WHERE id=$1`, tokenID).Scan(&worker); err != nil {
		return dbError(err)
	}
	if worker != nil {
		claim, err := scanExternalClaim(tx.QueryRowContext(ctx, `SELECT `+externalClaimColumns+` FROM external_author_claims
 WHERE token_id=$1 AND state='active' FOR UPDATE`, tokenID))
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		return finishTeamExternalAttempt(ctx, tx, claim, false, "revoked", "system", "server", "revoke_access")
	}
	_, err := tx.ExecContext(ctx, `WITH revoked AS (
 UPDATE external_author_claims SET state='revoked' WHERE token_id=$1 AND state='active' RETURNING run_id
) UPDATE runs SET status=CASE WHEN EXISTS(SELECT FROM gateway_author_dispatches g WHERE g.run_id=runs.id) THEN 'cancelling' ELSE 'cancelled' END,
 error='external author token revoked',finished_at=CASE WHEN slot_released THEN now() ELSE finished_at END
 WHERE id IN (SELECT run_id FROM revoked) AND status IN ('running','cancelling')`, tokenID)
	return err
}
