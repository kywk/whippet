package run

import (
	"context"
	"database/sql"
	"encoding/json"
	"maps"
	"slices"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

const MaxRetestChecks = 32

type RetestTarget struct {
	ProjectSlug      string `json:"projectSlug"`
	Environment      string `json:"environment"`
	DeploymentID     string `json:"deploymentId"`
	ArtifactRevision string `json:"artifactRevision"`
	Origin           string `json:"origin"`
	ProofPath        string `json:"proofPath"`
}

type RetestObservation struct {
	DeploymentID     string            `json:"deploymentId"`
	ArtifactRevision string            `json:"artifactRevision"`
	Verified         bool              `json:"verified"`
	Checks           map[string]string `json:"checks,omitempty"`
}

func (o RetestObservation) valid() bool {
	if !inspectionIdentifier.MatchString(o.DeploymentID) || !inspectionIdentifier.MatchString(o.ArtifactRevision) ||
		len(o.Checks) > 128 || !o.Verified && len(o.Checks) > 0 {
		return false
	}
	for digest, status := range o.Checks {
		if !inspectionDigest.MatchString(digest) || status != "passed" && status != "failed" {
			return false
		}
	}
	return true
}

type publishedRunExtension interface {
	prior(context.Context, *sql.Tx) (string, error)
	matches(workspaceID, version string, snapshot *workspace.WorkspaceContext) bool
	record(context.Context, *sql.Tx, string) error
}

type retestSchedule struct {
	inspectionSchedule
	target    RetestTarget
	checkPlan map[string]string
}

type RetestCheckResult struct {
	CheckKey string `json:"checkKey"`
	Status   string `json:"status"`
}

type RetestResult struct {
	InspectionResult
	DeploymentID      string              `json:"deploymentId"`
	ArtifactRevision  string              `json:"artifactRevision"`
	AttemptGeneration int                 `json:"attemptGeneration,omitempty"`
	Checks            []RetestCheckResult `json:"checks"`
}

func (p *Service) DeploymentRetest(ctx context.Context, source *InspectionSource, runID string) (RetestResult, error) {
	var item RetestResult
	item.Purpose = "deployment_retest"
	tx, err := p.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return item, err
	}
	defer tx.Rollback()
	row, err := readRetest(ctx, tx, source, runID)
	item = row.result
	if err != nil {
		return item, core.DBError(err)
	}
	test, approved := source.test(item.TestID)
	if !approved || !slices.Contains(test.VersionIDs, item.VersionID) {
		return item, core.ErrNotFound
	}
	if !core.Terminal(item.Status) || row.ended == nil {
		return item, core.ErrConflict
	}
	item.FinishedAt = row.ended.UTC()
	if item.StartedAt != nil {
		started := item.StartedAt.UTC()
		item.StartedAt = &started
	}
	if item.AttemptID != nil {
		item.AttemptGeneration = 1 // A Run has one immutable attempt; retry schedules reserve a different Run.
	}
	var plan map[string]string
	if json.Unmarshal(row.plan, &plan) != nil || len(plan) == 0 || len(plan) > MaxRetestChecks {
		return item, core.ErrConflict
	}
	p.retestEvidence(ctx, tx, &item, test, plan, row.observed, row.scopeCurrent, row.reportKey, row.reportSize)
	return item, tx.Commit()
}

func (p *Service) retestEvidence(ctx context.Context, tx *sql.Tx, item *RetestResult, test InspectionTest,
	plan map[string]string, observedRaw []byte, scopeCurrent bool, reportKey sql.NullString, reportSize sql.NullInt64) {
	keys := slices.Sorted(maps.Keys(plan))
	item.Checks = make([]RetestCheckResult, 0, len(keys))
	for _, key := range keys {
		item.Checks = append(item.Checks, RetestCheckResult{CheckKey: key, Status: "skipped"})
	}
	switch item.Status {
	case "cancelled", "timed_out":
		item.Outcome = item.Status
		return
	case "interrupted":
		item.Outcome = "infrastructure"
		return
	}
	item.Outcome = "unverified"
	if len(observedRaw) == 0 && item.Status == "failed" {
		item.Outcome = "infrastructure"
		return
	}
	var observation RetestObservation
	if !scopeCurrent || item.AttemptID == nil || item.StartedAt == nil ||
		json.Unmarshal(observedRaw, &observation) != nil || !observation.valid() || !observation.Verified ||
		observation.DeploymentID != item.DeploymentID || observation.ArtifactRevision != item.ArtifactRevision ||
		!p.ReportReady(reportKey, reportSize) {
		return
	}
	stats := p.verifiedRunStats(ctx, tx, item.RunID, *item.AttemptID)
	if stats == nil {
		return
	}
	current := test.Checks()
	passed := 0
	var failed []string
	for _, key := range keys {
		if current[key] != plan[key] {
			return
		}
		switch observation.Checks[plan[key]] {
		case "passed":
			passed++
		case "failed":
			failed = append(failed, key)
		}
	}
	if item.Status == "succeeded" && passed == len(keys) && len(failed) == 0 && stats.Expected > 0 && stats.Unexpected == 0 {
		item.Outcome = "passed"
	} else if item.Status == "failed" && len(failed) > 0 && stats.Unexpected > 0 {
		item.Outcome = "assertion_failed"
		item.FailureSignature = core.ScriptHash("whippet.retest.assertion.v1\x00" + core.JSONText(failed))
	}
	for i, key := range keys {
		if status := observation.Checks[plan[key]]; status != "" {
			item.Checks[i].Status = status
		}
	}
	if item.Outcome == "passed" || item.Outcome == "assertion_failed" {
		item.ReportURL = "/api/runs/" + item.RunID + "/artifacts/report.html"
	}
}

type RetestRequest struct {
	TestID           string   `json:"testId"`
	VersionID        string   `json:"versionId"`
	Environment      string   `json:"environment"`
	DeploymentID     string   `json:"deploymentId"`
	ArtifactRevision string   `json:"artifactRevision"`
	CheckKeys        []string `json:"checkKeys"`
}

func (p *Service) ScheduleRetest(ctx context.Context, source *InspectionSource, body RetestRequest) (Run, error) {
	if !ValidInspectionID(body.TestID) || !ValidInspectionID(body.VersionID) ||
		!inspectionIdentifier.MatchString(body.DeploymentID) || !inspectionIdentifier.MatchString(body.ArtifactRevision) ||
		len(body.CheckKeys) == 0 || len(body.CheckKeys) > MaxRetestChecks {
		return Run{}, core.ErrInvalid
	}
	test, allowed := source.test(body.TestID)
	if !allowed || !slices.Contains(test.VersionIDs, body.VersionID) || body.Environment != source.Environment {
		return Run{}, core.ErrForbidden
	}
	configured := test.Checks()
	plan := make(map[string]string, len(body.CheckKeys))
	for i, key := range body.CheckKeys {
		if !inspectionIdentifier.MatchString(key) || i > 0 && key <= body.CheckKeys[i-1] {
			return Run{}, core.ErrInvalid
		}
		value, ok := configured[key]
		if !ok {
			return Run{}, core.ErrForbidden
		}
		plan[key] = value
	}
	target := RetestTarget{source.ProjectSlug, source.Environment, body.DeploymentID, body.ArtifactRevision,
		source.TargetOrigin, source.DeploymentProofPath}
	return p.createRun(ctx, body.TestID, retestSchedule{
		inspectionSchedule: inspectionSchedule{source: source, test: test, VersionID: body.VersionID},
		target:             target, checkPlan: plan,
	})
}
