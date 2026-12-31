package bridge

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"net/http"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/notice"
)

const (
	toolTimeout    = 60 * time.Second
	toolResultMax  = 1 << 20
	receiptKindTag = "bridge"
)

func canonicalJSON(raw []byte) ([]byte, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return []byte("null"), nil
	}
	if core.StrictJSONNoDuplicates(raw) != nil {
		return nil, core.ErrInvalid
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, core.ErrInvalid
	}
	return json.Marshal(v)
}

// ---- tool ----

type ToolRequest struct {
	LeaseID    string          `json:"leaseId"`
	Generation int             `json:"generation"`
	CallID     string          `json:"callId"`
	Tool       string          `json:"tool"`
	Arguments  json.RawMessage `json:"arguments"`
}

type ToolResult struct {
	CallID    string          `json:"callId"`
	Status    string          `json:"status"`
	Result    json.RawMessage `json:"result,omitempty"`
	ReceiptID string          `json:"receiptId"`
	Replayed  bool            `json:"replayed"`
}

type toolReceipt struct {
	State  string          `json:"state"` // sent | done | failed
	Result json.RawMessage `json:"result,omitempty"`
	Code   string          `json:"code,omitempty"`
}

func toolAction(attemptID string) string { return "tool@" + attemptID }

// Tool validates authority, charges the budget and writes a "sent" receipt in
// one transaction, runs the tool once outside it, then settles the receipt.
// A crash or an executor that cannot tell leaves "sent", which every later
// request for that callId reports as unknown_result and never re-executes.
func (s *Service) Tool(ctx context.Context, in Instance, attemptID string, req ToolRequest) (ToolResult, error) {
	if !validRequestID(req.CallID) || !validText(req.Tool, 96) {
		return ToolResult{}, errInvalid(notice.ToolCallInvalid.Text())
	}
	args, err := canonicalJSON(req.Arguments)
	if err != nil {
		return ToolResult{}, errInvalid(notice.ToolArgumentsInvalid.Text())
	}
	sum := sha256.Sum256(append(append([]byte(req.Tool), 0), args...))
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return ToolResult{}, err
	}
	defer tx.Rollback()
	a, err := lockAttempt(ctx, tx, in, attemptID)
	if err != nil {
		return ToolResult{}, err
	}
	if !a.triple(req.LeaseID, req.Generation) {
		return ToolResult{}, errStale()
	}
	var rid string
	var hash, ref []byte
	var ageSecs float64
	err = tx.QueryRowContext(ctx, `SELECT id,request_hash,result_ref,extract(epoch FROM now()-created_at) FROM delivery_receipts WHERE principal_kind=$1 AND principal_id=$2 AND workspace_id IS NULL AND action=$3 AND idempotency_key=$4`,
		receiptKindTag, in.ID, toolAction(a.ID), req.CallID).Scan(&rid, &hash, &ref, &ageSecs)
	if err == nil {
		if !bytes.Equal(hash, sum[:]) {
			return ToolResult{}, errIdem()
		}
		var rc toolReceipt
		_ = json.Unmarshal(ref, &rc)
		if rc.State == "sent" && ageSecs < toolTimeout.Seconds()+5 {
			// first call still running: wait for its settlement instead of reporting unknown
			_ = tx.Rollback()
			rc = s.awaitReceipt(ctx, rid)
		}
		switch rc.State {
		case "done":
			return ToolResult{CallID: req.CallID, Status: "ok", Result: rc.Result, ReceiptID: rid, Replayed: true}, nil
		case "failed":
			return ToolResult{}, toolFailure(rc.Code)
		}
		return ToolResult{}, errUnknown()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return ToolResult{}, err
	}
	if err = requireLive(ctx, tx, a, req.LeaseID, req.Generation); err != nil {
		return ToolResult{}, err
	}
	allowed := false
	for _, t := range a.Tools {
		allowed = allowed || t == req.Tool
	}
	if !allowed {
		return ToolResult{}, bErr(http.StatusForbidden, "forbidden", notice.ToolNotAllowed.Text())
	}
	if s.Tools == nil {
		return ToolResult{}, bErr(http.StatusConflict, "not_configured", notice.ToolExecutorMissing.Text())
	}
	if a.MaxTools.Valid {
		var used int
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM delivery_receipts WHERE principal_kind=$1 AND principal_id=$2 AND workspace_id IS NULL AND action=$3`, receiptKindTag, in.ID, toolAction(a.ID)).Scan(&used); err != nil {
			return ToolResult{}, err
		}
		if int64(used) >= a.MaxTools.Int64 {
			return ToolResult{}, bErr(http.StatusTooManyRequests, "budget_exceeded", notice.ToolBudgetExceeded.Text())
		}
	}
	rid = core.NewID()
	if _, err = tx.ExecContext(ctx, `INSERT INTO delivery_receipts(id,principal_kind,principal_id,action,idempotency_key,request_hash,result_ref) VALUES($1,$2,$3,$4,$5,$6,$7)`,
		rid, receiptKindTag, in.ID, toolAction(a.ID), req.CallID, sum[:], core.JSONText(toolReceipt{State: "sent"})); err != nil {
		return ToolResult{}, err
	}
	if err = tx.Commit(); err != nil {
		return ToolResult{}, err
	}
	execCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), toolTimeout)
	defer cancel()
	value, execErr := s.Tools.Execute(execCtx, a.lease(), req.CallID, req.Tool, args)
	rc := toolReceipt{State: "done", Result: value}
	switch {
	case execErr != nil && errors.Is(execErr, ErrUnknownResult):
		rc = toolReceipt{State: "unknown"}
		_, _ = s.DB.ExecContext(context.WithoutCancel(ctx), `UPDATE delivery_receipts SET result_ref=$2,error_code='unknown_result' WHERE id=$1`, rid, core.JSONText(rc))
		return ToolResult{}, errUnknown()
	case execErr != nil:
		var te *ToolError
		if errors.As(execErr, &te) {
			rc = toolReceipt{State: "failed", Code: te.Code}
		} else {
			rc = toolReceipt{State: "failed", Code: "tool_failed"}
		}
	case len(value) > toolResultMax || (len(value) > 0 && !json.Valid(value)):
		rc = toolReceipt{State: "failed", Code: "tool_failed"}
	}
	settle, done := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer done()
	if _, err = s.DB.ExecContext(settle, `UPDATE delivery_receipts SET result_ref=$2,error_code=NULLIF($3,'') WHERE id=$1`, rid, core.JSONText(rc), rc.Code); err != nil {
		return ToolResult{}, errUnknown()
	}
	if rc.State == "failed" {
		return ToolResult{}, toolFailure(rc.Code)
	}
	return ToolResult{CallID: req.CallID, Status: "ok", Result: value, ReceiptID: rid}, nil
}

// awaitReceipt polls a receipt that another request is settling.
func (s *Service) awaitReceipt(ctx context.Context, id string) toolReceipt {
	deadline := time.Now().Add(toolTimeout + 5*time.Second)
	for time.Now().Before(deadline) {
		var ref []byte
		if s.DB.QueryRowContext(ctx, `SELECT result_ref FROM delivery_receipts WHERE id=$1`, id).Scan(&ref) != nil {
			break
		}
		var rc toolReceipt
		_ = json.Unmarshal(ref, &rc)
		if rc.State != "sent" {
			return rc
		}
		select {
		case <-ctx.Done():
			return toolReceipt{State: "sent"}
		case <-time.After(50 * time.Millisecond):
		}
	}
	return toolReceipt{State: "sent"}
}

// ---- submit ----

type SubmitRequest struct {
	SubmitID   string          `json:"submitId"`
	LeaseID    string          `json:"leaseId"`
	Generation int             `json:"generation"`
	Kind       string          `json:"kind"`
	Output     json.RawMessage `json:"output"`
	Evidence   json.RawMessage `json:"evidence"`
}

type SubmitResult struct {
	ReceiptID string `json:"receiptId"`
	State     string `json:"state"`
	RunID     string `json:"runId"`
	Replayed  bool   `json:"replayed"`
	// EvidenceStatus and Reason are set for kind=evidence (accepted, failed, rejected, stale, requires_recheck).
	EvidenceStatus string `json:"evidenceStatus,omitempty"`
	Reason         string `json:"reason,omitempty"`
}

var forbiddenCandidateKeys = []string{"validated", "proof", "selfTest", "selfTestPassed", "partial"}

// Submit stores one result per attempt. The same submitId and content replays
// the receipt; any other content or id after the first commit is a conflict.
// A result that arrives once the attempt is cancelling, reconciling, closed or
// expired is kept only as an audit row and never reaches the Run.
func (s *Service) Submit(ctx context.Context, in Instance, attemptID string, req SubmitRequest) (SubmitResult, error) {
	if !validRequestID(req.SubmitID) {
		return SubmitResult{}, errInvalid(notice.SubmitIDInvalid.Text())
	}
	var body []byte
	switch req.Kind {
	case "candidate":
		if len(req.Evidence) > 0 {
			return SubmitResult{}, errInvalid(notice.CandidateWithEvidence.Text())
		}
		c, err := canonicalJSON(req.Output)
		if err != nil || len(c) < 2 || c[0] != '{' {
			return SubmitResult{}, errInvalid(notice.OutputNotObject.Text())
		}
		var m map[string]json.RawMessage
		_ = json.Unmarshal(c, &m)
		for _, k := range forbiddenCandidateKeys {
			if _, bad := m[k]; bad {
				return SubmitResult{}, errInvalid(notice.CandidateFieldForbidden.Text("field", k))
			}
		}
		body = c
	case "evidence":
		if len(req.Output) > 0 {
			return SubmitResult{}, errInvalid(notice.EvidenceWithOutput.Text())
		}
		c, err := canonicalJSON(req.Evidence)
		if err != nil || len(c) < 2 || c[0] != '{' {
			return SubmitResult{}, errInvalid(notice.EvidenceNotObject.Text())
		}
		body = c
	default:
		return SubmitResult{}, errInvalid(notice.SubmitKindInvalid.Text())
	}
	sum := sha256.Sum256(append([]byte(req.Kind+"\x00"), body...))
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return SubmitResult{}, err
	}
	defer tx.Rollback()
	a, err := lockAttempt(ctx, tx, in, attemptID)
	if err != nil {
		return SubmitResult{}, err
	}
	if !a.triple(req.LeaseID, req.Generation) {
		return SubmitResult{}, errStale()
	}
	if a.SubmitID.Valid {
		if a.SubmitID.String != req.SubmitID || !bytes.Equal(a.SubmitHash, sum[:]) {
			return SubmitResult{}, errIdem()
		}
		var r SubmitResult
		if json.Unmarshal(a.Result, &r) != nil {
			return SubmitResult{}, errUnknown()
		}
		r.Replayed = true
		return r, nil
	}
	if !a.active() || !a.Live || !a.BeforeDeadline {
		if err = audit(ctx, tx, "bridge", in.ID, a.WorkspaceID, "bridge.late_submit", "attempt", a.ID, map[string]any{"state": a.State, "submitId": req.SubmitID, "hash": hexOf(sum[:])}); err != nil {
			return SubmitResult{}, err
		}
		if err = tx.Commit(); err != nil {
			return SubmitResult{}, err
		}
		return SubmitResult{}, errStale()
	}
	if err = requireLive(ctx, tx, a, req.LeaseID, req.Generation); err != nil {
		return SubmitResult{}, err
	}
	var verdict EvidenceOutcome
	switch {
	case req.Kind == "evidence":
		if !agentaccess.FormalStage(agentaccess.Stage(a.Stage)) {
			return SubmitResult{}, trialInvalid(notice.EvidenceStageInvalid.Text())
		}
		if s.Evidence == nil {
			return SubmitResult{}, bErr(http.StatusConflict, "not_configured", notice.EvidenceSinkMissing.Text())
		}
		if verdict, err = s.Evidence.Accept(ctx, tx, a.lease(), req.SubmitID, body); err != nil {
			return SubmitResult{}, err
		}
	case agentaccess.FormalStage(agentaccess.Stage(a.Stage)):
		return SubmitResult{}, trialInvalid(notice.EvidenceRequired.Text())
	case s.Applier == nil:
		return SubmitResult{}, bErr(http.StatusConflict, "not_configured", notice.ResultApplierMissing.Text())
	default:
		if _, err = s.Applier.Apply(ctx, tx, a.lease(), req.SubmitID, body); err != nil {
			return SubmitResult{}, err
		}
	}
	// The applier settles the Run; the attempt follows what it decided.
	var runState string
	if err = tx.QueryRowContext(ctx, `SELECT status FROM runs WHERE id=$1`, a.RunID).Scan(&runState); err != nil {
		return SubmitResult{}, err
	}
	outcome, state := "succeeded", "accepted"
	switch runState {
	case "succeeded", "running", "collecting":
	case "cancelled", "cancelling":
		outcome, state = "cancelled", "rejected"
	case "timed_out":
		outcome, state = "timed_out", "rejected"
	default:
		outcome, state = "failed", "rejected"
	}
	settled := runState != "running" && runState != "collecting"
	if settled {
		if err = s.refreshPlans(ctx, tx, []string{a.RunID}); err != nil {
			return SubmitResult{}, err
		}
	}
	res := SubmitResult{ReceiptID: core.NewID(), State: state, RunID: a.RunID, EvidenceStatus: verdict.Status, Reason: verdict.Reason}
	stored, _ := json.Marshal(res)
	if _, err = tx.ExecContext(ctx, `UPDATE dispatch_attempts SET state='closed',outcome=$5,closed_at=now(),submit_id=$2,submit_hash=$3,result=$4 WHERE attempt_id=$1`, a.ID, req.SubmitID, sum[:], string(stored), outcome); err != nil {
		return SubmitResult{}, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO delivery_receipts(id,principal_kind,principal_id,action,idempotency_key,request_hash,result_ref) VALUES($1,$2,$3,$4,$5,$6,$7)`,
		res.ReceiptID, receiptKindTag, in.ID, "submit@"+a.ID, req.SubmitID, sum[:], string(stored)); err != nil {
		return SubmitResult{}, err
	}
	if err = audit(ctx, tx, "bridge", in.ID, a.WorkspaceID, "bridge.submit", "attempt", a.ID, map[string]any{"submitId": req.SubmitID, "kind": req.Kind}); err != nil {
		return SubmitResult{}, err
	}
	if err = tx.Commit(); err != nil {
		return SubmitResult{}, err
	}
	if settled && s.Progress != nil {
		_ = s.Progress(ctx, []string{a.RunID})
	}
	return res, nil
}

func hexOf(b []byte) string {
	const d = "0123456789abcdef"
	out := make([]byte, 0, len(b)*2)
	for _, v := range b {
		out = append(out, d[v>>4], d[v&15])
	}
	return string(out)
}

// toolFailure maps a stored tool failure code to its HTTP error. Capacity and
// availability problems are 503 so a Bridge can back off and retry with a new callId.
func toolFailure(code string) error {
	switch code {
	case "busy":
		return bErr(http.StatusServiceUnavailable, code, notice.BrowserSeatsBusy.Text())
	case "browser_unavailable":
		return bErr(http.StatusServiceUnavailable, code, notice.BrowserUnavailable.Text())
	case "tool_unavailable":
		return bErr(http.StatusUnprocessableEntity, code, notice.ToolUnavailable.Text())
	}
	return bErr(http.StatusUnprocessableEntity, code, notice.ToolFailed.Text())
}
