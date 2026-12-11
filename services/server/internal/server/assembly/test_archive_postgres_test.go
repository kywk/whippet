//go:build integration

package assembly

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	plandomain "github.com/whippet/whippet/services/server/internal/plan"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func TestPostgresArchiveKeepsPublishedHistory(t *testing.T) {
	p, ctx := workspaceTestDB(t)

	manualSeedVersions(t, p, ctx)
	const workspace = "00000000-0000-4000-8000-000000000001"
	const id = "10000000-0000-4000-8000-000000000001"
	session, _, err := p.TestcaseService.StartEditingSession(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if err = p.TestcaseService.ArchiveTest(ctx, id); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("archived a test with an open draft: %v", err)
	}
	if _, err = p.TestcaseService.DiscardEditingSession(ctx, id, session.ID, session.Draft.Revision); err != nil {
		t.Fatal(err)
	}
	run, err := p.RunService.CreateRun(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = p.TestcaseService.ArchiveTest(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	item, err := p.TestcaseService.Test(ctx, id)
	if err != nil || !item.Archived || item.Deleted || item.PublishedVersionID == nil {
		t.Fatalf("archived detail: %+v, %v", item, err)
	}
	items, err := p.TestcaseService.Tests(ctx, workspace)
	if err != nil || slices.ContainsFunc(items, func(item testcase.Test) bool { return item.ID == id }) {
		t.Fatalf("archived test remained in active list: %+v, %v", items, err)
	}
	archived, err := p.TestcaseService.ArchivedTests(ctx, workspace)
	if err != nil || len(archived) != 1 || archived[0].ID != id {
		t.Fatalf("archive list: %+v, %v", archived, err)
	}
	if _, err = p.RunService.CreateRun(ctx, id); !errors.Is(err, testcase.ErrTestArchived) {
		t.Fatalf("archived test accepted a new Run: %v", err)
	}
	if _, _, err = p.TestcaseService.StartEditingSession(ctx, id); !errors.Is(err, testcase.ErrTestArchived) {
		t.Fatalf("archived test accepted a new editing session: %v", err)
	}
	versions, err := p.TestcaseService.Versions(ctx, id)
	if err != nil || len(versions) != 2 || versions[0].ID != *item.PublishedVersionID {
		t.Fatalf("published versions missing: %+v, %v", versions, err)
	}
	runs, err := p.RunService.Runs(ctx, id)
	if err != nil || len(runs) != 1 || runs[0].ID != run.ID || runs[0].Status != "queued" {
		t.Fatalf("the existing Run changed: %+v, %v", runs, err)
	}
}

func TestPostgresArchivedModuleStillRunsInPinnedUseCase(t *testing.T) {
	p, ctx := workspaceTestDB(t)

	w, err := p.WorkspaceService.Workspace(ctx, "00000000-0000-4000-8000-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	slug := "archive-fixture"
	module, err := p.TestcaseService.CreatePlatformTest(ctx, w.ID, "Archive fixture module", "", "module", &slug)
	if err != nil {
		t.Fatal(err)
	}
	usecase, err := p.TestcaseService.CreatePlatformTest(ctx, w.ID, "Pinned Use Case", "", "usecase", nil)
	if err != nil {
		t.Fatal(err)
	}
	metadata := testcase.Module{Slug: slug, ModuleKind: "setup", ExportName: "prepare", Harness: m10BundleSpec}
	moduleVersion := insertArchiveFixtureVersion(t, ctx, p, w, module.ID, m10BundleModule, &metadata, nil)
	stages := []testcase.Stage{{
		ID: "prepare", Title: "Prepare", Kind: "module", ModuleTestID: module.ID, ModuleVersionID: moduleVersion,
	}}
	insertArchiveFixtureVersion(t, ctx, p, w, usecase.ID, m10BundleSpec, nil, stages)
	if catalog, err := p.TestcaseService.Catalog(ctx, w.ID); err != nil || len(catalog) != 1 || catalog[0].TestID != module.ID {
		t.Fatalf("published Module missing from Catalog: %+v, %v", catalog, err)
	}
	if err = p.TestcaseService.ArchiveTest(ctx, module.ID); err != nil {
		t.Fatal(err)
	}
	if catalog, err := p.TestcaseService.Catalog(ctx, w.ID); err != nil || len(catalog) != 0 {
		t.Fatalf("archived Module still in Catalog: %+v, %v", catalog, err)
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	// The same search is used by the MCP and internal adapter tools.
	found, err := author.SearchToolCatalog(ctx, tx, w.ID, []byte(`{"query":"Archive fixture","limit":20}`))
	if err != nil || len(found.(map[string]any)["items"].([]map[string]any)) != 0 {
		t.Fatalf("archived Module still found by authoring tools: %+v, %v", found, err)
	}
	stagesInput := []plandomain.PlanStageInput{{
		ID: "prepare", Title: "Prepare", Action: "modify", ModuleVersionID: moduleVersion, Args: map[string]testcase.StageArgument{},
	}}
	if _, err = p.PlanService.PrepareStages(ctx, tx, w.ID, stagesInput); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("Plan accepted modifying an archived Module: %v", err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	run, err := p.RunService.CreateRun(ctx, usecase.ID)
	if err != nil {
		t.Fatalf("published Use Case lost its pinned Module: %v", err)
	}
	if err = p.TestcaseService.ArchiveTest(ctx, usecase.ID); err != nil {
		t.Fatal(err)
	}
	if err = p.Nodes.RegisterManager(ctx, "archive-verify", 1); err != nil {
		t.Fatal(err)
	}
	assignment, err := claimFixtureAssignment(ctx, p, "archive-verify", 1)
	if err != nil || assignment == nil || assignment.ID != run.ID ||
		!slices.ContainsFunc(assignment.Files, func(file rundomain.RunFile) bool { return file.Path == "lib/"+slug+".ts" }) {
		t.Fatalf("queued Use Case lost its archived dependency: %+v, %v", assignment, err)
	}
}

func TestPostgresArchivedReuseDoesNotBlockStageRetry(t *testing.T) {
	p, ctx, plan, request := retryFixture(t, false)
	pinned := plan.Stages[0]
	if err := p.TestcaseService.ArchiveTest(ctx, pinned.ModuleTestID); err != nil {
		t.Fatal(err)
	}
	next, err := p.PlanService.RetryPlanStage(ctx, plan.ID, "repair", request)
	if err != nil || next.Stages[1].AuthorRunID == nil || next.Stages[0].ModuleVersionID != pinned.ModuleVersionID {
		t.Fatalf("Stage retry lost its archived Module reference: %+v, %v", next, err)
	}
}

func insertArchiveFixtureVersion(t *testing.T, ctx context.Context, p *services, w workspacedomain.Workspace, test, script string, module *testcase.Module, stages []testcase.Stage) string {
	t.Helper()
	session, _, err := p.TestcaseService.StartEditingSession(ctx, test)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	bundle, err := bundleForDraft(ctx, tx, testcase.DraftState{Draft: testcase.Draft{
		TestID: test, Script: script, Module: module, Stages: stages, ScriptOrigin: "manual", EditingSessionID: session.ID,
	}})
	if err != nil {
		t.Fatal(err)
	}
	hash, err := bundle.Hash()
	if err != nil {
		t.Fatal(err)
	}
	version := core.NewID()
	if _, err = tx.ExecContext(ctx, `INSERT INTO test_versions(description,background_summary,id,test_id,version,script,script_hash,timeout_ms,
 workspace_settings,script_origin,module,stages,editing_session_id,source_revision,bundle_hash)
 VALUES('Fixture version','Fixture background',$1,$2,1,$3,$4,$5,$6,'manual',$7,$8,$9,$10,$11)`,
		version, test, script, core.ScriptHash(script), w.TimeoutMS, workspacedomain.SettingsJSON(&w.WorkspaceSettings), core.JSONText(module), testcase.StagesJSON(stages), session.ID, session.Draft.Revision, hash); err != nil {
		t.Fatal(err)
	}
	for _, stage := range stages {
		if _, err = tx.ExecContext(ctx, `INSERT INTO version_dependencies(version_id,module_version_id) VALUES($1,$2)`, version, stage.ModuleVersionID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE tests SET published_version_id=$1 WHERE id=$2`, version, test); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.ExecContext(ctx, `UPDATE editing_sessions SET status='published',published_version_id=$1,closed_at=now() WHERE id=$2`, version, session.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM drafts WHERE test_id=$1`, test); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return version
}
