//go:build integration

package assembly

import (
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

func TestM10PostgresStandaloneModuleSummary(t *testing.T) {
	for _, mode := range []string{"publish", "metadata_stale", "harness_stale", "body_stale", "metadata_during"} {
		t.Run(mode, func(t *testing.T) { runM10ModuleSummary(t, mode, nil) })
	}
}
func runM10ModuleSummary(t *testing.T, mode string, bridge func(*testing.T, *services, *rundomain.Assignment, *rundomain.LocalArtifacts)) {
	p, ctx := workspaceTestDB(t)
	ctx = withActor(ctx, platformActor{user: access.PresentUser(access.DevelopmentAdmin, "Super Admin", core.SuperAdmin)})

	w, err := managedAuthorTestWorkspace(t, ctx, p, "standalone module")
	if err != nil {
		t.Fatal(err)
	}
	slug := "standalone"
	item, err := p.TestcaseService.CreatePlatformTest(ctx, w.ID, "Module", "", "module", &slug)
	if err != nil {
		t.Fatal(err)
	}
	session, _, err := p.TestcaseService.StartEditingSession(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	metadata := &testcase.Module{Slug: slug, ModuleKind: "step", ExportName: "prepare", Harness: "import {test,expect} from '@playwright/test'; import {prepare} from '@lib/standalone'; test('module',async()=>{expect(await prepare({})).toEqual({name:'alpha'});});"}
	body := "export async function prepare(_args:any){return {name:'alpha'};}"
	draft, err := p.TestcaseService.SavePlatformDraft(ctx, item.ID, session.ID, session.Draft.Revision, body, metadata, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.AuthorService.CreateSummary(ctx, item.ID, session.ID, draft.Revision, core.NewID()); err == nil {
		t.Fatal("unvalidated module summarized")
	}
	validation, err := (testcaseHTTP{p.TestcaseService}).ValidateDraft(ctx, item.ID, session.ID, draft.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if err = p.Nodes.RegisterManager(ctx, "m10-module-summary", 1); err != nil {
		t.Fatal(err)
	}
	a, err := claimFixtureAssignment(ctx, p, "m10-module-summary", 1)
	if err != nil || a == nil {
		t.Fatal(err)
	}
	files, err := rundomain.NewLocalArtifacts(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p.WithRun(files)
	for name, data := range map[string]string{"report.html": "<html>synthetic Module verification</html>", "results.json": `{"stats":{"expected":1,"unexpected":0,"flaky":0,"skipped":0,"duration":1},"errors":[]}`} {
		artifact, e := files.Save(a.ID, a.AttemptID, name, strings.NewReader(data))
		if e != nil {
			t.Fatal(e)
		}
		if e = p.RunService.SaveArtifact(ctx, artifact); e != nil {
			t.Fatal(e)
		}
	}
	if err = p.RunService.Complete(ctx, "m10-module-summary", a.ID, a.AttemptID, rundomain.Result{Status: "succeeded"}); err != nil {
		t.Fatal(err)
	}
	if _, err = p.AuthorService.CreateSummary(ctx, item.ID, session.ID, draft.Revision, validation.ID); err == nil {
		t.Fatal("validation not reclaimed")
	}
	if err = p.managerWork().ReleaseSlots(ctx, "m10-module-summary", nil); err != nil {
		t.Fatal(err)
	}
	summary, err := p.AuthorService.CreateSummary(ctx, item.ID, session.ID, draft.Revision, validation.ID)
	if err != nil {
		t.Fatal(err)
	}
	again, err := p.AuthorService.CreateSummary(ctx, item.ID, session.ID, draft.Revision, validation.ID)
	if err != nil || again.ID != summary.ID {
		t.Fatal("summary duplicate", err)
	}
	a, err = claimFixtureAssignment(ctx, p, "m10-module-summary", 1)
	if err != nil || a == nil {
		t.Fatal(err)
	}
	if a.Author.ModuleSummary == nil || a.Author.Batch != nil || a.Author.Platform != nil || a.Author.ValidationEvidence.ScriptHash != core.ScriptHash(metadata.Harness) || a.Author.ModuleSummary.BodyHash != core.ScriptHash(body) {
		t.Fatal("Module summary binding wrong")
	}
	if bridge != nil {
		bridge(t, p, a, files)
	} else {
		artifact, e := files.Save(a.ID, a.AttemptID, "author.json", strings.NewReader(core.JSONText(author.SummaryOutput{Message: "Module verified", Description: "Module purpose", BackgroundSummary: "Harness verified; synthetic state test"})))
		if e != nil {
			t.Fatal(e)
		}
		if e = p.RunService.SaveArtifact(ctx, artifact); e != nil {
			t.Fatal(e)
		}
	}
	if mode == "metadata_during" {
		changed := *metadata
		changed.Signature = "changed during summary"
		if _, err = p.TestcaseService.SavePlatformDraft(ctx, item.ID, session.ID, draft.Revision, body, &changed, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err = p.RunService.Complete(ctx, "m10-module-summary", a.ID, a.AttemptID, rundomain.Result{Status: "succeeded"}); err != nil {
		t.Fatal(err)
	}
	if _, e := p.TestcaseService.Publish(ctx, item.ID, session.ID, draft.Revision, summary.ID, true); e == nil {
		t.Fatal("unsettled summary published")
	}
	if err = p.managerWork().ReleaseSlots(ctx, "m10-module-summary", nil); err != nil {
		t.Fatal(err)
	}
	completed, err := p.RunService.Run(ctx, a.ID)
	if mode == "metadata_during" {
		if err != nil || completed.Status != "failed" {
			t.Fatal("stale summary completion accepted", err)
		}
		return
	}
	if err != nil || completed.Status != "succeeded" {
		t.Fatal("summary completion", err)
	}
	if mode != "publish" {
		copy := *metadata
		script := body
		switch mode {
		case "metadata_stale":
			copy.Signature = "changed signature"
		case "harness_stale":
			copy.Harness += "\n// changed harness"
		case "body_stale":
			script += "\n// changed body"
		}
		changed, err := p.TestcaseService.SavePlatformDraft(ctx, item.ID, session.ID, draft.Revision, script, &copy, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = p.TestcaseService.Publish(ctx, item.ID, session.ID, changed.Revision, summary.ID, true); err == nil {
			t.Fatal("stale Module summary published")
		}
		if entries, err := p.TestcaseService.Catalog(ctx, w.ID); err != nil || len(entries) != 0 {
			t.Fatal("failed publication leaked Catalog", err)
		}
		return
	}
	published, err := p.TestcaseService.Publish(ctx, item.ID, session.ID, draft.Revision, summary.ID, true)
	if err != nil || published.Module == nil || published.Module.Harness != metadata.Harness || published.Script != body {
		t.Fatal("Module publication", err)
	}
	retry, err := p.TestcaseService.Publish(ctx, item.ID, session.ID, draft.Revision, summary.ID, true)
	if err != nil || retry.ID != published.ID {
		t.Fatal("publish not idempotent", err)
	}
	if entries, err := p.TestcaseService.Catalog(ctx, w.ID); err != nil || len(entries) != 1 || entries[0].VersionID != published.ID {
		t.Fatal("published Module not visible", err)
	}
	if _, err = p.DB.ExecContext(ctx, `UPDATE test_versions SET module='{}' WHERE id=$1`, published.ID); err == nil {
		t.Fatal("version metadata mutable")
	}
	next, _, err := p.TestcaseService.StartEditingSession(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	changed := *metadata
	changed.Harness += "\n// next draft"
	if _, err = p.TestcaseService.SavePlatformDraft(ctx, item.ID, next.ID, next.Draft.Revision, body+"\n", &changed, nil); err != nil {
		t.Fatal(err)
	}
	versions, err := p.TestcaseService.Versions(ctx, item.ID)
	if err != nil || len(versions) != 1 || versions[0].Script != body || versions[0].Module.Harness != metadata.Harness {
		t.Fatal("published version followed draft", err)
	}
	if _, err = p.RunService.CreateRun(ctx, item.ID); err != nil {
		t.Fatal("published Module bundle unavailable", err)
	}
}
