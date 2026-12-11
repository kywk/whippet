//go:build integration

package assembly

import (
	"bytes"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/access"
	authordomain "github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func TestWorkspaceAuthorPublicationAndCredentialLifecycle(t *testing.T) {
	p, ctx := workspaceTestDB(t)
	ctx = withActor(ctx, platformActor{user: access.PresentUser(access.DevelopmentAdmin, "Super Admin", core.SuperAdmin)})
	ctx = enableSeedAuthorGateway(t, ctx, p)

	files, err := rundomain.NewLocalArtifacts(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p.WithRun(files)
	vault, err := workspacedomain.NewSecretVault(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{37}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	p.WithWorkspace(workspacedomain.Config{Secrets: vault, CredentialTLS: true})
	const manager = "m8b-isolated-manager"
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
		f, err := files.Save(a.ID, a.AttemptID, name, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if err = p.RunService.SaveArtifact(ctx, f); err != nil {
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
	completeAuthor := func(a *rundomain.Assignment, body string) {
		t.Helper()
		upload(a, "author.json", body)
		finish(a, "succeeded")
		if err := completeFixtureAssignment(ctx, p, manager, a.ID, a.AttemptID, rundomain.Result{Status: "succeeded"}); err != nil {
			t.Fatal("result replay", err)
		}
	}
	reports := func(a *rundomain.Assignment) {
		t.Helper()
		upload(a, "report.html", "<!doctype html><h1>real fixture report</h1>")
		upload(a, "results.json", `{"stats":{"expected":1,"unexpected":0,"flaky":0,"skipped":0,"duration":1},"errors":[]}`)
	}
	workspace, err := managedAuthorTestWorkspace(t, ctx, p, "來源與角色測試")
	if err != nil {
		t.Fatal(err)
	}
	other, err := managedAuthorTestWorkspace(t, ctx, p, "其他工作區")
	if err != nil {
		t.Fatal(err)
	}
	if !workspace.Capabilities.ManualExecution.Available || workspace.Capabilities.AIExecution.Available {
		t.Fatal("unconfirmed Workspace locked manual runner")
	}
	test, err := p.TestcaseService.CreateTest(ctx, workspace.ID, "manual", "")
	if err != nil {
		t.Fatal(err)
	}
	session, _, err := p.TestcaseService.StartEditingSession(ctx, test.ID)
	if err != nil {
		t.Fatal(err)
	}
	d := *session.Draft
	if d.ScriptOrigin != "ai" {
		t.Fatal("empty draft fabricated manual origin")
	}
	const script = `import {test,expect} from '@playwright/test'; test('manual',async({page})=>{for(const word of ['ok']){await page.setContent('<h1>'+word+'</h1>');await expect(page.getByRole('heading')).toHaveText(word);}});`
	d, err = p.TestcaseService.SaveDraft(ctx, test.ID, session.ID, d.Revision, script)
	if err != nil || d.ScriptOrigin != "manual" {
		t.Fatal("manual origin", err)
	}
	unchanged, err := p.TestcaseService.SaveDraft(ctx, test.ID, session.ID, d.Revision, script)
	if err != nil || unchanged.Revision != d.Revision || unchanged.ScriptOrigin != "manual" {
		t.Fatal("no-op changed source")
	}
	validation, err := (testcaseHTTP{p.TestcaseService}).ValidateDraft(ctx, test.ID, session.ID, d.Revision)
	if err != nil || validation.ScriptOrigin != "manual" {
		t.Fatal("manual validation needs targets", err)
	}
	a := claim(validation.ID)
	reports(a)
	finish(a, "succeeded")
	summary, err := p.AuthorService.CreateSummary(ctx, test.ID, session.ID, d.Revision, validation.ID)
	if err != nil {
		t.Fatal("summary", err)
	}
	a = claim(summary.ID)
	if a.ScriptOrigin != "manual" || authordomain.HasBrowserTools(a.Author) {
		t.Fatal("summary source/browser")
	}
	completeAuthor(a, `{"message":"摘要","description":"已驗證人工腳本","backgroundSummary":"完整Playwright fixture"}`)
	if _, err := p.TestcaseService.Publish(ctx, test.ID, session.ID, d.Revision+1, summary.ID, true); !errors.Is(err, core.ErrConflict) {
		t.Fatal("old revision published", err)
	}
	version, err := p.TestcaseService.Publish(ctx, test.ID, session.ID, d.Revision, summary.ID, true)
	if err != nil || version.ScriptOrigin != "manual" {
		t.Fatal("manual publish", err)
	}
	same, err := p.TestcaseService.Publish(ctx, test.ID, session.ID, d.Revision, summary.ID, true)
	if err != nil || same.ID != version.ID {
		t.Fatal("publish replay")
	}
	formal, err := p.RunService.CreateRun(ctx, test.ID)
	if err != nil || formal.ScriptOrigin != "manual" {
		t.Fatal("manual formal run", err)
	}
	a = claim(formal.ID)
	finish(a, "cancelled")
	resumed, _, err := p.TestcaseService.StartEditingSession(ctx, test.ID)
	if err != nil || resumed.Draft.ScriptOrigin != "manual" {
		t.Fatal("version source not inherited", err)
	}
	author, err := p.AuthorService.CreateAuthor(ctx, test.ID, resumed.ID, "修改人工腳本並驗證", resumed.Draft.Revision)
	if err != nil {
		t.Fatal(err)
	}
	a = claim(author.Run.ID)
	if authordomain.HasBrowserTools(a.Author) {
		t.Fatal("manual input granted AI browser without scope")
	}
	hasValidation := false
	for _, tool := range a.Author.AllowedTools {
		hasValidation = hasValidation || tool == "request_validation"
	}
	if !hasValidation {
		t.Fatal("unchanged manual validation capability missing")
	}
	completeAuthor(a, core.JSONText(map[string]any{"message": "候選", "script": script + "\n// AI edit", "requestValidation": true}))
	edited, err := p.TestcaseService.Draft(ctx, test.ID)
	if err != nil || edited.ScriptOrigin != "ai" || edited.ValidationRunID != nil {
		t.Fatal("AI edit inherited manual validation exemption", err)
	}
	var validationCount int
	if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM runs WHERE test_id=$1 AND kind='validation'`, test.ID).Scan(&validationCount); err != nil || validationCount != 1 {
		t.Fatal("AI queued unauthorized validation")
	}
	edited, err = p.TestcaseService.SaveDraft(ctx, test.ID, resumed.ID, edited.Revision, edited.Script)
	if err != nil || edited.ScriptOrigin != "ai" {
		t.Fatal("manual no-op washed AI source")
	}
	edited, err = p.TestcaseService.SaveDraft(ctx, test.ID, resumed.ID, edited.Revision, edited.Script+"\n// actual manual edit")
	if err != nil || edited.ScriptOrigin != "manual" {
		t.Fatal("real manual edit not recognized")
	}

	interview := func(id string, config workspacedomain.WorkspaceConfig) workspacedomain.WorkspaceProposal {
		t.Helper()
		w, err := p.WorkspaceService.Workspace(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		c, err := p.WorkspaceService.WorkspaceConversation(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		s, err := p.AuthorService.CreateWorkspaceAuthor(ctx, id, "建立設定", w.Revision, c.ContextRevision)
		if err != nil {
			t.Fatal(err)
		}
		a := claim(s.Run.ID)
		completeAuthor(a, core.JSONText(workspaceAuthorOutput{Message: "候選設定", Proposal: &config}))
		w, err = p.WorkspaceService.Workspace(ctx, id)
		if err != nil || w.CurrentProposal == nil {
			t.Fatal("interview proposal", err)
		}
		return *w.CurrentProposal
	}
	config := workspaceConfigFixture()
	config.Targets[0].TestScope = workspacedomain.TestScopeGuest
	proposal := seedAssignedProposalRole(t, p, ctx, interview(workspace.ID, config), config.LoginRoles[0])
	role := *proposal.Content.LoginRoles[0].RoleID
	ref, err := p.WorkspaceService.SaveWorkspaceCredentials(ctx, workspace.ID, role, 0, workspacedomain.CredentialValues{Username: "synthetic-user", Password: "synthetic-password"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.WorkspaceService.ActWorkspaceProposal(ctx, workspace.ID, proposal.ID, "confirm-scope", 1); err != nil {
		t.Fatal(err)
	}
	c, err := p.WorkspaceService.WorkspaceConversation(ctx, workspace.ID)
	if err != nil {
		t.Fatal(err)
	}
	exploring, err := p.AuthorService.CreateWorkspaceAuthor(ctx, workspace.ID, "探索已確認登入頁", 1, c.ContextRevision)
	if err != nil {
		t.Fatal(err)
	}
	a = claim(exploring.Run.ID)
	if !authordomain.HasBrowserTools(a.Author) || a.WorkspaceContext.Config == nil || a.ScopeProposalID == nil || *a.ScopeProposalID != proposal.ID {
		t.Fatal("confirmed candidate not fixed into author snapshot")
	}
	live, err := p.RunService.LiveTarget(ctx, a.ID)
	if err != nil || live.WorkspaceID != workspace.ID || live.TestID != "" {
		t.Fatal("workspace author browser not live", err)
	}
	request := workspacedomain.CredentialRequest{RoleID: role, SecretRef: *ref.SecretRef, SecretVersion: *ref.SecretVersion}
	value, err := p.WorkspaceService.ResolveWorkspaceCredentials(ctx, manager, a.ID, a.AttemptID, request)
	if err != nil || value.WorkspaceID != workspace.ID || value.RunID != a.ID || value.AttemptID != a.AttemptID || value.LoginOrigin != "https://login.example.test" || value.Password != "synthetic-password" {
		t.Fatal("bound credential resolution", err)
	}
	if _, err := p.WorkspaceService.ResolveWorkspaceCredentials(ctx, "wrong-manager", a.ID, a.AttemptID, request); !errors.Is(err, workspacedomain.ErrCredentialUnavailable) {
		t.Fatal("wrong manager resolved")
	}
	if _, err := p.WorkspaceService.ResolveWorkspaceCredentials(ctx, manager, a.ID, core.NewID(), request); !errors.Is(err, workspacedomain.ErrCredentialUnavailable) {
		t.Fatal("old attempt resolved")
	}
	foreign := request
	foreign.RoleID = core.NewID()
	if _, err := p.WorkspaceService.ResolveWorkspaceCredentials(ctx, manager, a.ID, a.AttemptID, foreign); !errors.Is(err, core.ErrNotFound) {
		t.Fatal("unallowed role resolved")
	}
	if _, err := p.WorkspaceService.SaveWorkspaceCredentials(ctx, other.ID, role, 1, workspacedomain.CredentialValues{Username: "synthetic", Password: "synthetic"}); !errors.Is(err, core.ErrNotFound) {
		t.Fatal("role crossed workspace")
	}
	if _, err := p.WorkspaceService.ResolveWorkspaceCredentials(ctx, manager, a.ID, a.AttemptID, request); err != nil {
		t.Fatal("same active attempt revalidation", err)
	}
	var resolvedCount int
	if err := p.DB.QueryRowContext(ctx, `SELECT cardinality(resolved_role_ids) FROM runs WHERE id=$1`, a.ID).Scan(&resolvedCount); err != nil || resolvedCount != 1 {
		t.Fatal("resolved-role replay duplicated tracking")
	}
	if _, err := p.WorkspaceService.RevokeWorkspaceCredentials(ctx, workspace.ID, role, 1); err != nil {
		t.Fatal(err)
	}
	cancelled, err := p.RunService.Run(ctx, a.ID)
	if err != nil || cancelled.Status != "cancelling" {
		t.Fatal("role revocation did not cancel active consumer")
	}
	if _, err := p.WorkspaceService.ResolveWorkspaceCredentials(ctx, manager, a.ID, a.AttemptID, request); !errors.Is(err, workspacedomain.ErrCredentialUnavailable) {
		t.Fatal("revoked role resolved")
	}
	finish(a, "cancelled")
	proposal = interview(workspace.ID, proposal.Content)
	ref, err = p.WorkspaceService.SaveWorkspaceCredentials(ctx, workspace.ID, role, 1, workspacedomain.CredentialValues{Username: "synthetic-user", Password: "synthetic-new-password"})
	if err != nil || *ref.SecretVersion != 2 {
		t.Fatal("revoked credential version reused", err)
	}
	confirmed, _, err := p.WorkspaceService.ActWorkspaceProposal(ctx, workspace.ID, proposal.ID, "confirm", 1)
	if err != nil || !confirmed.Capabilities.CredentialLogin.Available {
		t.Fatal("confirmed role capability", err)
	}
	current, err := p.TestcaseService.Draft(ctx, test.ID)
	if err != nil || current.ScriptOrigin != "manual" || current.ValidationRunID != nil || current.WorkspaceContext.RoleRefs[0].SecretVersion == nil || *current.WorkspaceContext.RoleRefs[0].SecretVersion != 2 {
		t.Fatal("role/config refresh changed source or kept old ref")
	}
	loginValidation, err := (testcaseHTTP{p.TestcaseService}).ValidateDraft(ctx, test.ID, resumed.ID, current.Revision)
	if err != nil {
		t.Fatal(err)
	}
	a = claim(loginValidation.ID)
	request.SecretVersion = 2
	if _, err := p.WorkspaceService.ResolveWorkspaceCredentials(ctx, manager, a.ID, a.AttemptID, request); err != nil {
		t.Fatal("manual trusted login", err)
	}
	unaffected, err := p.RunService.CreateRun(ctx, test.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.WorkspaceService.RevokeWorkspaceCredentials(ctx, workspace.ID, role, 2); err != nil {
		t.Fatal(err)
	}
	unchangedRun, err := p.RunService.Run(ctx, unaffected.ID)
	if err != nil || unchangedRun.Status != "queued" {
		t.Fatal("credential revocation cancelled unrelated manual run")
	}
	if err := workspacedomain.LoadRunRoles(ctx, p.DB, a.ID); !errors.Is(err, workspacedomain.ErrCredentialUnavailable) {
		t.Fatal("revoked credential still qualifies evidence", err)
	}
	finish(a, "cancelled")
	if _, err := p.RunService.Cancel(ctx, unaffected.ID); err != nil {
		t.Fatal(err)
	}

	seedRun, err := p.RunService.CreateRun(ctx, "10000000-0000-4000-8000-000000000001")
	if err != nil || seedRun.ScriptOrigin != "manual" {
		t.Fatal("seed script origin", err)
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE runs SET script_origin='ai' WHERE id=$1`, seedRun.ID); err == nil {
		t.Fatal("run origin mutable")
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE test_versions SET script_origin='ai' WHERE id=$1`, version.ID); err == nil {
		t.Fatal("version origin mutable")
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE draft_revisions SET script_origin='ai' WHERE test_id=$1`, test.ID); err == nil {
		t.Fatal("revision origin mutable")
	}
	p.WithWorkspace(workspacedomain.Config{CredentialTLS: p.WorkspaceService.CredentialTransportProtected()})
	if _, err := p.WorkspaceService.ResolveWorkspaceCredentials(ctx, manager, a.ID, a.AttemptID, request); !errors.Is(err, workspacedomain.ErrSecretsUnavailable) {
		t.Fatal("missing key fallback")
	}
}
