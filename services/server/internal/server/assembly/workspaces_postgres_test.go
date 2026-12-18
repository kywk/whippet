//go:build integration

package assembly

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/core"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func allowFixtureAuthorIntent(context.Context, string, []core.ChatMessage) error { return nil }

func TestPostgresWorkspaceSettingsSnapshots(t *testing.T) {
	t.Run("fresh_001_to_006_and_settings_transaction", func(t *testing.T) {
		p, ctx := workspaceTestDB(t)
		ctx = enableSeedAuthorGateway(t, ctx, p)

		manualSeedVersions(t, p, ctx)
		workspaces, err := p.WorkspaceService.Workspaces(ctx)
		if err != nil || len(workspaces) != 1 {
			t.Fatalf("workspaces: %+v %v", workspaces, err)
		}
		w := workspaces[0]
		// M8 replaced direct settings PATCH with confirmed proposals. Seed an
		// already-confirmed canonical configuration before snapshot testing.
		baseConfig := workspaceConfigFixture()
		baseConfig.Targets[0].TestScope = workspacedomain.TestScopeGuest
		baseConfig.Name = w.Name
		baseConfig.TimeoutMS = w.TimeoutMS
		baseConfig.DefaultTestURL = w.DefaultTestURL
		baseConfig, err = workspacedomain.NormalizeConfig(baseConfig, true)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = p.DB.ExecContext(ctx, `UPDATE workspaces SET canonical_config=$2,lifecycle='active',scope_status='confirmed' WHERE id=$1`, w.ID, core.JSONText(baseConfig)); err != nil {
			t.Fatal(err)
		}
		w, err = p.WorkspaceService.Workspace(ctx, w.ID)
		if err != nil {
			t.Fatal(err)
		}
		tests, err := p.TestcaseService.Tests(ctx, w.ID)
		if err != nil || len(tests) != 2 {
			t.Fatalf("seed tests: %+v %v", tests, err)
		}
		files, err := rundomain.NewLocalArtifacts(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		p.WithRun(files)
		started, _, err := p.TestcaseService.StartEditingSession(ctx, tests[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		draft := *started.Draft
		if err != nil || !workspacedomain.SameSettings(draft.WorkspaceSettings, &w.WorkspaceSettings) {
			t.Fatalf("initial draft: %+v %v", draft, err)
		}
		validation, err := (testcaseHTTP{p.TestcaseService}).ValidateDraft(ctx, draft.TestID, draft.EditingSessionID, draft.Revision)
		if err != nil {
			t.Fatal(err)
		}
		const manager = "m5-test-manager"
		if err := p.Nodes.RegisterManager(ctx, manager, 1); err != nil {
			t.Fatal(err)
		}
		claim := func(id string) *rundomain.Assignment {
			t.Helper()
			a, err := claimFixtureAssignment(ctx, p, manager, 1)
			if err != nil || a == nil || a.ID != id {
				t.Fatalf("claim %s: %+v %v", id, a, err)
			}
			return a
		}
		upload := func(a *rundomain.Assignment, name, body string) {
			t.Helper()
			artifact, err := files.Save(a.ID, a.AttemptID, name, strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			if err := p.RunService.SaveArtifact(ctx, artifact); err != nil {
				t.Fatal(err)
			}
		}
		finish := func(a *rundomain.Assignment, status string) {
			t.Helper()
			if err := completeFixtureAssignment(ctx, p, manager, a.ID, a.AttemptID, rundomain.Result{Status: status}); err != nil {
				t.Fatal(err)
			}
			if err := p.managerWork().ReleaseSlots(ctx, manager, nil); err != nil {
				t.Fatal(err)
			}
		}
		a := claim(validation.ID)
		upload(a, "report.html", "<!doctype html><h1>passed</h1>")
		upload(a, "results.json", `{"status":"passed"}`)
		finish(a, "succeeded")
		initialVersions, err := p.TestcaseService.Versions(ctx, draft.TestID)
		published := initialVersions[0]
		if err != nil {
			t.Fatal(err)
		}
		queued, err := p.RunService.CreateRun(ctx, draft.TestID)
		if err != nil {
			t.Fatal(err)
		}
		author, err := p.AuthorService.CreateAuthor(ctx, draft.TestID, draft.EditingSessionID, "change the draft", draft.Revision)
		if err != nil {
			t.Fatal(err)
		}
		var authorTimeoutSnapshot int
		if err := p.DB.QueryRowContext(ctx, `SELECT timeout_ms FROM runs WHERE id=$1`, author.Run.ID).Scan(&authorTimeoutSnapshot); err != nil {
			t.Fatal(err)
		}
		before, err := p.TestcaseService.Draft(ctx, draft.TestID)
		if err != nil {
			t.Fatal(err)
		}
		proposalFixture := func(source string, base int, config workspacedomain.WorkspaceConfig) string {
			t.Helper()
			config, err := workspacedomain.NormalizeConfig(config, true)
			if err != nil {
				t.Fatal(err)
			}
			conversation, err := p.WorkspaceService.WorkspaceConversation(ctx, w.ID)
			if err != nil {
				t.Fatal(err)
			}
			id := core.NewID()
			if _, err = p.DB.ExecContext(ctx, `INSERT INTO workspace_proposals(id,workspace_id,conversation_id,source_run_id,base_revision,context_revision,status,content,scope_hash,scope_confirmed)
 VALUES($1,$2,$3,$4,$5,$6,'pending',$7,$8,true)`, id, w.ID, conversation.ID, source, base, conversation.ContextRevision, core.JSONText(config), workspacedomain.ScopeHash(config)); err != nil {
				t.Fatal(err)
			}
			if _, err = p.DB.ExecContext(ctx, `UPDATE workspaces SET current_proposal_id=$2 WHERE id=$1`, w.ID, id); err != nil {
				t.Fatal(err)
			}
			return id
		}
		noOpID := proposalFixture(author.Run.ID, w.Revision, baseConfig)
		noOp, _, err := p.WorkspaceService.ActWorkspaceProposal(ctx, w.ID, noOpID, "confirm", w.Revision)
		unchanged, draftErr := p.TestcaseService.Draft(ctx, draft.TestID)
		if err != nil || draftErr != nil || noOp.Revision != w.Revision || unchanged.Revision != before.Revision ||
			unchanged.ValidationRunID == nil || *unchanged.ValidationRunID != validation.ID {
			t.Fatalf("no-op invalidated validation: %+v %+v %v %v", noOp, unchanged, err, draftErr)
		}
		newURL, timeout := "https://example.test/new", 23456
		changedConfig := baseConfig
		changedConfig.Targets = []workspacedomain.WorkspaceOrigin{{Name: " New site ", Origin: "https://example.test/", Purpose: "測試", TestScope: workspacedomain.TestScopeGuest}}
		changedConfig.DefaultTestURL, changedConfig.TimeoutMS = newURL, timeout
		changedID := proposalFixture(queued.ID, w.Revision, changedConfig)
		updated, _, err := p.WorkspaceService.ActWorkspaceProposal(ctx, w.ID, changedID, "confirm", w.Revision)
		if err != nil || updated.Revision != w.Revision+1 || updated.Sites[0].Name != "New site" {
			t.Fatalf("settings PATCH: %+v %v", updated, err)
		}
		staleID := proposalFixture(validation.ID, w.Revision, changedConfig)
		if _, _, err := p.WorkspaceService.ActWorkspaceProposal(ctx, w.ID, staleID, "confirm", w.Revision); !errors.Is(err, core.ErrConflict) {
			t.Fatalf("stale Workspace PATCH: %v", err)
		}
		reloaded, err := p.WorkspaceService.Workspace(ctx, w.ID)
		if err != nil || !workspacedomain.SameSettings(&updated.WorkspaceSettings, &reloaded.WorkspaceSettings) {
			t.Fatalf("settings persistence: %+v %v", reloaded, err)
		}
		after, err := p.TestcaseService.Draft(ctx, draft.TestID)
		if err != nil || after.Revision != before.Revision+1 || after.Script != before.Script || after.ValidationRunID != nil ||
			after.ValidationStatus != "" || after.ReportURL != "" || !workspacedomain.SameSettings(after.WorkspaceSettings, &updated.WorkspaceSettings) {
			t.Fatalf("settings did not invalidate draft atomically: %+v %v", after, err)
		}
		for _, revision := range []int{before.Revision, after.Revision} {
			if _, err := p.TestcaseService.Publish(ctx, draft.TestID, draft.EditingSessionID, revision, core.NewID(), true); !errors.Is(err, core.ErrConflict) {
				t.Fatalf("old successful validation published revision %d: %v", revision, err)
			}
		}
		versions, err := p.TestcaseService.Versions(ctx, draft.TestID)
		if err != nil || versions[0].ID != published.ID || !workspacedomain.SameSettings(versions[0].WorkspaceSettings, &w.WorkspaceSettings) {
			t.Fatalf("published snapshot changed: %+v %v", versions, err)
		}
		for _, runID := range []string{queued.ID, author.Run.ID, validation.ID} {
			run, err := p.RunService.Run(ctx, runID)
			if err != nil || !workspacedomain.SameSettings(run.WorkspaceSettings, &w.WorkspaceSettings) {
				t.Fatalf("existing run snapshot changed: %+v %v", run, err)
			}
		}
		// A new formal run still uses the old published settings, not Workspace.
		formal, err := p.RunService.CreateRun(ctx, draft.TestID)
		if err != nil || !workspacedomain.SameSettings(formal.WorkspaceSettings, &w.WorkspaceSettings) {
			t.Fatalf("formal run read live Workspace: %+v %v", formal, err)
		}
		// The managed claim prefers author Runs; hold this one back until its turn.
		setAuthorRoute := func(kind string) {
			t.Helper()
			if _, err := p.DB.ExecContext(ctx, `UPDATE agent_dispatches SET source_kind=$2 WHERE run_id=$1`, author.Run.ID, kind); err != nil {
				t.Fatal(err)
			}
		}
		setAuthorRoute("external")
		a = claim(queued.ID)
		if a.TimeoutMS != w.TimeoutMS || !workspacedomain.SameSettings(a.WorkspaceSettings, &w.WorkspaceSettings) {
			t.Fatalf("claim changed queued snapshot: %+v", a)
		}
		finish(a, "cancelled")
		finish(claim(formal.ID), "cancelled")
		setAuthorRoute("direct")
		a = claim(author.Run.ID)
		if a.TimeoutMS != authorTimeoutSnapshot || !workspacedomain.SameSettings(a.WorkspaceSettings, &w.WorkspaceSettings) || a.Author.BaseRevision != before.Revision {
			t.Fatalf("author input snapshot changed: %+v", a)
		}
		upload(a, "author.json", `{"message":"candidate","script":"changed candidate","requestValidation":true}`)
		finish(a, "succeeded")
		if err := completeFixtureAssignment(ctx, p, manager, a.ID, a.AttemptID, rundomain.Result{Status: "succeeded"}); err != nil {
			t.Fatalf("duplicate author result: %v", err)
		}
		conflicted, err := p.TestcaseService.Draft(ctx, draft.TestID)
		conversation, convoErr := p.AuthorService.Conversation(ctx, draft.TestID, draft.EditingSessionID)
		if err != nil || convoErr != nil || conflicted.Revision != after.Revision || conflicted.Script != after.Script || conflicted.ValidationRunID != nil || len(conversation.Messages) != 2 {
			t.Fatalf("old author applied/queued validation: %+v %+v %v %v", conflicted, conversation, err, convoErr)
		}
		message := conversation.Messages[1]
		if message.ProposedScript == nil || *message.ProposedScript != "changed candidate" || message.AppliedRevision != nil || message.ValidationRunID != nil {
			t.Fatalf("conflicted author proposal lost: %+v", message)
		}
		second, _, err := p.TestcaseService.StartEditingSession(ctx, tests[1].ID)
		if err != nil {
			t.Fatal(err)
		}
		newDraft := *second.Draft
		if err != nil || !workspacedomain.SameSettings(newDraft.WorkspaceSettings, &updated.WorkspaceSettings) || !strings.Contains(newDraft.Script, "test(") {
			t.Fatalf("new draft did not adopt current settings and published script: %+v %v", newDraft, err)
		}
		newValidation, err := (testcaseHTTP{p.TestcaseService}).ValidateDraft(ctx, draft.TestID, draft.EditingSessionID, after.Revision)
		if err != nil || !workspacedomain.SameSettings(newValidation.WorkspaceSettings, &updated.WorkspaceSettings) {
			t.Fatalf("new validation snapshot: %+v %v", newValidation, err)
		}
		var validationCount int
		if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM runs WHERE test_id=$1 AND kind='validation'`, draft.TestID).Scan(&validationCount); err != nil || validationCount != 2 {
			t.Fatalf("author queued an unexpected validation: count=%d err=%v", validationCount, err)
		}
	})

}
