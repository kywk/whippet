package agentaccess

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/whippet/whippet/services/server/internal/core"
)

const (
	// ProbeTTL is how long a challenge can be answered.
	ProbeTTL = 5 * time.Minute
	// ProbeValidity is how long a passed probe keeps a stage dispatchable.
	ProbeValidity = 12 * time.Hour
)

func errProbeStale(format string, args ...any) error {
	return newErr("probe_stale", http.StatusConflict, core.ErrConflict, format, args...)
}

// ProbeChallenge is what check-in hands the Bridge. It names approved roots and
// origins only; the Bridge never receives a free command or URL.
type ProbeChallenge struct {
	ProbeID         string      `json:"probeId"`
	WorkspaceID     string      `json:"workspaceId"`
	Challenge       string      `json:"challenge"`
	ExpiresAt       time.Time   `json:"expiresAt"`
	EnvironmentHash string      `json:"environmentHash"`
	ScopeRevision   int64       `json:"scopeRevision"`
	PolicyRevision  int64       `json:"policyRevision"`
	Directory       Directory   `json:"directory"`
	Sites           []ProbeSite `json:"sites"`
}

type ProbeSite struct {
	Origin         string `json:"origin"`
	Path           string `json:"path"`
	Marker         string `json:"marker,omitempty"`
	LoginDependent bool   `json:"loginDependent"`
}

// ProbeResult is the Bridge's report. Strict decoding keeps listings and page
// content out: there is no field that could carry them.
type ProbeResult struct {
	Challenge       string `json:"challenge"`
	EnvironmentHash string `json:"environmentHash"`
	ScopeRevision   int64  `json:"scopeRevision"`
	DurationMS      int64  `json:"durationMs"`
	Browser         struct {
		Name     string `json:"name"`
		Version  string `json:"version"`
		Launched bool   `json:"launched"`
		Closed   bool   `json:"closed"`
		Reason   string `json:"reason,omitempty"`
	} `json:"browser"`
	Versions struct {
		Bridge     string `json:"bridge"`
		Playwright string `json:"playwright"`
		Node       string `json:"node,omitempty"`
	} `json:"versions"`
	Directory struct {
		RootRegistered bool   `json:"rootRegistered"`
		Exists         bool   `json:"exists"`
		Escaped        bool   `json:"escaped"`
		Readable       bool   `json:"readable"`
		WriteAttempted bool   `json:"writeAttempted"`
		Writable       bool   `json:"writable"`
		Cleaned        bool   `json:"cleaned"`
		Reason         string `json:"reason,omitempty"`
	} `json:"directory"`
	Sites []ProbeSiteResult `json:"sites"`
}

type ProbeSiteResult struct {
	Origin        string `json:"origin"`
	FinalOrigin   string `json:"finalOrigin"`
	Status        int    `json:"status"`
	MarkerChecked bool   `json:"markerChecked"`
	MarkerFound   bool   `json:"markerFound"`
	RedirectedOut bool   `json:"redirectedOut"`
	Reason        string `json:"reason,omitempty"`
}

// ProbeItem is the server-derived verdict for one check.
type ProbeItem struct {
	Check  string `json:"check"`
	Target string `json:"target,omitempty"`
	Status string `json:"status"` // ok | failed
	Reason string `json:"reason,omitempty"`
}

type StoredProbeResult struct {
	Items      []ProbeItem `json:"items"`
	Browser    string      `json:"browser,omitempty"`
	Versions   any         `json:"versions,omitempty"`
	DurationMS int64       `json:"durationMs,omitempty"`
}

// EvaluateProbe recomputes the verdict from the reported facts and the policy;
// the Bridge's own opinion is never trusted.
func EvaluateProbe(p ExecutionPolicy, res ProbeResult) []ProbeItem {
	var items []ProbeItem
	add := func(check, target string, ok bool, reason string) {
		it := ProbeItem{Check: check, Target: target, Status: "ok"}
		if !ok {
			it.Status, it.Reason = "failed", reason
		}
		items = append(items, it)
	}
	b := res.Browser
	add("browser", "chromium", b.Launched && strings.EqualFold(b.Name, "chromium") && b.Version != "" && len(b.Version) <= 64, firstNonEmpty(b.Reason, "browser_unavailable"))
	if b.Launched {
		add("browser_closed", "chromium", b.Closed, "browser_not_closed")
	}
	d, pd := res.Directory, p.Directory
	switch pd.Mode {
	case "existing":
		add("directory_root", pd.RootID, d.RootRegistered, "root_not_registered")
		add("directory_scope", pd.RootID, d.RootRegistered && !d.Escaped, "path_escapes_root")
		add("directory_read", pd.RootID, d.RootRegistered && !d.Escaped && d.Exists && d.Readable, firstNonEmpty(d.Reason, "directory_not_readable"))
	case "isolated":
		add("directory_read", "isolated", d.Exists && d.Readable, firstNonEmpty(d.Reason, "isolated_dir_unavailable"))
	}
	if pd.Access == "read" {
		// read-only: the Bridge must not have tried to write at all
		add("directory_write", "read", !d.WriteAttempted && !d.Writable, "write_attempted_on_read_only")
	} else {
		add("directory_write", "read_write", d.WriteAttempted && d.Writable && !d.Escaped, firstNonEmpty(d.Reason, "directory_not_writable"))
		add("directory_clean", "read_write", d.Cleaned, "test_file_not_removed")
	}
	byOrigin := map[string]ProbeSiteResult{}
	dup := false
	for _, s := range res.Sites {
		if _, ok := byOrigin[s.Origin]; ok {
			dup = true
		}
		byOrigin[s.Origin] = s
	}
	expected := map[string]bool{}
	for _, o := range p.Origins {
		expected[o] = true
		s, ok := byOrigin[o]
		var chk *SiteCheck
		for i := range p.SiteChecks {
			if p.SiteChecks[i].Origin == o {
				chk = &p.SiteChecks[i]
			}
		}
		wantMarker := chk != nil && chk.Marker != ""
		switch {
		case !ok:
			add("site", o, false, "site_not_checked")
		case s.RedirectedOut || s.FinalOrigin != o:
			add("site", o, false, "redirected_out_of_origin")
		case s.Status < 200 || s.Status > 299:
			add("site", o, false, firstNonEmpty(s.Reason, "unexpected_status"))
		case wantMarker && !(s.MarkerChecked && s.MarkerFound):
			add("site", o, false, "page_marker_missing")
		default:
			add("site", o, true, "")
		}
	}
	for o := range byOrigin {
		if !expected[o] {
			add("site", o, false, "unapproved_origin_visited")
		}
	}
	if dup {
		add("site", "", false, "duplicate_site_result")
	}
	return items
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func itemsPassed(items []ProbeItem) bool {
	for _, i := range items {
		if i.Status != "ok" {
			return false
		}
	}
	return len(items) > 0
}

func newChallenge() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

type ProbeView struct {
	ID              string             `json:"probeId"`
	WorkspaceID     string             `json:"workspaceId"`
	InstanceID      string             `json:"instanceId"`
	Status          string             `json:"status"` // pending | passed | failed | expired
	PolicyRevision  int64              `json:"policyRevision"`
	ScopeRevision   int64              `json:"scopeRevision"`
	EnvironmentHash string             `json:"environmentHash"`
	ExpiresAt       time.Time          `json:"expiresAt"`
	CreatedAt       time.Time          `json:"createdAt"`
	CompletedAt     *time.Time         `json:"completedAt,omitempty"`
	Result          *StoredProbeResult `json:"result,omitempty"`
}

// StartProbe issues a fresh challenge; older pending ones are voided.
func (s *Service) StartProbe(ctx context.Context, actor Actor, workspaceID, instanceID string) (ProbeView, error) {
	if !actor.WorkspaceAdmin && !actor.siteAdmin() {
		return ProbeView{}, errForbidden("probe needs workspace management rights")
	}
	var out ProbeView
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		if !core.ValidID(workspaceID) || !core.ValidID(instanceID) {
			return errNotFound("instance")
		}
		var env sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT environment_hash FROM agent_instances WHERE id=$1 AND revoked_at IS NULL AND $2::uuid = ANY(workspace_ids) FOR UPDATE`, instanceID, workspaceID).Scan(&env)
		if errors.Is(err, sql.ErrNoRows) {
			return errNotFound("instance")
		}
		if err != nil {
			return err
		}
		if env.String == "" {
			return errNotConfigured("instance has not reported an environment hash yet")
		}
		pol, err := scanPolicy(tx.QueryRowContext(ctx, `SELECT `+policyCols+` FROM execution_policies WHERE workspace_id=$1 AND instance_id=$2 FOR SHARE`, workspaceID, instanceID))
		if errors.Is(err, sql.ErrNoRows) {
			return errNotConfigured("no execution policy for this instance")
		}
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE execution_probes SET status='expired',completed_at=now() WHERE workspace_id=$1 AND instance_id=$2 AND status='pending'`, workspaceID, instanceID); err != nil {
			return err
		}
		ch, err := newChallenge()
		if err != nil {
			return err
		}
		id := core.NewID()
		if _, err = tx.ExecContext(ctx, `INSERT INTO execution_probes(id,workspace_id,instance_id,policy_revision,scope_revision,challenge,environment_hash,expires_at)
VALUES($1,$2,$3,$4,$5,$6,$7,now()+make_interval(secs=>$8))`, id, workspaceID, instanceID, pol.Revision, pol.ScopeRevision, ch, env.String, ProbeTTL.Seconds()); err != nil {
			return err
		}
		ws := workspaceID
		if err = audit(ctx, tx, actor, &ws, "execution_probe.start", "agent_instance", instanceID, map[string]any{"probeId": id}); err != nil {
			return err
		}
		out, err = readProbe(ctx, tx, workspaceID, instanceID, id)
		return err
	})
	return out, err
}

func readProbe(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, workspaceID, instanceID, probeID string) (ProbeView, error) {
	if !core.ValidID(probeID) {
		return ProbeView{}, errNotFound("probe")
	}
	var v ProbeView
	var env sql.NullString
	var res []byte
	var done sql.NullTime
	err := q.QueryRowContext(ctx, `SELECT id,workspace_id,instance_id,status,policy_revision,scope_revision,environment_hash,expires_at,created_at,completed_at,result FROM execution_probes WHERE id=$1 AND workspace_id=$2 AND instance_id=$3`, probeID, workspaceID, instanceID).
		Scan(&v.ID, &v.WorkspaceID, &v.InstanceID, &v.Status, &v.PolicyRevision, &v.ScopeRevision, &env, &v.ExpiresAt, &v.CreatedAt, &done, &res)
	if errors.Is(err, sql.ErrNoRows) {
		return ProbeView{}, errNotFound("probe")
	}
	if err != nil {
		return ProbeView{}, err
	}
	v.EnvironmentHash = env.String
	if done.Valid {
		t := done.Time
		v.CompletedAt = &t
	}
	if v.Status == "pending" && time.Now().After(v.ExpiresAt) {
		v.Status = "expired"
	}
	if len(res) > 0 {
		var r StoredProbeResult
		if json.Unmarshal(res, &r) == nil {
			v.Result = &r
		}
	}
	return v, nil
}

func (s *Service) GetProbe(ctx context.Context, workspaceID, instanceID, probeID string) (ProbeView, error) {
	if !core.ValidID(workspaceID) || !core.ValidID(instanceID) {
		return ProbeView{}, errNotFound("probe")
	}
	return readProbe(ctx, s.db, workspaceID, instanceID, probeID)
}

// LatestProbe returns the newest probe or not_found.
func (s *Service) LatestProbe(ctx context.Context, workspaceID, instanceID string) (ProbeView, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT id FROM execution_probes WHERE workspace_id=$1 AND instance_id=$2 ORDER BY created_at DESC LIMIT 1`, workspaceID, instanceID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return ProbeView{}, errNotFound("probe")
	}
	if err != nil {
		return ProbeView{}, err
	}
	return readProbe(ctx, s.db, workspaceID, instanceID, id)
}

// PendingProbes is called by check-in after the instance row is refreshed. It
// voids challenges that expired, whose scope changed or whose environment hash
// no longer matches what the instance just reported, then lists the rest.
func PendingProbes(ctx context.Context, tx *sql.Tx, instanceID string) ([]ProbeChallenge, error) {
	if _, err := tx.ExecContext(ctx, `UPDATE execution_probes pr SET status='expired',completed_at=now()
 FROM agent_instances i, execution_policies p
 WHERE pr.status='pending' AND i.id=pr.instance_id AND p.workspace_id=pr.workspace_id AND p.instance_id=pr.instance_id AND pr.instance_id=$1
  AND (pr.expires_at<=now() OR pr.scope_revision<>p.scope_revision OR pr.environment_hash IS DISTINCT FROM i.environment_hash)`, instanceID); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT pr.id,pr.workspace_id,pr.challenge,pr.expires_at,COALESCE(pr.environment_hash,''),pr.scope_revision,pr.policy_revision
 FROM execution_probes pr WHERE pr.instance_id=$1 AND pr.status='pending' ORDER BY pr.created_at`, instanceID)
	if err != nil {
		return nil, err
	}
	var out []ProbeChallenge
	for rows.Next() {
		var c ProbeChallenge
		if err := rows.Scan(&c.ProbeID, &c.WorkspaceID, &c.Challenge, &c.ExpiresAt, &c.EnvironmentHash, &c.ScopeRevision, &c.PolicyRevision); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, c)
	}
	rows.Close()
	for i := range out {
		p, err := scanPolicy(tx.QueryRowContext(ctx, `SELECT `+policyCols+` FROM execution_policies WHERE workspace_id=$1 AND instance_id=$2`, out[i].WorkspaceID, instanceID))
		if err != nil {
			return nil, err
		}
		out[i].Directory = p.Directory
		login := p.loginOrigins()
		out[i].Sites = []ProbeSite{}
		for _, o := range p.Origins {
			site := ProbeSite{Origin: o, Path: "/", LoginDependent: login[o]}
			for _, c := range p.SiteChecks {
				if c.Origin == o {
					site.Path = firstNonEmpty(c.Path, "/")
					site.Marker = c.Marker
				}
			}
			out[i].Sites = append(out[i].Sites, site)
		}
	}
	if out == nil {
		out = []ProbeChallenge{}
	}
	return out, nil
}

// SubmitProbeResult validates and consumes one challenge. Wrong challenge text
// does not consume it; expiry, drift, scope change or reuse are probe_stale.
func SubmitProbeResult(ctx context.Context, db *sql.DB, instanceID, probeID string, res ProbeResult) (ProbeView, error) {
	var out ProbeView
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if !core.ValidID(probeID) {
		return out, errNotFound("probe")
	}
	var ws, status, challenge string
	var env sql.NullString
	var scope int64
	var expired bool
	err = tx.QueryRowContext(ctx, `SELECT workspace_id,status,challenge,environment_hash,scope_revision,expires_at<=now() FROM execution_probes WHERE id=$1 AND instance_id=$2 FOR UPDATE`, probeID, instanceID).
		Scan(&ws, &status, &challenge, &env, &scope, &expired)
	if errors.Is(err, sql.ErrNoRows) {
		return out, errNotFound("probe")
	}
	if err != nil {
		return out, err
	}
	stale := func(why string) error {
		if _, e := tx.ExecContext(ctx, `UPDATE execution_probes SET status='expired',completed_at=now() WHERE id=$1 AND status='pending'`, probeID); e != nil {
			return e
		}
		if e := tx.Commit(); e != nil {
			return e
		}
		return errProbeStale("%s", why)
	}
	if status != "pending" {
		return out, errProbeStale("challenge already used or void")
	}
	if subtle.ConstantTimeCompare([]byte(challenge), []byte(res.Challenge)) != 1 {
		return out, errForbidden("challenge mismatch")
	}
	if expired {
		return out, stale("challenge expired")
	}
	var curEnv sql.NullString
	var revoked sql.NullTime
	if err = tx.QueryRowContext(ctx, `SELECT environment_hash,revoked_at FROM agent_instances WHERE id=$1 FOR SHARE`, instanceID).Scan(&curEnv, &revoked); err != nil {
		return out, err
	}
	if revoked.Valid {
		return out, errGrantRevoked("instance revoked")
	}
	pol, err := scanPolicy(tx.QueryRowContext(ctx, `SELECT `+policyCols+` FROM execution_policies WHERE workspace_id=$1 AND instance_id=$2 FOR UPDATE`, ws, instanceID))
	if errors.Is(err, sql.ErrNoRows) {
		return out, stale("policy removed")
	}
	if err != nil {
		return out, err
	}
	switch {
	case res.EnvironmentHash != env.String || curEnv.String != env.String:
		return out, stale("environment changed since the challenge was issued")
	case res.ScopeRevision != scope || pol.ScopeRevision != scope:
		return out, stale("scope changed since the challenge was issued")
	}
	items := EvaluateProbe(pol, res)
	status = "failed"
	if itemsPassed(items) {
		status = "passed"
	}
	stored, _ := json.Marshal(StoredProbeResult{Items: items, Browser: res.Browser.Name + "/" + res.Browser.Version, Versions: res.Versions, DurationMS: res.DurationMS})
	if _, err = tx.ExecContext(ctx, `UPDATE execution_probes SET status=$2,result=$3,completed_at=now() WHERE id=$1`, probeID, status, string(stored)); err != nil {
		return out, err
	}
	if status == "passed" {
		if _, err = tx.ExecContext(ctx, `UPDATE execution_policies SET environment_hash=$2 WHERE id=$1`, pol.ID, res.EnvironmentHash); err != nil {
			return out, err
		}
	}
	detail, _ := json.Marshal(map[string]any{"probeId": probeID, "status": status})
	if _, err = tx.ExecContext(ctx, `INSERT INTO agent_audit(actor_kind,actor_id,workspace_id,action,target_type,target_id,detail) VALUES('instance',$1,$2,'execution_probe.result','agent_instance',$1,$3)`, instanceID, ws, string(detail)); err != nil {
		return out, err
	}
	out, err = readProbe(ctx, tx, ws, instanceID, probeID)
	if err != nil {
		return out, err
	}
	return out, tx.Commit()
}

// ---- eligibility ----

type ManagedAlternative struct {
	Available              bool   `json:"available"`
	RequiresExplicitChoice bool   `json:"requiresExplicitChoice"`
	Note                   string `json:"note"`
}

type Eligibility struct {
	Stage                 Stage              `json:"stage"`
	Eligible              bool               `json:"eligible"`
	Reasons               []string           `json:"reasons"`
	RequireManagedRecheck bool               `json:"requireManagedRecheck"`
	ManagedAlternative    ManagedAlternative `json:"managedAlternative"`
}

type rowQuerier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// EligibilityFor intersects stage policy, capability and a still valid probe.
// (Assignment is checked by ResolveRoute.) It never switches to managed
// execution: the alternative is only described.
func EligibilityFor(ctx context.Context, q rowQuerier, workspaceID, instanceID string, stage Stage) (Eligibility, error) {
	e := Eligibility{Stage: stage, Reasons: []string{}, ManagedAlternative: ManagedAlternative{Available: true, RequiresExplicitChoice: true,
		Note: "managed Worker execution is the default; choose it explicitly, it is never switched automatically"}}
	fail := func(reason string) (Eligibility, error) { e.Reasons = append(e.Reasons, reason); return e, nil }
	var env sql.NullString
	var caps []byte
	var revoked sql.NullTime
	var inWs bool
	err := q.QueryRowContext(ctx, `SELECT environment_hash,capabilities,revoked_at,$2::uuid = ANY(workspace_ids) FROM agent_instances WHERE id=$1`, instanceID, workspaceID).Scan(&env, &caps, &revoked, &inWs)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && (revoked.Valid || !inWs)) {
		return fail("instance_unavailable")
	}
	if err != nil {
		return e, err
	}
	var polID string
	var scope int64
	var stages []string
	var recheck bool
	err = q.QueryRowContext(ctx, `SELECT id,scope_revision,stages,require_managed_recheck FROM execution_policies WHERE workspace_id=$1 AND instance_id=$2`, workspaceID, instanceID).Scan(&polID, &scope, pq.Array(&stages), &recheck)
	if errors.Is(err, sql.ErrNoRows) {
		return fail("policy_missing")
	}
	if err != nil {
		return e, err
	}
	e.RequireManagedRecheck = recheck
	if !containsStr(stages, string(stage)) {
		e.Reasons = append(e.Reasons, "stage_not_delegated")
	}
	if !StageOpen(stage) {
		e.Reasons = append(e.Reasons, ReasonStageNotOpen)
	}
	var c struct {
		Browsers []string `json:"browsers"`
	}
	_ = json.Unmarshal(caps, &c)
	hasChromium := false
	for _, b := range c.Browsers {
		if strings.EqualFold(b, "chromium") {
			hasChromium = true
		}
	}
	if !hasChromium {
		e.Reasons = append(e.Reasons, "capability_missing")
	}
	if env.String == "" {
		e.Reasons = append(e.Reasons, "environment_unknown")
	}
	var pStatus string
	var pScope int64
	var pEnv sql.NullString
	var fresh bool
	err = q.QueryRowContext(ctx, `SELECT status,scope_revision,environment_hash,COALESCE(completed_at > now()-make_interval(secs=>$3),false) FROM execution_probes
 WHERE workspace_id=$1 AND instance_id=$2 AND status IN ('passed','failed') ORDER BY completed_at DESC,created_at DESC LIMIT 1`, workspaceID, instanceID, ProbeValidity.Seconds()).Scan(&pStatus, &pScope, &pEnv, &fresh)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		e.Reasons = append(e.Reasons, "probe_missing")
	case err != nil:
		return e, err
	case pStatus != "passed":
		e.Reasons = append(e.Reasons, "probe_failed")
	case pScope != scope:
		e.Reasons = append(e.Reasons, "probe_scope_changed")
	case pEnv.String != env.String:
		e.Reasons = append(e.Reasons, "environment_drift")
	case !fresh:
		e.Reasons = append(e.Reasons, "probe_expired")
	}
	e.Eligible = len(e.Reasons) == 0
	return e, nil
}

// EligibilityError is the refusal ResolveRoute returns: reasons plus the
// managed alternative, never an automatic switch.
func eligibilityError(e Eligibility) error {
	return errNotConfigured("delegated execution not eligible (%s); managed execution is available only by explicit choice", strings.Join(e.Reasons, ","))
}

// Eligibility is EligibilityFor on the service database.
func (s *Service) Eligibility(ctx context.Context, workspaceID, instanceID string, stage Stage) (Eligibility, error) {
	return EligibilityFor(ctx, s.db, workspaceID, instanceID, stage)
}

// ClaimProbeGate is the SQL condition bridge claim appends to its candidate
// query (aliases d = agent_dispatches, p = execution_policies). It mirrors
// EligibilityFor: newest finished probe passed, same scope and environment,
// still fresh, and chromium declared. A queued Run without it stays unclaimed.
const ClaimProbeGate = ` AND d.stage IN ` + openStagesSQL + ` AND EXISTS (SELECT 1 FROM agent_instances gi WHERE gi.id=d.instance_id AND gi.revoked_at IS NULL AND gi.environment_hash IS NOT NULL
   AND gi.capabilities->'browsers' ? 'chromium'
   AND (SELECT (x.status='passed' AND x.scope_revision=p.scope_revision AND x.environment_hash IS NOT DISTINCT FROM gi.environment_hash
        AND x.completed_at > now() - interval '12 hours')
        FROM execution_probes x WHERE x.workspace_id=d.workspace_id AND x.instance_id=d.instance_id AND x.status IN ('passed','failed')
        ORDER BY x.completed_at DESC, x.created_at DESC LIMIT 1) IS TRUE)`
