package agentaccess

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/lib/pq"

	"github.com/whippet/whippet/services/server/internal/core"
)

// ---- single-transaction policy write ----

type GrantSet struct {
	SourceID    string
	WorkspaceID string
	Roles       []Role
}

// PolicyBundle is the whole site policy page: allow flags/origins, per-role
// defaults (nil clears) and the grant sets to replace.
type PolicyBundle struct {
	Policy   Policy
	Defaults map[Role]*string
	Grants   []GrantSet
}

// ApplyPolicy writes the bundle in one transaction guarded by the policy
// revision. Any invalid part rolls everything back.
func (s *Service) ApplyPolicy(ctx context.Context, actor Actor, expectedRevision int64, in PolicyBundle) (Policy, error) {
	if !actor.superadmin() {
		return Policy{}, errForbidden("site policy requires Superadmin")
	}
	var out Policy
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		if err := s.updatePolicyTx(ctx, tx, actor, expectedRevision, in.Policy); err != nil {
			return err
		}
		for role, id := range in.Defaults {
			if err := s.setDefaultTx(ctx, tx, actor, role, id); err != nil {
				return err
			}
		}
		for _, g := range in.Grants {
			if err := s.setGrantsTx(ctx, tx, actor, g.SourceID, g.WorkspaceID, g.Roles); err != nil {
				return err
			}
		}
		var err error
		out, err = readPolicy(ctx, tx)
		return err
	})
	return out, err
}

// ---- idempotent receipts (delivery_receipts) ----

type ReceiptScope struct {
	PrincipalKind string  // e.g. user, instance
	PrincipalID   string  // verified identity, never from the body
	WorkspaceID   *string // nil for site-level actions
	Action        string
	RequestID     string
}

type Receipt struct {
	ID        string          `json:"receiptId"`
	Result    json.RawMessage `json:"result,omitempty"`
	Replayed  bool            `json:"replayed"`
	CreatedAt time.Time       `json:"createdAt"`
}

// WithReceipt runs fn at most once per scope. fn executes on the receipt's
// transaction and returns the JSON result to store. The same scope and body
// returns the stored result without calling fn; a different body is
// idempotency_conflict. A failed fn rolls back, leaving no receipt, so the
// caller may retry. One-time secrets must not be placed in the result.
func (s *Service) WithReceipt(ctx context.Context, sc ReceiptScope, body []byte, fn func(tx *sql.Tx) (json.RawMessage, error)) (Receipt, error) {
	if sc.PrincipalID == "" || sc.Action == "" || sc.RequestID == "" || len(sc.RequestID) > 128 {
		return Receipt{}, errInvalid("receipt scope needs principal, action and requestId")
	}
	hash := sha256.Sum256(body)
	var out Receipt
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		id := core.NewID()
		var ws any
		if sc.WorkspaceID != nil {
			ws = *sc.WorkspaceID
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO delivery_receipts(id,principal_kind,principal_id,workspace_id,action,idempotency_key,request_hash)
VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`, id, sc.PrincipalKind, sc.PrincipalID, ws, sc.Action, sc.RequestID, hash[:])
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			var stored []byte
			var result []byte
			var created time.Time
			var rid string
			err := tx.QueryRowContext(ctx, `SELECT id,request_hash,result_ref,created_at FROM delivery_receipts
WHERE principal_kind=$1 AND principal_id=$2 AND workspace_id IS NOT DISTINCT FROM $3 AND action=$4 AND idempotency_key=$5 FOR SHARE`,
				sc.PrincipalKind, sc.PrincipalID, ws, sc.Action, sc.RequestID).Scan(&rid, &stored, &result, &created)
			if err != nil {
				return err
			}
			if string(stored) != string(hash[:]) {
				return errIdempotency("requestId was used with a different request")
			}
			if result == nil {
				// The first attempt is still in flight in another transaction;
				// FOR SHARE waited for it, so a null result means it rolled back.
				return errInstance("unknown_result", "previous attempt did not complete")
			}
			out = Receipt{ID: rid, Result: result, Replayed: true, CreatedAt: created}
			return nil
		}
		result, err := fn(tx)
		if err != nil {
			return err
		}
		if result == nil {
			result = json.RawMessage(`{}`)
		}
		if err := tx.QueryRowContext(ctx, `UPDATE delivery_receipts SET result_ref=$2 WHERE id=$1 RETURNING created_at`, id, []byte(result)).Scan(&out.CreatedAt); err != nil {
			return err
		}
		out.ID, out.Result = id, result
		return nil
	})
	return out, err
}

// ---- source health ----

type ProbeCheck struct {
	Name   string `json:"name"` // model | tool | handshake | protocol | credential
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

type SourceHealth struct {
	SourceID      string       `json:"sourceId"`
	SourceVersion int          `json:"sourceVersion"`
	Status        string       `json:"status"` // ok | failed | unknown
	Checks        []ProbeCheck `json:"checks"`
	Reason        string       `json:"reason,omitempty"`
	TraceID       string       `json:"traceId,omitempty"`
	CheckedAt     time.Time    `json:"checkedAt"`
}

// RecordHealth stores the latest probe result for the source's current
// version. Secrets must not appear in checks or reason.
func (s *Service) RecordHealth(ctx context.Context, actor Actor, sourceID string, status string, checks []ProbeCheck, reason, traceID string) (SourceHealth, error) {
	if status != "ok" && status != "failed" && status != "unknown" {
		return SourceHealth{}, errInvalid("unknown status %q", status)
	}
	raw, _ := json.Marshal(append([]ProbeCheck{}, checks...))
	var out SourceHealth
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		src, err := readSource(ctx, tx, sourceID, false)
		if err != nil {
			return err
		}
		if src.Scope == ScopeSite && !actor.superadmin() {
			return errForbidden("site sources require Superadmin")
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO agent_source_health(source_id,source_version,status,checks,reason,trace_id,checked_by) VALUES($1,$2,$3,$4,NULLIF($5,''),NULLIF($6,''),$7)
ON CONFLICT(source_id) DO UPDATE SET source_version=EXCLUDED.source_version,status=EXCLUDED.status,checks=EXCLUDED.checks,reason=EXCLUDED.reason,trace_id=EXCLUDED.trace_id,checked_by=EXCLUDED.checked_by,checked_at=now()`,
			sourceID, src.Version, status, string(raw), reason, traceID, nullStr(actor.ID)); err != nil {
			return err
		}
		var ws *string
		if src.OwnerWorkspaceID != "" {
			ws = &src.OwnerWorkspaceID
		}
		if err := audit(ctx, tx, actor, ws, "agent_source.probe", "agent_source", sourceID, map[string]any{"status": status, "traceId": traceID}); err != nil {
			return err
		}
		out, err = readHealth(ctx, tx, sourceID)
		return err
	})
	return out, err
}

func readHealth(ctx context.Context, q core.QueryDB, id string) (SourceHealth, error) {
	var h SourceHealth
	var checks []byte
	var reason, trace sql.NullString
	err := q.QueryRowContext(ctx, `SELECT source_id,source_version,status,checks,reason,trace_id,checked_at FROM agent_source_health WHERE source_id=$1`, id).
		Scan(&h.SourceID, &h.SourceVersion, &h.Status, &checks, &reason, &trace, &h.CheckedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return SourceHealth{SourceID: id, Status: "unknown", Checks: []ProbeCheck{}}, nil
	}
	if err != nil {
		return h, err
	}
	h.Reason, h.TraceID = reason.String, trace.String
	_ = json.Unmarshal(checks, &h.Checks)
	return h, nil
}

// ReadHealth returns status "unknown" when the source was never probed.
func (s *Service) ReadHealth(ctx context.Context, sourceID string) (SourceHealth, error) {
	if !core.ValidID(sourceID) {
		return SourceHealth{}, errNotFound("source")
	}
	return readHealth(ctx, s.db, sourceID)
}

var _ = pq.Array
