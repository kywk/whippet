//go:build integration

package assembly

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/core"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func TestM10PostgresModuleHarnessBundleGate(t *testing.T) {
	p, ctx := workspaceTestDB(t)
	ctx = withActor(ctx, platformActor{user: access.PresentUser(access.DevelopmentAdmin, "Super Admin", core.SuperAdmin)})

	w, err := managedAuthorTestWorkspace(t, ctx, p, "harness")
	if err != nil {
		t.Fatal(err)
	}
	slug := "setup"
	module, err := p.TestcaseService.CreatePlatformTest(ctx, w.ID, "setup", "", "module", &slug)
	if err != nil {
		t.Fatal(err)
	}
	session, _, err := p.TestcaseService.StartEditingSession(ctx, module.ID)
	if err != nil {
		t.Fatal(err)
	}
	metadata := &testcase.Module{Slug: slug, ModuleKind: "setup", ExportName: "prepare", Harness: m10BundleSpec}
	draft, err := p.TestcaseService.SavePlatformDraft(ctx, module.ID, session.ID, session.Draft.Revision, m10BundleModule, metadata, nil)
	if err != nil {
		t.Fatal(err)
	}
	run, err := (testcaseHTTP{p.TestcaseService}).ValidateDraft(ctx, module.ID, session.ID, draft.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if err = p.Nodes.RegisterManager(ctx, "m10-bundle", 1); err != nil {
		t.Fatal(err)
	}
	a, err := claimFixtureAssignment(ctx, p, "m10-bundle", 1)
	if err != nil || a == nil || a.ID != run.ID || a.Script != metadata.Harness || len(a.Files) != 2 {
		t.Fatal("harness not dispatched", err)
	}
	if a.ModuleABI == nil || a.ModuleABI.Slug != "setup" || a.ModuleABI.ExportName != "prepare" {
		t.Fatal("module ABI missing from verified validation bundle")
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE runs SET files_snapshot='[]' WHERE id=$1`, run.ID); err == nil {
		t.Fatal("immutable files mutated")
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE runs SET bundle_hash=repeat('0',64) WHERE id=$1`, run.ID); err == nil {
		t.Fatal("immutable hash mutated")
	}
	d, err := testcase.ReadDraftState(ctx, p.DB, module.ID)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := p.RunService.ReadValidationProof(ctx, tx, d, true)
	tx.Rollback()
	if err != nil {
		t.Fatal(err)
	}
	// Only outcome/report availability is synthetic here; all snapshot comparison
	// data comes from the actual persisted validation Run. This does not publish.
	proof.Status = "succeeded"
	proof.ReportReady = true
	if err := testcase.CheckPublication(d.Revision, true, d, proof); err != nil {
		t.Fatal("matching bundle gate rejected", err)
	}
	copy := *proof.ExpectedBundle.(*rundomain.RunBundle)
	copy.Files = append([]rundomain.RunFile{}, copy.Files...)
	copy.Files[0].Content += "\n"
	proof.ExpectedBundle = &copy
	if err := testcase.CheckPublication(d.Revision, true, d, proof); !errors.Is(err, core.ErrConflict) {
		t.Fatal("bundle content mismatch passed", err)
	}
	metadataCopy := *metadata
	metadataCopy.Signature = "changed metadata"
	draft, err = p.TestcaseService.SavePlatformDraft(ctx, module.ID, session.ID, d.Revision, m10BundleModule, &metadataCopy, nil)
	if err != nil {
		t.Fatal(err)
	}
	if draft.ValidationRunID != nil {
		t.Fatal("metadata edit retained validation")
	}
	replay, err := p.AssignmentService.Assignments(ctx, "m10-bundle")
	if err != nil || len(replay) != 1 || core.JSONText(replay[0].Files) != core.JSONText(a.Files) || replay[0].ModuleABI == nil || *replay[0].ModuleABI != *a.ModuleABI {
		t.Fatal("replay reread draft", err)
	}
	if _, err = p.AuthorService.CreateSummary(ctx, module.ID, session.ID, draft.Revision, run.ID); !errors.Is(err, core.ErrConflict) {
		t.Fatal("unimplemented module summary gate opened", err)
	}
	if _, err = p.TestcaseService.Publish(ctx, module.ID, session.ID, draft.Revision, core.NewID(), true); !errors.Is(err, core.ErrConflict) {
		t.Fatal("unimplemented publication gate opened", err)
	}
}
func TestM10PostgresUseCasePinnedBundleReplay(t *testing.T) {
	p, ctx := workspaceTestDB(t)
	ctx = withActor(ctx, platformActor{user: access.PresentUser(access.DevelopmentAdmin, "Super Admin", core.SuperAdmin)})

	w, err := managedAuthorTestWorkspace(t, ctx, p, "pinned")
	if err != nil {
		t.Fatal(err)
	}
	slug := "setup"
	module, err := p.TestcaseService.CreatePlatformTest(ctx, w.ID, "setup", "", "module", &slug)
	if err != nil {
		t.Fatal(err)
	}
	meta := testcase.Module{Slug: slug, ModuleKind: "setup", ExportName: "prepare", Harness: m10BundleSpec}
	version := core.NewID()
	if _, err = p.DB.ExecContext(ctx, `INSERT INTO test_versions(description,background_summary,id,test_id,version,script,timeout_ms,workspace_settings,module,script_origin) VALUES('Fixture version','Fixture background',$1,$2,1,$3,60000,$4,$5,'manual')`, version, module.ID, m10BundleModule, workspacedomain.SettingsJSON(&w.WorkspaceSettings), core.JSONText(meta)); err != nil {
		t.Fatal(err)
	}
	usecase, err := p.TestcaseService.CreatePlatformTest(ctx, w.ID, "case", "", "usecase", nil)
	if err != nil {
		t.Fatal(err)
	}
	session, _, err := p.TestcaseService.StartEditingSession(ctx, usecase.ID)
	if err != nil {
		t.Fatal(err)
	}
	stages := []testcase.Stage{{ID: "prepare", Title: "prepare", Kind: "module", ModuleTestID: module.ID, ModuleVersionID: version, Args: map[string]testcase.StageArgument{"value": {Kind: "literal", Value: json.RawMessage(`{"z":1e2,"a":true}`)}}}}
	// Future Compose fixture: persist its generated spec/stages in a new revision;
	// the public Use Case editing/validation endpoints remain closed.
	if _, err = p.DB.ExecContext(ctx, `INSERT INTO draft_revisions(test_id,revision,script,script_hash,timeout_ms,workspace_settings,workspace_context,script_origin,stages) SELECT test_id,revision+1,$2,$3,timeout_ms,workspace_settings,workspace_context,'manual',$4 FROM draft_revisions WHERE test_id=$1 AND revision=$5`, usecase.ID, m10BundleSpec, core.ScriptHash(m10BundleSpec), testcase.StagesJSON(stages), session.Draft.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err = p.DB.ExecContext(ctx, `UPDATE drafts SET current_revision=current_revision+1 WHERE test_id=$1`, usecase.ID); err != nil {
		t.Fatal(err)
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	d, _, err := testcase.RequireEditingDraft(ctx, tx, usecase.ID, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := bundleForDraft(ctx, tx, d)
	if err != nil {
		t.Fatal(err)
	}
	run, err := p.enqueueValidationSnapshot(ctx, tx, d, bundle, validationSource{})
	if err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	latest := core.NewID()
	if _, err = p.DB.ExecContext(ctx, `INSERT INTO test_versions(description,background_summary,id,test_id,version,script,timeout_ms,workspace_settings,module,script_origin) VALUES('Fixture version','Fixture background',$1,$2,2,'new version must not replace snapshot',60000,$3,$4,'manual')`, latest, module.ID, workspacedomain.SettingsJSON(&w.WorkspaceSettings), core.JSONText(meta)); err != nil {
		t.Fatal(err)
	}
	if _, err = p.DB.ExecContext(ctx, `UPDATE tests SET published_version_id=$2 WHERE id=$1`, module.ID, latest); err != nil {
		t.Fatal(err)
	}
	if err = p.Nodes.RegisterManager(ctx, "m10-pinned", 1); err != nil {
		t.Fatal(err)
	}
	a, err := claimFixtureAssignment(ctx, p, "m10-pinned", 1)
	if err != nil || a == nil || a.ID != run.ID {
		t.Fatal("claim pinned bundle", err)
	}
	if len(a.Files) != 2 || a.Files[0].Content != m10BundleModule {
		t.Fatal("claim followed new version")
	}
	if a.ModuleABI != nil {
		t.Fatal("Use Case bundle disclosed Module ABI")
	}
	replay, err := p.AssignmentService.Assignments(ctx, "m10-pinned")
	if err != nil || len(replay) != 1 || core.JSONText(replay[0].Files) != core.JSONText(a.Files) {
		t.Fatal("replay changed files", err)
	}
	if _, err = (testcaseHTTP{p.TestcaseService}).ValidateDraft(ctx, usecase.ID, session.ID, d.Revision); !errors.Is(err, core.ErrConflict) {
		t.Fatal("Compose gate opened", err)
	}
	// A non-manual dependency taints the whole Run, even with a manual entry.
	ai := core.NewID()
	if _, err = p.DB.ExecContext(ctx, `INSERT INTO test_versions(description,background_summary,id,test_id,version,script,timeout_ms,workspace_settings,module,script_origin) VALUES('Fixture version','Fixture background',$1,$2,3,$3,60000,$4,$5,'ai')`, ai, module.ID, m10BundleModule, workspacedomain.SettingsJSON(&w.WorkspaceSettings), core.JSONText(meta)); err != nil {
		t.Fatal(err)
	}
	d.Stages[0].ModuleVersionID = ai
	tainted, err := bundleForDraft(ctx, p.DB, d)
	if err != nil || tainted.Origin() != "ai" {
		t.Fatal("dependency source lost", err)
	}
	tx, err = p.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.enqueueValidationSnapshot(ctx, tx, d, tainted, validationSource{})
	tx.Rollback()
	if !errors.Is(err, workspacedomain.ErrScopeConfirmation) {
		t.Fatal("AI dependency bypassed scope", err)
	}
}
