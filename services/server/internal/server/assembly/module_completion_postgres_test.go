//go:build integration

package assembly

import (
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/core"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func TestM10PostgresModuleAuthorReclaimValidation(t *testing.T) {
	for _, tool := range []string{"update_module_candidate", "commit_module_candidate"} {
		t.Run(tool, func(t *testing.T) { testModuleAuthorReclaimValidation(t, tool, false) })
	}
	t.Run("manual_validation_before_automatic", func(t *testing.T) {
		testModuleAuthorReclaimValidation(t, "commit_module_candidate", true)
	})
}
func testModuleAuthorReclaimValidation(t *testing.T, candidateTool string, manualFirst bool) {
	p, ctx := workspaceTestDB(t)
	ctx = withActor(ctx, platformActor{user: access.PresentUser(access.DevelopmentAdmin, "Super Admin", core.SuperAdmin)})

	w, e := managedAuthorTestWorkspace(t, ctx, p, "module author")
	if e != nil {
		t.Fatal(e)
	}
	config := workspacedomain.WorkspaceConfig{Name: "module", Purpose: "synthetic", BackgroundSummary: "synthetic", TimeoutMS: 60000, Targets: []workspacedomain.WorkspaceOrigin{{Name: "target", Origin: "https://example.test", Purpose: "test"}}}
	if _, e = p.DB.ExecContext(ctx, `UPDATE workspaces SET lifecycle='active',canonical_config=$2,authorization_revision=1 WHERE id=$1`, w.ID, core.JSONText(config)); e != nil {
		t.Fatal(e)
	}
	slug := "setup"
	item, e := p.TestcaseService.CreatePlatformTest(ctx, w.ID, "module", "", "module", &slug)
	if e != nil {
		t.Fatal(e)
	}
	session, _, e := p.TestcaseService.StartEditingSession(ctx, item.ID)
	if e != nil {
		t.Fatal(e)
	}
	input, _ := m10PlatformInput(t, "module-authoring")
	input.Platform.Module = &testcase.Module{Slug: slug, ModuleKind: "setup", ExportName: "prepare"}
	input.AllowedTools = []string{candidateTool, "request_module_validation"}
	tx, e := p.DB.BeginTx(ctx, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer tx.Rollback()
	d, s, e := testcase.RequireEditingDraft(ctx, tx, item.ID, session.ID)
	if e != nil {
		t.Fatal(e)
	}
	input.EditingSessionID = s.ID
	input.ConversationID = s.ConversationID
	input.BaseRevision = d.Revision
	input.ContextRevision = s.ContextRevision
	run, e := p.AuthorService.EnqueueAuthorSnapshot(ctx, tx, d, input)
	if e != nil {
		t.Fatal(e)
	}
	if e = tx.Commit(); e != nil {
		t.Fatal(e)
	}
	if e = p.Nodes.RegisterManager(ctx, "m10-module", 1); e != nil {
		t.Fatal(e)
	}
	a, e := claimFixtureAssignment(ctx, p, "m10-module", 1)
	if e != nil || a == nil || a.ID != run.ID {
		t.Fatal("claim", e)
	}
	files, e := rundomain.NewLocalArtifacts(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	p.WithRun(files)
	metadata := *input.Platform.Module
	metadata.Harness = m10BundleSpec
	body := core.JSONText(map[string]any{"message": "self-tested module", "script": m10BundleModule, "module": metadata, "requestValidation": true})
	artifact, e := files.Save(a.ID, a.AttemptID, "author.json", strings.NewReader(body))
	if e != nil {
		t.Fatal(e)
	}
	if e = p.RunService.SaveArtifact(ctx, artifact); e != nil {
		t.Fatal(e)
	}
	if e = p.RunService.Complete(ctx, "m10-module", a.ID, a.AttemptID, rundomain.Result{Status: "succeeded"}); e != nil {
		t.Fatal(e)
	}
	var count int
	countValidation := func() int {
		t.Helper()
		if e = p.DB.QueryRowContext(ctx, `SELECT count(*) FROM runs WHERE test_id=$1 AND kind='validation'`, item.ID).Scan(&count); e != nil {
			t.Fatal(e)
		}
		return count
	}
	if countValidation() != 0 {
		t.Fatal("validation before reclaim")
	}
	if e = p.managerWork().ReleaseSlots(ctx, "m10-module", []core.ActiveAttempt{{RunID: a.ID, AttemptID: a.AttemptID}}); e != nil {
		t.Fatal(e)
	}
	if countValidation() != 0 {
		t.Fatal("active worker released")
	}
	dispatch, e := readFixtureDispatch(ctx, p.DB, a.ID, false)
	if e != nil {
		t.Fatal(e)
	}
	if e = p.finishGatewayDispatch(ctx, dispatch, "succeeded"); e != nil {
		t.Fatal(e)
	}
	if manualFirst {
		existing, e := (testcaseHTTP{p.TestcaseService}).ValidateDraft(ctx, item.ID, session.ID, d.Revision+1)
		if e != nil || existing.ID == "" {
			t.Fatal("existing validation", e)
		}
	}
	if e = p.PlanService.ProgressWork(ctx, []string{a.ID}, nil); e != nil {
		t.Fatal(e)
	}
	if count := countValidation(); count != 1 {
		t.Fatalf("reclaimed module has %d validation Runs, want one", count)
	}
	if e = p.managerWork().ReleaseSlots(ctx, "m10-module", nil); e != nil || countValidation() != 1 {
		t.Fatal("duplicate validation", e)
	}
	validation, e := claimFixtureAssignment(ctx, p, "m10-module", 1)
	if e != nil || validation == nil || len(validation.Files) != 2 || validation.Script != m10BundleSpec {
		t.Fatal("module bundle not dispatched", e)
	}
}
