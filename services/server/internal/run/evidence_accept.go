package run

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"html"
	"sort"
	"strings"
	"time"

	"github.com/whippet/whippet/services/server/internal/bridge"
	"github.com/whippet/whippet/services/server/internal/core"
)

// Evidence statuses persisted in execution_evidence.status.
const (
	EvidenceAccepted        = "accepted"
	EvidenceFailed          = "failed"
	EvidenceRejected        = "rejected"
	EvidenceStale           = "stale"
	EvidenceRequiresRecheck = "requires_recheck"
)

type evidenceAssertion struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}
type evidenceTest struct {
	ID         string              `json:"id"`
	Status     string              `json:"status"`
	Assertions []evidenceAssertion `json:"assertions"`
}
type evidenceArtifact struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	SHA256 string `json:"sha256"`
	Bytes  int64  `json:"bytes"`
}

// evidenceDoc is contracts/agent-access-v1.md §3. Decoding is strict: an unknown field is a rejection.
type evidenceDoc struct {
	WorkspaceID     string             `json:"workspaceId"`
	RunID           string             `json:"runId"`
	InstanceID      string             `json:"instanceId"`
	Stage           string             `json:"stage"`
	Revision        int                `json:"revision"`
	BundleHash      string             `json:"bundleHash"`
	ScriptHash      string             `json:"scriptHash"`
	EnvironmentHash string             `json:"environmentHash"`
	ScopeRevision   int64              `json:"scopeRevision"`
	PolicyRevision  int64              `json:"policyRevision"`
	Challenge       string             `json:"challenge"`
	Playwright      string             `json:"playwright"`
	Browser         string             `json:"browser"`
	BrowserVersion  string             `json:"browserVersion"`
	StartedAt       string             `json:"startedAt"`
	EndedAt         string             `json:"endedAt"`
	Status          string             `json:"status"`
	Tests           []evidenceTest     `json:"tests"`
	Artifacts       []evidenceArtifact `json:"artifacts"`
}

// reportDoc is the content of the kind=report attachment: the executor's own record of results,
// which Whippet parses and compares with the evidence summary and with the frozen expectation.
type reportDoc struct {
	Schema     int            `json:"schema"`
	RunID      string         `json:"runId"`
	Challenge  string         `json:"challenge"`
	BundleHash string         `json:"bundleHash"`
	ScriptHash string         `json:"scriptHash"`
	Tests      []evidenceTest `json:"tests"`
}

// EvidenceAcceptor implements bridge.EvidenceSink. Reports (optional) stores the readable
// report.html of an accepted result; without it the run can never have a ready report.
type EvidenceAcceptor struct{ Reports ArtifactStorage }

type jobRow struct {
	workspace, instance, testID, bundle, script, kind, challenge, env string
	revision                                                          int
	expected                                                          []ExpectedTest
	independent, requireRecheck                                       bool
	scope, policy, account                                            int64
	consumed                                                          bool
}

func normHash(h string) string { return strings.TrimPrefix(h, "sha256:") }

// Accept judges one evidence submission inside the submit transaction. Every verdict, including
// rejection, is recorded (the failed record is kept); the Run is settled to match.
func (a EvidenceAcceptor) Accept(ctx context.Context, tx *sql.Tx, l bridge.Lease, submitID string, raw json.RawMessage) (bridge.EvidenceOutcome, error) {
	var j jobRow
	var exp []byte
	var consumed sql.NullTime
	var env sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT workspace_id,instance_id,test_id,revision,bundle_hash,script_hash,script_kind,expected_tests,independent,challenge,environment_hash,scope_revision,policy_revision,account_revision,require_recheck,consumed_at
 FROM validation_jobs WHERE run_id=$1 FOR UPDATE`, l.RunID).
		Scan(&j.workspace, &j.instance, &j.testID, &j.revision, &j.bundle, &j.script, &j.kind, &exp, &j.independent, &j.challenge, &env, &j.scope, &j.policy, &j.account, &j.requireRecheck, &consumed)
	if err != nil {
		return bridge.EvidenceOutcome{}, core.DBError(err)
	}
	j.env, j.consumed = env.String, consumed.Valid
	if json.Unmarshal(exp, &j.expected) != nil || j.workspace != l.WorkspaceID || j.instance != l.InstanceID {
		return bridge.EvidenceOutcome{}, core.ErrConflict
	}
	var doc evidenceDoc
	status, reason := EvidenceRejected, ""
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&doc) != nil {
		reason = "malformed"
	} else {
		status, reason = a.judge(ctx, tx, l, j, doc)
	}
	// A challenge is spent by its first submission, whatever the verdict.
	if _, err = tx.ExecContext(ctx, `UPDATE validation_jobs SET consumed_at=now() WHERE run_id=$1 AND consumed_at IS NULL`, l.RunID); err != nil {
		return bridge.EvidenceOutcome{}, err
	}
	reported := doc.Status
	var recheckRun sql.NullString
	if l.Stage == "validate" && status == EvidenceAccepted && (j.requireRecheck || !j.independent) {
		status = EvidenceRequiresRecheck
		if j.requireRecheck {
			reason = "managed_recheck_required"
		} else {
			reason = "not_independently_comparable"
		}
	}
	if status == EvidenceAccepted || status == EvidenceRequiresRecheck {
		if err = a.release(ctx, tx, l, doc); err != nil {
			return bridge.EvidenceOutcome{}, err
		}
	}
	if status == EvidenceRequiresRecheck {
		id, e := enqueueManagedRecheck(ctx, tx, l.RunID)
		if e != nil {
			return bridge.EvidenceOutcome{}, e
		}
		recheckRun = sql.NullString{String: id, Valid: true}
	}
	manifest, _ := json.Marshal(map[string]any{"submitId": submitID, "doc": json.RawMessage(sanitizeManifest(raw))})
	hashes, _ := json.Marshal(doc.Artifacts)
	// Only the nonce this job issued is recorded (and indexed unique); a foreign or replayed one is not.
	var challenge any
	if doc.Challenge == j.challenge {
		challenge = doc.Challenge
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO execution_evidence(id,attempt_id,run_id,workspace_id,instance_id,stage,status,reason,script_hash,bundle_hash,environment_hash,manifest,artifact_hashes,revision,challenge,scope_revision,policy_revision,account_revision,reported_status,reason_code,recheck_run_id)
 VALUES($1,$2,$3,$4,$5,$21,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20)
`,
		core.NewID(), l.AttemptID, l.RunID, l.WorkspaceID, l.InstanceID, status, reason, j.script, j.bundle, nullable(j.env), string(manifest), string(hashes), j.revision, challenge, j.scope, j.policy, j.account, nullable(reported), reason, recheckRun, l.Stage); err != nil {
		return bridge.EvidenceOutcome{}, err
	}
	if err = settleRun(ctx, tx, l.RunID, status, reason); err != nil {
		return bridge.EvidenceOutcome{}, err
	}
	if err = evidenceAudit(ctx, tx, "bridge", l.InstanceID, l.WorkspaceID, "bridge.evidence_"+status, l.RunID, map[string]any{"reason": reason, "revision": j.revision, "attemptId": l.AttemptID}); err != nil {
		return bridge.EvidenceOutcome{}, err
	}
	return bridge.EvidenceOutcome{Status: status, Reason: reason}, nil
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// sanitizeManifest keeps what the evidence says about itself and drops nothing that could be a secret
// holder: the document is structured data validated field by field, free text only appears in ids.
func sanitizeManifest(raw json.RawMessage) []byte {
	if json.Valid(raw) && len(raw) <= 64<<10 {
		return raw
	}
	return []byte(`{}`)
}

// judge returns the verdict for a decoded document. Order matters only for the reason reported.
func (a EvidenceAcceptor) judge(ctx context.Context, tx *sql.Tx, l bridge.Lease, j jobRow, d evidenceDoc) (string, string) {
	rej := func(r string) (string, string) { return EvidenceRejected, r }
	if d.Stage != l.Stage || !agentaccess.FormalStage(agentaccess.Stage(l.Stage)) {
		return rej("stage_mismatch")
	}
	if d.RunID != l.RunID || d.WorkspaceID != l.WorkspaceID || d.InstanceID != l.InstanceID {
		return rej("identity_mismatch")
	}
	if d.Challenge == "" || len(d.Challenge) > 128 {
		return rej("challenge_mismatch")
	}
	if d.Challenge != j.challenge {
		var other int
		_ = tx.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM validation_jobs WHERE challenge=$1)+(SELECT count(*) FROM execution_evidence WHERE challenge=$1)`, d.Challenge).Scan(&other)
		if other > 0 {
			return rej("nonce_replayed")
		}
		return rej("challenge_mismatch")
	}
	if j.consumed {
		return rej("nonce_replayed")
	}
	if d.Revision != j.revision || normHash(d.BundleHash) != j.bundle || normHash(d.ScriptHash) != j.script {
		return rej("version_mismatch")
	}
	// What Whippet froze at issue must still be what is current: revision, scope, policy, environment, instance.
	if l.Stage == "validate" {
		var curRev sql.NullInt64
		_ = tx.QueryRowContext(ctx, `SELECT current_revision FROM drafts WHERE test_id=$1`, j.testID).Scan(&curRev)
		if curRev.Valid && int(curRev.Int64) != j.revision {
			return EvidenceStale, "revision_superseded"
		}
	}
	var scope, policy, account int64
	var env sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT scope_revision,revision,account_revision,environment_hash FROM execution_policies WHERE workspace_id=$1 AND instance_id=$2`, l.WorkspaceID, l.InstanceID).Scan(&scope, &policy, &account, &env); err != nil {
		return EvidenceStale, "policy_missing"
	}
	if d.ScopeRevision != j.scope || d.PolicyRevision != j.policy || scope != j.scope || policy != j.policy || account != j.account {
		return EvidenceStale, "scope_or_policy_changed"
	}
	if d.EnvironmentHash == "" || (j.env != "" && d.EnvironmentHash != j.env) || (env.Valid && j.env != "" && env.String != j.env) {
		return EvidenceStale, "environment_changed"
	}
	if d.Playwright == "" || d.BrowserVersion == "" || d.Browser != "chromium" {
		return rej("runtime_missing")
	}
	if reason := checkTimes(d, l); reason != "" {
		return rej(reason)
	}
	if status, reason := checkTests(j, d); status != "" {
		return status, reason
	}
	rep, reason := a.checkArtifacts(ctx, tx, l, d)
	if reason != "" {
		return rej(reason)
	}
	if reason = compareReport(rep, d, j); reason != "" {
		return rej(reason)
	}
	if d.Status == "failed" {
		return EvidenceFailed, "tests_failed"
	}
	return EvidenceAccepted, ""
}

func checkTimes(d evidenceDoc, l bridge.Lease) string {
	s, e1 := time.Parse(time.RFC3339, d.StartedAt)
	e, e2 := time.Parse(time.RFC3339, d.EndedAt)
	now := time.Now()
	if e1 != nil || e2 != nil || e.Before(s) || e.After(now.Add(2*time.Minute)) || s.Before(now.Add(-time.Hour)) || e.After(l.DeadlineAt.Add(time.Minute)) {
		return "time_invalid"
	}
	return ""
}

// checkTests compares the reported tests with the frozen expectation. Empty sets, missing tests, skipped
// or missing required assertions, duplicates and a summary that contradicts its tests are refused.
func checkTests(j jobRow, d evidenceDoc) (string, string) {
	if len(d.Tests) == 0 {
		return EvidenceRejected, "empty_tests"
	}
	if d.Status != "passed" && d.Status != "failed" {
		return EvidenceRejected, "status_invalid"
	}
	byID := map[string]evidenceTest{}
	allPassed := true
	for _, t := range d.Tests {
		if !evidenceIDPattern.MatchString(t.ID) {
			return EvidenceRejected, "test_id_invalid"
		}
		if _, dup := byID[t.ID]; dup {
			return EvidenceRejected, "duplicate_test"
		}
		if t.Status != "passed" && t.Status != "failed" && t.Status != "skipped" {
			return EvidenceRejected, "status_invalid"
		}
		seen := map[string]bool{}
		for _, x := range t.Assertions {
			if !evidenceIDPattern.MatchString(x.ID) || seen[x.ID] || (x.Status != "passed" && x.Status != "failed" && x.Status != "skipped") {
				return EvidenceRejected, "assertion_invalid"
			}
			seen[x.ID] = true
		}
		byID[t.ID] = t
		allPassed = allPassed && t.Status == "passed"
	}
	if (d.Status == "passed") != allPassed {
		return EvidenceRejected, "status_inconsistent"
	}
	// A failed run legitimately leaves later assertions unexecuted; a result claiming success may not.
	// Either way nothing here lets such a result be adopted: failed evidence never publishes.
	for _, want := range j.expected {
		got, ok := byID[want.ID]
		if !ok {
			return EvidenceRejected, "test_missing"
		}
		have := map[string]string{}
		for _, x := range got.Assertions {
			have[x.ID] = x.Status
		}
		for _, id := range want.Assertions {
			switch have[id] {
			case "":
				if d.Status == "passed" {
					return EvidenceRejected, "assertion_missing"
				}
			case "skipped":
				if d.Status == "passed" {
					return EvidenceRejected, "assertion_skipped"
				}
			}
		}
	}
	if len(j.expected) > 0 && len(byID) != len(j.expected) {
		return EvidenceRejected, "unexpected_test"
	}
	if j.independent && d.Status == "passed" {
		for _, t := range d.Tests {
			for _, x := range t.Assertions {
				if x.Status != "passed" {
					return EvidenceRejected, "status_inconsistent"
				}
			}
		}
	}
	return "", ""
}

// checkArtifacts requires every declared attachment to exist for this attempt with the declared digest and
// size over the stored bytes, exactly one report, and no undeclared extras. It returns the parsed report.
func (a EvidenceAcceptor) checkArtifacts(ctx context.Context, tx *sql.Tx, l bridge.Lease, d evidenceDoc) (*reportDoc, string) {
	if len(d.Artifacts) == 0 || len(d.Artifacts) > 16 {
		return nil, "report_missing"
	}
	declared := map[string]evidenceArtifact{}
	reports := 0
	for _, x := range d.Artifacts {
		if !evidenceIDPattern.MatchString(x.ID) || declared[x.ID].ID != "" {
			return nil, "artifact_invalid"
		}
		declared[x.ID] = x
		if x.Kind == "report" {
			reports++
		}
	}
	if reports != 1 {
		return nil, "report_missing"
	}
	rows, err := tx.QueryContext(ctx, `SELECT artifact_id,kind,sha256,size_bytes,content FROM evidence_artifacts WHERE attempt_id=$1 ORDER BY artifact_id`, l.AttemptID)
	if err != nil {
		return nil, "artifact_missing"
	}
	defer rows.Close()
	stored := map[string]bool{}
	var report *reportDoc
	for rows.Next() {
		var id, kind, digest string
		var size int64
		var content []byte
		if rows.Scan(&id, &kind, &digest, &size, &content) != nil {
			return nil, "artifact_missing"
		}
		x, ok := declared[id]
		if !ok {
			return nil, "artifact_undeclared"
		}
		sum := sha256.Sum256(content)
		real := "sha256:" + hex.EncodeToString(sum[:])
		if x.Kind != kind || x.SHA256 != digest || real != digest || x.Bytes != size || int64(len(content)) != size {
			return nil, "artifact_hash_mismatch"
		}
		stored[id] = true
		if kind == "report" {
			var r reportDoc
			dec := json.NewDecoder(bytes.NewReader(content))
			dec.DisallowUnknownFields()
			if dec.Decode(&r) != nil || r.Schema != 1 {
				return nil, "report_unreadable"
			}
			report = &r
		}
	}
	if rows.Err() != nil {
		return nil, "artifact_missing"
	}
	for id := range declared {
		if !stored[id] {
			return nil, "artifact_missing"
		}
	}
	if report == nil {
		return nil, "report_missing"
	}
	return report, ""
}

// compareReport makes the attachment, not the summary, the source of truth: the report must be for this run,
// challenge and bundle, and its per-test results must equal the evidence tests.
func compareReport(r *reportDoc, d evidenceDoc, j jobRow) string {
	if r.RunID != d.RunID || r.Challenge != j.challenge || normHash(r.BundleHash) != j.bundle || normHash(r.ScriptHash) != j.script {
		return "report_mismatch"
	}
	if canonicalTests(r.Tests) != canonicalTests(d.Tests) {
		return "report_mismatch"
	}
	return ""
}

func canonicalTests(ts []evidenceTest) string {
	out := make([]string, 0, len(ts))
	for _, t := range ts {
		as := make([]string, 0, len(t.Assertions))
		for _, x := range t.Assertions {
			as = append(as, x.ID+"="+x.Status)
		}
		sort.Strings(as)
		out = append(out, t.ID+"="+t.Status+"["+strings.Join(as, ",")+"]")
	}
	sort.Strings(out)
	return strings.Join(out, ";")
}

// release makes the verified report (and screenshots) readable and writes the server-rendered report.html
// that publication proof reads. Trace and video stay quarantined: their content cannot be confirmed safe.
func (a EvidenceAcceptor) release(ctx context.Context, tx *sql.Tx, l bridge.Lease, d evidenceDoc) error {
	if _, err := tx.ExecContext(ctx, `UPDATE evidence_artifacts SET state='released' WHERE attempt_id=$1 AND kind IN ('report','screenshot')`, l.AttemptID); err != nil {
		return err
	}
	if a.Reports == nil {
		return nil
	}
	var b strings.Builder
	b.WriteString("<!doctype html><meta charset=utf-8><title>Delegated validation report</title><h1>Delegated validation report</h1>")
	fmt.Fprintf(&b, "<p>run %s · revision %d · %s %s · playwright %s</p>", html.EscapeString(d.RunID), d.Revision, html.EscapeString(d.Browser), html.EscapeString(d.BrowserVersion), html.EscapeString(d.Playwright))
	for _, t := range d.Tests {
		fmt.Fprintf(&b, "<h2>%s — %s</h2><ul>", html.EscapeString(t.ID), html.EscapeString(t.Status))
		for _, x := range t.Assertions {
			fmt.Fprintf(&b, "<li>%s — %s</li>", html.EscapeString(x.ID), html.EscapeString(x.Status))
		}
		b.WriteString("</ul>")
	}
	saved, err := a.Reports.Save(l.RunID, l.AttemptID, "report.html", strings.NewReader(b.String()))
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO artifacts(run_id,name,attempt_id,storage_key,size_bytes,sha256) VALUES($1,'report.html',$2,$3,$4,$5)
 ON CONFLICT (run_id,name) DO NOTHING`, l.RunID, l.AttemptID, saved.StorageKey, saved.Size, saved.SHA256); err != nil {
		return err
	}
	// The same statistics shape the managed path stores, derived here from the verified tests, so the acceptance
	// summary and the history views read a delegated result exactly like a managed one.
	start, _ := time.Parse(time.RFC3339, d.StartedAt)
	end, _ := time.Parse(time.RFC3339, d.EndedAt)
	stats, _ := json.Marshal(map[string]any{"stats": map[string]any{"expected": len(d.Tests), "unexpected": 0, "flaky": 0, "skipped": 0, "duration": end.Sub(start).Milliseconds()}, "errors": []any{}})
	saved, err = a.Reports.Save(l.RunID, l.AttemptID, "results.json", bytes.NewReader(stats))
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO artifacts(run_id,name,attempt_id,storage_key,size_bytes,sha256) VALUES($1,'results.json',$2,$3,$4,$5)
 ON CONFLICT (run_id,name) DO NOTHING`, l.RunID, l.AttemptID, saved.StorageKey, saved.Size, saved.SHA256)
	return err
}

// settleRun moves the validation Run to the state the verdict implies. accepted and requires_recheck both
// leave a succeeded Run (a finished delegated execution); the publication gate, not the Run status, decides
// whether the result may be published.
func settleRun(ctx context.Context, tx *sql.Tx, runID, status, reason string) error {
	if status == EvidenceAccepted || status == EvidenceRequiresRecheck {
		_, err := tx.ExecContext(ctx, `UPDATE runs SET status='succeeded',finished_at=now() WHERE id=$1 AND status IN ('running','collecting')`, runID)
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE runs SET status='failed',finished_at=now(),error=$2 WHERE id=$1 AND status IN ('running','collecting')`, runID, "evidence_"+status+":"+reason)
	return err
}

// enqueueManagedRecheck copies the sealed validation Run as a new queued Run that a Manager executes:
// same bundle, script, revision and context, no delegated route, so the managed path claims it.
func enqueueManagedRecheck(ctx context.Context, tx *sql.Tx, runID string) (string, error) {
	id := core.NewID()
	_, err := tx.ExecContext(ctx, `INSERT INTO runs(id,test_id,kind,draft_revision,script_snapshot,script_hash,timeout_ms,workspace_settings,editing_session_id,workspace_id,workspace_context,script_origin,authorization_revision,scope_proposal_id,files_snapshot,bundle_hash,bundle_metadata)
 SELECT $2,test_id,'validation',draft_revision,script_snapshot,script_hash,timeout_ms,workspace_settings,editing_session_id,workspace_id,workspace_context,script_origin,authorization_revision,scope_proposal_id,files_snapshot,bundle_hash,bundle_metadata FROM runs WHERE id=$1`, runID, id)
	return id, err
}
