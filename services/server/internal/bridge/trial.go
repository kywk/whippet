package bridge

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"regexp"

	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/notice"
)

// TrialApplier handles results of delegated trial stages. A trial is a trial:
// the report is recorded (counts only) in the audit trail, never as evidence,
// and the candidate that remains is applied exactly like any other candidate.
// It refuses anything that claims publication standing, a stale scope, a
// repair that lowered an assertion, or a malformed report. A result without a
// report (host used platform tools only) is recorded as a trial all the same.
type TrialApplier struct{ Inner Applier }

type trialAssertion struct {
	ID          string `json:"id"`
	Fingerprint string `json:"fingerprint"`
	Status      string `json:"status"`
}
type trialReport struct {
	Schema          int    `json:"schema"`
	Trial           bool   `json:"trial"`
	Publishable     bool   `json:"publishable"`
	Stage           string `json:"stage"`
	EnvironmentHash string `json:"environmentHash"`
	ScopeRevision   int64  `json:"scopeRevision"`
	PolicyRevision  int64  `json:"policyRevision"`
	Status          string `json:"status"`
	Reason          string `json:"reason,omitempty"`
	Counters        struct {
		LocalActions             int `json:"localActions"`
		PlanBatches              int `json:"planBatches"`
		PlatformBrowserToolCalls int `json:"platformBrowserToolCalls"`
		BlockedRequests          int `json:"blockedRequests"`
	} `json:"counters"`
	Steps      []json.RawMessage `json:"steps"`
	Assertions []trialAssertion  `json:"assertions"`
	Repair     *struct {
		BaselineDigest string `json:"baselineDigest"`
		Before         int    `json:"before"`
		After          int    `json:"after"`
		Lowered        bool   `json:"lowered"`
	} `json:"repair,omitempty"`
	Browser struct {
		Name    string `json:"name"`
		Version string `json:"version"`
		Closed  bool   `json:"closed"`
	} `json:"browser"`
	StartedAt string `json:"startedAt"`
	EndedAt   string `json:"endedAt"`
}

var (
	assertionID  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	bannedTrials = []string{"validated", "proof", "selfTest", "selfTestPassed", "evidence", "publishable", "publish", "evidenceId"}
)

func trialInvalid(reason notice.Text) error {
	return bErr(http.StatusUnprocessableEntity, "evidence_invalid", reason)
}

func (a TrialApplier) Apply(ctx context.Context, tx *sql.Tx, l Lease, submitID string, output json.RawMessage) (json.RawMessage, error) {
	if !agentaccess.TrialStage(agentaccess.Stage(l.Stage)) {
		return a.Inner.Apply(ctx, tx, l, submitID, output)
	}
	var top map[string]json.RawMessage
	if json.Unmarshal(output, &top) != nil {
		return nil, trialInvalid(notice.OutputNotObject.Text())
	}
	for _, k := range bannedTrials {
		if _, bad := top[k]; bad {
			return nil, trialInvalid(notice.TrialFieldForbidden.Text("field", k))
		}
	}
	raw, ok := top["trial"]
	if !ok {
		// Host without local execution (platform browser tools only): still a trial, nothing local to report.
		if err := audit(ctx, tx, "bridge", l.InstanceID, l.WorkspaceID, "bridge.trial_result", "attempt", l.AttemptID, map[string]any{"stage": l.Stage, "publishable": false, "report": "absent"}); err != nil {
			return nil, err
		}
		return a.Inner.Apply(ctx, tx, l, submitID, output)
	}
	delete(top, "trial")
	var r trialReport
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&r) != nil {
		return nil, trialInvalid(notice.TrialReportInvalid.Text())
	}
	if err := a.check(ctx, tx, l, r); err != nil {
		return nil, err
	}
	if err := audit(ctx, tx, "bridge", l.InstanceID, l.WorkspaceID, "bridge.trial_result", "attempt", l.AttemptID, map[string]any{
		"stage": r.Stage, "status": r.Status, "publishable": false, "localActions": r.Counters.LocalActions, "planBatches": r.Counters.PlanBatches,
		"platformBrowserToolCalls": r.Counters.PlatformBrowserToolCalls, "blockedRequests": r.Counters.BlockedRequests, "assertions": len(r.Assertions),
		"scopeRevision": r.ScopeRevision, "browserClosed": r.Browser.Closed}); err != nil {
		return nil, err
	}
	rest, err := json.Marshal(top)
	if err != nil {
		return nil, err
	}
	return a.Inner.Apply(ctx, tx, l, submitID, rest)
}

func (a TrialApplier) check(ctx context.Context, tx *sql.Tx, l Lease, r trialReport) error {
	if r.Schema != 1 || !r.Trial || r.Publishable || r.Stage != l.Stage || (r.Status != "passed" && r.Status != "failed" && r.Status != "aborted") {
		return trialInvalid(notice.TrialReportMismatch.Text())
	}
	if r.Counters.LocalActions < 0 || r.Counters.PlanBatches < 0 || r.Counters.PlatformBrowserToolCalls < 0 || r.Counters.BlockedRequests < 0 ||
		r.Counters.PlanBatches > r.Counters.LocalActions || len(r.Steps) > 1000 || len(r.Assertions) > 500 {
		return trialInvalid(notice.TrialCountsInvalid.Text())
	}
	// Scope may not have changed under the run: a result for an older scope is stale.
	var scope, policy int64
	if err := tx.QueryRowContext(ctx, `SELECT scope_revision,revision FROM execution_policies WHERE workspace_id=$1 AND instance_id=$2`, l.WorkspaceID, l.InstanceID).Scan(&scope, &policy); err != nil {
		return errStale()
	}
	if r.ScopeRevision != scope || r.PolicyRevision != policy {
		return bErr(http.StatusConflict, "lease_stale", notice.TrialPolicyChanged.Text())
	}
	seen := map[string]string{}
	for _, x := range r.Assertions {
		if !assertionID.MatchString(x.ID) || !fingerHex.MatchString(x.Fingerprint) || (x.Status != "passed" && x.Status != "failed") || seen[x.ID] != "" {
			return trialInvalid(notice.AssertionsInvalid.Text())
		}
		seen[x.ID] = x.Fingerprint
	}
	if l.Stage != "repair" {
		if r.Repair != nil {
			return trialInvalid(notice.RepairStageInvalid.Text())
		}
		return nil
	}
	base, err := RepairBaseline(ctx, tx, l.RunID)
	if err != nil || len(base) == 0 {
		return trialInvalid(notice.RepairBaselineMissing.Text())
	}
	if r.Repair == nil || r.Repair.Lowered || r.Repair.BaselineDigest != BaselineDigest(base) || r.Repair.After < r.Repair.Before || r.Repair.Before != len(base) {
		return trialInvalid(notice.RepairAssertionsReduced.Text())
	}
	for _, b := range base {
		if seen[b.ID] != b.Fingerprint {
			return trialInvalid(notice.RepairAssertionsRelaxed.Text())
		}
	}
	return nil
}
