//go:build integration

package assembly

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/core"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func TestDeploymentRetestBinding(t *testing.T) {
	p, ctx := workspaceTestDB(t)

	files, err := rundomain.NewLocalArtifacts(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p.WithRun(files)
	workspace, err := p.WorkspaceService.CreateWorkspace(ctx, "deployment fixture")
	if err != nil {
		t.Fatal(err)
	}
	const target = "http://deployment.example"
	config := workspacedomain.WorkspaceConfig{
		Name: workspace.Name, DefaultTestURL: target + "/app",
		Targets:      []workspacedomain.WorkspaceOrigin{{Name: "deployment target", Origin: target}},
		Dependencies: []workspacedomain.WorkspaceOrigin{}, ExcludedOrigins: []string{}, LoginRoles: []workspacedomain.WorkspaceRole{}, TimeoutMS: 15000,
	}
	if _, err = p.DB.ExecContext(ctx, `UPDATE workspaces SET lifecycle='active',scope_status='confirmed',
		authorization_revision=1,canonical_config=$2 WHERE id=$1`, workspace.ID, core.JSONText(config)); err != nil {
		t.Fatal(err)
	}
	workspace, err = p.WorkspaceService.Workspace(ctx, workspace.ID)
	if err != nil {
		t.Fatal(err)
	}
	item, err := p.TestcaseService.CreateTest(ctx, workspace.ID, "Todo title", "")
	if err != nil {
		t.Fatal(err)
	}
	version, staleVersion := core.NewID(), core.NewID()
	snapshot, _ := workspacedomain.SelectedContext(workspace, false)
	for i, id := range []string{staleVersion, version} {
		script := "deployment test fixture"
		if _, err = p.DB.ExecContext(ctx, `INSERT INTO test_versions
			(description,background_summary,id,test_id,version,script,script_hash,timeout_ms,workspace_settings,workspace_context,script_origin)
			VALUES ('Fixture version','Fixture background',$1,$2,$3,$4,$5,$6,$7,$8,'manual')`, id, item.ID, i+1, script, core.ScriptHash(script), workspace.TimeoutMS,
			workspacedomain.SettingsJSON(&workspacedomain.WorkspaceSettings{Revision: workspace.Revision, Sites: []workspacedomain.WorkspaceSite{},
				DefaultTestURL: target + "/app", TimeoutMS: workspace.TimeoutMS}), core.JSONText(snapshot)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = p.DB.ExecContext(ctx, `UPDATE tests SET published_version_id=$2 WHERE id=$1`, item.ID, version); err != nil {
		t.Fatal(err)
	}
	bridge, scheduler := strings.Repeat("b", 43), strings.Repeat("s", 43)
	approved := rundomain.InspectionTest{TestID: item.ID, VersionIDs: []string{version, staleVersion}, CheckKey: "blank",
		TestTitle: "save title", AssertionTitle: "ignores blank",
		RetestChecks: []rundomain.RetestCheckConfig{{CheckKey: "trim", TestTitle: "save title", AssertionTitle: "trims input"}}}
	source := rundomain.InspectionSource{WorkspaceID: workspace.ID, Environment: "qa", ProjectSlug: "sandbox-todomvc", TargetOrigin: target,
		DeploymentProofPath: "/.well-known/deployment.json", FeedbackOrigin: "https://feedback.example",
		BridgeTokenHash: core.ScriptHash(bridge), ScheduleTokenHash: core.ScriptHash(scheduler), Tests: []rundomain.InspectionTest{approved}}
	cfg := &rundomain.InspectionConfig{Sources: []rundomain.InspectionSource{source}}
	if !cfg.Valid() {
		t.Fatal("invalid retest fixture config")
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler := newFixtureAPI(p, files, nil, "fixture-manager", log).WithInspectionConfig(cfg).Handler(nil)
	call := func(method, path, bearer, body string, expected int, dst any) {
		t.Helper()
		req := httptest.NewRequest(method, fixtureOrigin+path, strings.NewReader(body))
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != expected {
			t.Fatalf("%s %s: got %d, wanted %d: %s", method, path, w.Code, expected, w.Body.String())
		}
		if dst != nil && json.Unmarshal(w.Body.Bytes(), dst) != nil {
			t.Fatal("invalid response")
		}
	}
	route := "/api/retests/workspaces/" + workspace.ID + "/runs"
	body := func(deployment, artifact, versionID string, keys ...string) string {
		return core.JSONText(map[string]any{"testId": item.ID, "versionId": versionID, "environment": "qa",
			"deploymentId": deployment, "artifactRevision": artifact, "checkKeys": keys})
	}
	const artifact = "artifact-real"
	runFor := func(deployment string) string {
		t.Helper()
		var out struct {
			RunID string `json:"runId"`
		}
		call("POST", route, scheduler, body(deployment, artifact, version, "blank", "trim"), 202, &out)
		if !core.ValidID(out.RunID) {
			t.Fatal("missing Run receipt")
		}
		return out.RunID
	}
	call("POST", route, bridge, body("deploy-a", artifact, version, "blank"), 403, nil)
	call("POST", route, scheduler, body("deploy-a", artifact, staleVersion, "blank"), 409, nil)
	call("POST", route, scheduler, body("deploy-a", artifact, version, "trim", "blank"), 400, nil)
	call("POST", route, scheduler, body("deploy-a", artifact, version, "unknown"), 403, nil)
	first := runFor("deploy-a")
	if runFor("deploy-a") != first {
		t.Fatal("deployment and test schedule created more than one Run")
	}
	call("POST", route, scheduler, body("deploy-a", "wrong", version, "blank", "trim"), 409, nil)
	call("POST", route, scheduler, body("deploy-a", artifact, version, "trim"), 409, nil)
	call("GET", route+"/"+first, scheduler, "", 403, nil)
	call("GET", route+"/"+first, bridge, "", 409, nil)
	second, third, fourth := runFor("deploy-b"), runFor("deploy-c"), runFor("deploy-d")
	if _, err = p.RunService.Cancel(ctx, fourth); err != nil {
		t.Fatal(err)
	}
	const manager = "retest-tests"
	if err = p.Nodes.RegisterManager(ctx, manager, 3); err != nil {
		t.Fatal(err)
	}
	finish := func(runID, deployment, status string, verified bool, checks map[string]string) {
		t.Helper()
		a, err := p.managerWork().Claim(ctx, manager, 3)
		if err != nil || a == nil || a.ID != runID || a.Retest == nil || a.Retest.DeploymentID != deployment ||
			a.Retest.ArtifactRevision != artifact || a.Retest.Origin != target || a.Retest.ProofPath != source.DeploymentProofPath {
			t.Fatalf("missing frozen assignment: %+v, %v", a, err)
		}
		if err = p.RunService.AddEvent(ctx, manager, a.ID, a.AttemptID, core.Event{EventID: core.NewID(), Kind: "started"}); err != nil {
			t.Fatal(err)
		}
		data := `{"stats":{"expected":1,"unexpected":0},"errors":[]}`
		if status == "failed" {
			data = `{"stats":{"expected":0,"unexpected":1},"errors":[]}`
		}
		for name, body := range map[string]string{"report.html": "<!doctype html><h1>retest</h1>", "results.json": data} {
			file, err := files.Save(a.ID, a.AttemptID, name, strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			if err = p.RunService.SaveArtifact(ctx, file); err != nil {
				t.Fatal(err)
			}
		}
		result := rundomain.Result{Status: status, Retest: &rundomain.RetestObservation{DeploymentID: deployment, ArtifactRevision: artifact, Verified: verified, Checks: checks}}
		if err = p.RunService.Complete(ctx, manager, a.ID, core.NewID(), result); !errors.Is(err, core.ErrConflict) {
			t.Fatal("unknown attempt supplied retest proof", err)
		}
		if err = p.RunService.Complete(ctx, manager, a.ID, a.AttemptID, result); err != nil {
			t.Fatal(err)
		}
		// A replay from the same attempt cannot replace the first result proof.
		result.Retest = &rundomain.RetestObservation{DeploymentID: deployment, ArtifactRevision: artifact}
		if err = p.RunService.Complete(ctx, manager, a.ID, a.AttemptID, result); err != nil {
			t.Fatal(err)
		}
	}
	checks := approved.Checks()
	finish(first, "deploy-a", "succeeded", true, map[string]string{checks["blank"]: "passed", checks["trim"]: "passed"})
	finish(second, "deploy-b", "succeeded", true, map[string]string{checks["trim"]: "passed"})
	finish(third, "deploy-c", "failed", true, map[string]string{checks["blank"]: "failed"})
	for _, run := range []struct {
		id, deployment, outcome, blank, trim string
		report                               bool
	}{
		{first, "deploy-a", "passed", "passed", "passed", true},
		{second, "deploy-b", "unverified", "skipped", "passed", false},
		{third, "deploy-c", "assertion_failed", "failed", "skipped", true},
		{fourth, "deploy-d", "cancelled", "skipped", "skipped", false},
	} {
		var data rundomain.RetestResult
		call("GET", route+"/"+run.id, bridge, "", 200, &data)
		if data.Purpose != "deployment_retest" || data.RunID != run.id || data.Environment != "qa" ||
			data.DeploymentID != run.deployment || data.ArtifactRevision != artifact || data.VersionID != version ||
			data.Outcome != run.outcome || len(data.Checks) != 2 ||
			data.Checks[0] != (rundomain.RetestCheckResult{CheckKey: "blank", Status: run.blank}) || data.Checks[1] != (rundomain.RetestCheckResult{CheckKey: "trim", Status: run.trim}) ||
			(data.ReportURL != "") != run.report || data.FinishedAt.IsZero() {
			t.Fatalf("unexpected result: %+v", data)
		}
		if run.outcome == "cancelled" && (data.AttemptGeneration != 0 || data.AttemptID != nil || data.StartedAt != nil) {
			t.Fatalf("invented attempt for cancelled run: %+v", data)
		}
		if run.outcome != "cancelled" && (data.AttemptGeneration != 1 || data.AttemptID == nil || data.StartedAt == nil) {
			t.Fatalf("missing actual attempt: %+v", data)
		}
	}
	var inspection rundomain.InspectionPage
	call("GET", "/api/inspections/workspaces/"+workspace.ID+"/runs", bridge, "", 200, &inspection)
	if len(inspection.Items) != 0 {
		t.Fatal("retests must never enter the inspection feed")
	}
}
