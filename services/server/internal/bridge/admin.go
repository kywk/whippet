package bridge

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/lib/pq"

	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/notice"
)

type PairingRequest struct {
	RequestID    string   `json:"requestId"`
	Roles        []string `json:"roles"`
	WorkspaceIDs []string `json:"workspaceIds"`
}

type Pairing struct {
	ID           string    `json:"id"`
	Code         string    `json:"code"`
	ExpiresAt    time.Time `json:"expiresAt"`
	InstallCmd   string    `json:"installCommand"`
	InstallSteps []string  `json:"installSteps"`
	// InstallStepCodes names each entry of InstallSteps.
	InstallStepCodes []notice.Code `json:"installStepCodes"`
}

type sourceRow struct {
	scope, kind string
	owner       sql.NullString
	enabled     bool
	roles       []string
}

// scopedSource loads a source and hides it from the wrong collection: the
// site route sees only site sources, the workspace route only its own.
func scopedSource(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, id, workspace string) (sourceRow, error) {
	var r sourceRow
	if !core.ValidID(id) {
		return r, notFound("source")
	}
	err := q.QueryRowContext(ctx, `SELECT scope,kind,owner_workspace_id,enabled,roles FROM agent_sources WHERE id=$1`, id).Scan(&r.scope, &r.kind, &r.owner, &r.enabled, pq.Array(&r.roles))
	if errors.Is(err, sql.ErrNoRows) {
		return r, notFound("source")
	}
	if err != nil {
		return r, err
	}
	if workspace == "" && r.scope != "site" || workspace != "" && (r.scope != "workspace" || r.owner.String != workspace) {
		return r, notFound("source")
	}
	return r, nil
}

func checkAdmin(a agentaccess.Actor, workspace string) error {
	if workspace == "" {
		if a.Site != core.SuperAdmin {
			return bErr(http.StatusForbidden, "forbidden", notice.AgentSiteSourceForbidden.Text())
		}
		return nil
	}
	if !a.WorkspaceAdmin && a.Site != core.SuperAdmin && a.Site != core.SiteAdmin {
		return bErr(http.StatusForbidden, "forbidden", notice.AgentWorkspaceForbidden.Text())
	}
	return nil
}

// CreatePairing issues a one-time code (only its digest is stored). Roles must
// be offered by the source; a site source pairs only for workspaces that hold a
// grant for every requested role, a workspace source only for its own workspace.
// The code appears in this response once; the same requestId is not replayed.
func (s *Service) CreatePairing(ctx context.Context, actor agentaccess.Actor, sourceID, workspace, origin string, req PairingRequest) (Pairing, error) {
	if err := checkAdmin(actor, workspace); err != nil {
		return Pairing{}, err
	}
	if !validRequestID(req.RequestID) || len(req.Roles) == 0 || len(req.Roles) > 2 {
		return Pairing{}, errInvalid(notice.PairingRequestInvalid.Text())
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return Pairing{}, err
	}
	defer tx.Rollback()
	src, err := scopedSource(ctx, tx, sourceID, workspace)
	if err != nil {
		return Pairing{}, err
	}
	if src.kind != "external" || !src.enabled {
		return Pairing{}, errInvalid(notice.PairingSourceInvalid.Text())
	}
	seen := map[string]bool{}
	for _, r := range req.Roles {
		if !agentaccess.Role(r).Valid() || seen[r] || !contains(src.roles, r) {
			return Pairing{}, errInvalid(notice.PairingRoleInvalid.Text())
		}
		seen[r] = true
	}
	workspaces := req.WorkspaceIDs
	if workspace != "" {
		if len(workspaces) == 0 {
			workspaces = []string{workspace}
		}
		if len(workspaces) != 1 || workspaces[0] != workspace {
			return Pairing{}, bErr(http.StatusForbidden, "forbidden", notice.PairingWorkspaceForbidden.Text())
		}
	} else {
		if len(workspaces) == 0 || len(workspaces) > 64 {
			return Pairing{}, errInvalid(notice.PairingWorkspaceRequired.Text())
		}
		for _, w := range workspaces {
			if !core.ValidID(w) {
				return Pairing{}, errInvalid(notice.PairingWorkspaceInvalid.Text())
			}
			var n int
			if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM source_grants WHERE source_id=$1 AND workspace_id=$2 AND role=ANY($3)`, sourceID, w, pq.Array(req.Roles)).Scan(&n); err != nil {
				return Pairing{}, err
			}
			if n != len(req.Roles) {
				return Pairing{}, bErr(http.StatusForbidden, "forbidden", notice.PairingWorkspaceNotGranted.Text())
			}
		}
	}
	code, id := newCode(), core.NewID()
	var expires time.Time
	_, err = tx.ExecContext(ctx, `INSERT INTO pairing_codes(id,source_id,code_hash,roles,workspace_ids,expires_at,created_by,request_id)
VALUES($1,$2,$3,$4,$5::uuid[],now()+make_interval(secs=>$6),$7,$8)`, id, sourceID, codeHash(code), pq.Array(req.Roles), pq.Array(workspaces), s.PairTTL.Seconds(), actor.ID, req.RequestID)
	if err != nil {
		var pe *pq.Error
		if errors.As(err, &pe) && pe.Code == "23505" {
			return Pairing{}, bErr(http.StatusConflict, "idempotency_conflict", notice.PairingCodeIssued.Text())
		}
		return Pairing{}, err
	}
	if err = tx.QueryRowContext(ctx, `SELECT expires_at FROM pairing_codes WHERE id=$1`, id).Scan(&expires); err != nil {
		return Pairing{}, err
	}
	if err = audit(ctx, tx, "user", actor.ID, workspace, "bridge.pairing_issued", "source", sourceID, map[string]any{"pairingId": id, "roles": req.Roles, "workspaceIds": workspaces}); err != nil {
		return Pairing{}, err
	}
	if err = tx.Commit(); err != nil {
		return Pairing{}, err
	}
	return Pairing{ID: id, Code: code, ExpiresAt: expires.UTC(), InstallCmd: "whippet-bridge pair --server " + origin,
		InstallSteps: installSteps(), InstallStepCodes: pairingSteps}, nil
}

var pairingSteps = []notice.Code{notice.PairingStepInstall, notice.PairingStepPaste, notice.PairingStepExpiry}

func installSteps() []string {
	steps := make([]string, len(pairingSteps))
	for i, code := range pairingSteps {
		steps[i] = code.Text().Message
	}
	return steps
}

func contains(xs []string, v string) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}

type WorkView struct {
	AttemptID      string     `json:"attemptId"`
	RunID          string     `json:"runId"`
	WorkspaceID    string     `json:"workspaceId"`
	Stage          string     `json:"stage,omitempty"`
	Phase          string     `json:"phase"`
	LeaseExpiresAt *time.Time `json:"leaseExpiresAt,omitempty"`
	Reclaimed      bool       `json:"reclaimed"`
}

type InstanceView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// NameCode is set only when Name is a platform sentence.
	NameCode         notice.Code  `json:"nameCode,omitempty"`
	State            string       `json:"state"`
	Version          string       `json:"version,omitempty"`
	Capabilities     Capabilities `json:"capabilities"`
	Capacity         int          `json:"capacity"`
	ActiveAttempts   int          `json:"activeAttempts"`
	Generation       int          `json:"generation,omitempty"`
	HeartbeatSeconds int          `json:"heartbeatSeconds,omitempty"`
	PairedAt         *time.Time   `json:"pairedAt,omitempty"`
	LastSeenAt       *time.Time   `json:"lastSeenAt,omitempty"`
	RevokedAt        *time.Time   `json:"revokedAt,omitempty"`
	Work             []WorkView   `json:"work"`
}

func tp(n sql.NullTime) *time.Time {
	if !n.Valid {
		return nil
	}
	t := n.Time.UTC()
	return &t
}

// ListInstances returns paired instances (never credentials) and unredeemed,
// unexpired pairing codes as pending entries (never the code itself).
func (s *Service) ListInstances(ctx context.Context, actor agentaccess.Actor, sourceID, workspace string) ([]InstanceView, error) {
	if err := checkAdmin(actor, workspace); err != nil {
		return nil, err
	}
	if _, err := scopedSource(ctx, s.DB, sourceID, workspace); err != nil {
		return nil, err
	}
	out := []InstanceView{}
	rows, err := s.DB.QueryContext(ctx, `SELECT id,installation_id,COALESCE(version,''),capabilities,COALESCE(capacity,0),credential_generation,created_at,last_seen_at,revoked_at
FROM agent_instances WHERE source_id=$1 ORDER BY created_at DESC LIMIT 200`, sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		v := InstanceView{State: "connected", Work: []WorkView{}, HeartbeatSeconds: int(s.HeartbeatEvery / time.Second)}
		var caps []byte
		var paired time.Time
		var seen, revoked sql.NullTime
		if err = rows.Scan(&v.ID, &v.Name, &v.Version, &caps, &v.Capacity, &v.Generation, &paired, &seen, &revoked); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(caps, &v.Capabilities)
		v.Capabilities.Skills, v.Capabilities.Browsers = nonNil(v.Capabilities.Skills), nonNil(v.Capabilities.Browsers)
		p := paired.UTC()
		v.PairedAt, v.LastSeenAt, v.RevokedAt = &p, tp(seen), tp(revoked)
		if revoked.Valid {
			v.State = "revoked"
		}
		out = append(out, v)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		wr, err := s.DB.QueryContext(ctx, `SELECT a.attempt_id,a.run_id,d.workspace_id,COALESCE(d.stage,''),a.state,a.lease_expires_at FROM dispatch_attempts a JOIN agent_dispatches d ON d.run_id=a.run_id
WHERE a.instance_id=$1 AND a.state<>'closed' ORDER BY a.created_at`, out[i].ID)
		if err != nil {
			return nil, err
		}
		for wr.Next() {
			var w WorkView
			var exp sql.NullTime
			if err = wr.Scan(&w.AttemptID, &w.RunID, &w.WorkspaceID, &w.Stage, &w.Phase, &exp); err != nil {
				wr.Close()
				return nil, err
			}
			w.LeaseExpiresAt = tp(exp)
			out[i].Work = append(out[i].Work, w)
		}
		wr.Close()
		out[i].ActiveAttempts = len(out[i].Work)
	}
	pr, err := s.DB.QueryContext(ctx, `SELECT id FROM pairing_codes WHERE source_id=$1 AND redeemed_at IS NULL AND expires_at>now() ORDER BY created_at DESC`, sourceID)
	if err != nil {
		return nil, err
	}
	defer pr.Close()
	for pr.Next() {
		v := InstanceView{Name: notice.InstancePending.Text().Message, NameCode: notice.InstancePending, State: "pending", Capabilities: Capabilities{Skills: []string{}, Browsers: []string{}}, Work: []WorkView{}}
		if err = pr.Scan(&v.ID); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, pr.Err()
}

type RevokeResult struct {
	InstanceID        string `json:"instanceId"`
	State             string `json:"state"`
	CancelledAttempts int    `json:"cancelledAttempts"`
}

// Revoke stops an instance. Its credential stops authenticating at once, queued
// work bound to it is cancelled, and running attempts become cancelling (the
// Bridge can no longer report, so they close at their hard deadline or by
// manual reconciliation). A pending pairing id expires the unused code. Safe to
// repeat.
func (s *Service) Revoke(ctx context.Context, actor agentaccess.Actor, sourceID, workspace, id, requestID string) (RevokeResult, error) {
	if err := checkAdmin(actor, workspace); err != nil {
		return RevokeResult{}, err
	}
	if !validRequestID(requestID) || !core.ValidID(id) {
		return RevokeResult{}, errInvalid(notice.InstanceRequestInvalid.Text())
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return RevokeResult{}, err
	}
	defer tx.Rollback()
	if _, err = scopedSource(ctx, tx, sourceID, workspace); err != nil {
		return RevokeResult{}, err
	}
	res, err := tx.ExecContext(ctx, `UPDATE pairing_codes SET expires_at=now() WHERE id=$1 AND source_id=$2 AND redeemed_at IS NULL AND expires_at>now()`, id, sourceID)
	if err != nil {
		return RevokeResult{}, err
	}
	if n, _ := res.RowsAffected(); n == 1 {
		if err = audit(ctx, tx, "user", actor.ID, workspace, "bridge.pairing_revoked", "pairing", id, map[string]any{"requestId": requestID}); err != nil {
			return RevokeResult{}, err
		}
		return RevokeResult{InstanceID: id, State: "revoked"}, tx.Commit()
	}
	var revoked sql.NullTime
	err = tx.QueryRowContext(ctx, `SELECT revoked_at FROM agent_instances WHERE id=$1 AND source_id=$2 FOR UPDATE`, id, sourceID).Scan(&revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return RevokeResult{}, notFound("instance")
	}
	if err != nil {
		return RevokeResult{}, err
	}
	if !revoked.Valid {
		if _, err = tx.ExecContext(ctx, `UPDATE agent_instances SET revoked_at=now() WHERE id=$1`, id); err != nil {
			return RevokeResult{}, err
		}
	}
	queued, err := tx.QueryContext(ctx, `UPDATE runs SET status='cancelled',finished_at=now(),cancellation_reason='instance_revoked'
WHERE status='queued' AND id IN (SELECT run_id FROM agent_dispatches WHERE instance_id=$1 AND execution='delegated') RETURNING id`, id)
	if err != nil {
		return RevokeResult{}, err
	}
	var cancelledQueued []string
	for queued.Next() {
		var r string
		if err = queued.Scan(&r); err != nil {
			queued.Close()
			return RevokeResult{}, err
		}
		cancelledQueued = append(cancelledQueued, r)
	}
	queued.Close()
	if err = s.refreshPlans(ctx, tx, cancelledQueued); err != nil {
		return RevokeResult{}, err
	}
	rows, err := tx.QueryContext(ctx, `UPDATE dispatch_attempts SET state='cancelling',cancel_reason=COALESCE(cancel_reason,'instance_revoked')
WHERE instance_id=$1 AND state IN ('leased','running','reconciling') RETURNING run_id`, id)
	if err != nil {
		return RevokeResult{}, err
	}
	var runs []string
	for rows.Next() {
		var r string
		if err = rows.Scan(&r); err != nil {
			rows.Close()
			return RevokeResult{}, err
		}
		runs = append(runs, r)
	}
	rows.Close()
	if len(runs) > 0 {
		if _, err = tx.ExecContext(ctx, `UPDATE runs SET status='cancelling',cancellation_reason=COALESCE(cancellation_reason,'instance_revoked') WHERE id=ANY($1::uuid[]) AND status='running'`, pq.Array(runs)); err != nil {
			return RevokeResult{}, err
		}
		for _, r := range runs {
			if err = releaseSeat(ctx, tx, r, "revoked"); err != nil {
				return RevokeResult{}, err
			}
		}
	}
	if err = audit(ctx, tx, "user", actor.ID, workspace, "bridge.instance_revoked", "instance", id, map[string]any{"requestId": requestID, "cancelled": len(runs)}); err != nil {
		return RevokeResult{}, err
	}
	if err = tx.Commit(); err != nil {
		return RevokeResult{}, err
	}
	return RevokeResult{InstanceID: id, State: "revoked", CancelledAttempts: len(runs)}, nil
}
