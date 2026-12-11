//go:build integration

package assembly

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

// Opt in only with TEST_DATABASE_URL for an isolated database. The shared
// helper creates/drops one random schema and has no service-DB fallback.
func TestWorkspaceProposalIsolationAndSnapshots(t *testing.T) {
	p, ctx := workspaceTestDB(t)
	ctx = withActor(ctx, platformActor{user: access.PresentUser(access.DevelopmentAdmin, "Super Admin", core.SuperAdmin)})

	seeded, err := p.WorkspaceService.Workspaces(ctx)
	if err != nil || len(seeded) != 1 || seeded[0].Lifecycle != "draft" || seeded[0].Settings != nil || seeded[0].ScopeStatus != "unconfirmed" {
		t.Fatalf("seeded draft Workspace: %+v %v", seeded, err)
	}
	files, err := rundomain.NewLocalArtifacts(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p.WithRun(files)
	vault, err := workspacedomain.NewSecretVault(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{23}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	p.WithWorkspace(workspacedomain.Config{Secrets: vault})
	w1, err := managedAuthorTestWorkspace(t, ctx, p, "第一工作區")
	if err != nil {
		t.Fatal(err)
	}
	w2, err := managedAuthorTestWorkspace(t, ctx, p, "第二工作區")
	if err != nil {
		t.Fatal(err)
	}
	// Manual execution is available before AI scope confirmation.
	if w1.ConversationID == w2.ConversationID || !w1.Capabilities.ManualExecution.Available || w1.Revision != 1 || w1.Settings != nil {
		t.Fatal("workspace isolation/defaults")
	}
	test, err := p.TestcaseService.CreateTest(ctx, w1.ID, "測試", "")
	if err != nil {
		t.Fatal(err)
	}
	editing, _, err := p.TestcaseService.StartEditingSession(ctx, test.ID)
	if err != nil {
		t.Fatal(err)
	}
	beforeDraft := *editing.Draft
	beforeDraft, err = p.TestcaseService.SaveDraft(ctx, test.ID, beforeDraft.EditingSessionID, beforeDraft.Revision,
		`import { test, expect } from '@playwright/test'; test('synthetic', async ({page}) => { await page.setContent('<h1>synthetic</h1>'); await expect(page.getByRole('heading')).toHaveText('synthetic'); });`)
	if err != nil {
		t.Fatal(err)
	}
	if beforeDraft.WorkspaceContext == nil || beforeDraft.WorkspaceContext.WorkspaceID != w1.ID {
		t.Fatal("new draft owner snapshot missing")
	}
	// Manual edits may run before confirmation. Use an AI-origin draft to keep
	// the scope-denial assertion on the path it protects.
	aiTest, err := p.TestcaseService.CreateTest(ctx, w1.ID, "AI scoped draft", "")
	if err != nil {
		t.Fatal(err)
	}
	aiSession, _, err := p.TestcaseService.StartEditingSession(ctx, aiTest.ID)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	d, _, err := testcase.RequireEditingDraft(ctx, tx, aiTest.ID, aiSession.ID)
	if err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	d, err = testcase.SaveDraftScript(ctx, tx, d, beforeDraft.Script, "ai")
	if err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := (testcaseHTTP{p.TestcaseService}).ValidateDraft(ctx, aiTest.ID, aiSession.ID, d.Revision); !errors.Is(err, workspacedomain.ErrScopeConfirmation) {
		t.Fatalf("unsafe validation queued: %v", err)
	}
	var blockedRuns int
	if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM runs WHERE test_id=$1`, aiTest.ID).Scan(&blockedRuns); err != nil || blockedRuns != 0 {
		t.Fatalf("blocked validation still created a Run: %d %v", blockedRuns, err)
	}
	const manager = "m8-isolated-manager"
	if err := p.Nodes.RegisterManager(ctx, manager, 1); err != nil {
		t.Fatal(err)
	}
	submit := func(w workspacedomain.Workspace) *rundomain.Assignment {
		t.Helper()
		current, err := p.WorkspaceService.Workspace(ctx, w.ID)
		if err != nil {
			t.Fatal(err)
		}
		c, err := p.WorkspaceService.WorkspaceConversation(ctx, w.ID)
		if err != nil {
			t.Fatal(err)
		}
		s, err := p.AuthorService.CreateWorkspaceAuthor(ctx, w.ID, "請整理非機密設定", current.Revision, c.ContextRevision)
		if err != nil {
			t.Fatal(err)
		}
		if s.Run.TestID != nil || s.Run.WorkspaceID != w.ID || s.Run.AuthorMode != "workspace" || s.Run.EditingSessionID != nil {
			t.Fatalf("invalid workspace owner: %+v", s)
		}
		if _, err := p.AuthorService.CreateWorkspaceAuthor(ctx, w.ID, "重複", current.Revision, c.ContextRevision+1); !errors.Is(err, core.ErrConflict) {
			t.Fatal("concurrent workspace task accepted")
		}
		a, err := claimFixtureAssignment(ctx, p, manager, 1)
		if err != nil || a == nil || a.ID != s.Run.ID ||
			(current.Settings == nil && !offlineAuthorAllowed(*a)) ||
			(current.Settings != nil && !author.HasBrowserTools(a.Author)) {
			t.Fatalf("claim workspace interview: %+v %v", a, err)
		}
		return a
	}
	complete := func(a *rundomain.Assignment, config *workspacedomain.WorkspaceConfig) {
		t.Helper()
		body, err := json.Marshal(workspaceAuthorOutput{Message: "非機密設定提案，尚未探索網站", Proposal: config})
		if err != nil {
			t.Fatal(err)
		}
		artifact, err := p.Artifacts.Save(a.ID, a.AttemptID, "author.json", strings.NewReader(string(body)))
		if err != nil {
			t.Fatal(err)
		}
		if err := p.RunService.SaveArtifact(ctx, artifact); err != nil {
			t.Fatal(err)
		}
		if err := completeFixtureAssignment(ctx, p, manager, a.ID, a.AttemptID, rundomain.Result{Status: "succeeded"}); err != nil {
			t.Fatal(err)
		}
		if err := completeFixtureAssignment(ctx, p, manager, a.ID, a.AttemptID, rundomain.Result{Status: "succeeded"}); err != nil {
			t.Fatalf("duplicate result: %v", err)
		}
		if err := p.managerWork().ReleaseSlots(ctx, manager, nil); err != nil {
			t.Fatal(err)
		}
	}
	config := workspaceConfigFixture()
	config.Targets[0].TestScope = workspacedomain.TestScopeGuest
	a := submit(w1)
	complete(a, &config)
	pending, err := p.WorkspaceService.Workspace(ctx, w1.ID)
	if err != nil || pending.CurrentProposal == nil || pending.CurrentProposal.Status != "pending" || pending.Settings != nil || len(pending.Roles) != 0 {
		t.Fatalf("result auto-applied or missing proposal: %+v %v", pending, err)
	}
	proposal := seedAssignedProposalRole(t, p, ctx, *pending.CurrentProposal, config.LoginRoles[0])
	if _, err := p.WorkspaceService.WorkspaceProposal(ctx, w2.ID, proposal.ID); !errors.Is(err, core.ErrNotFound) {
		t.Fatal("cross-workspace proposal exposed")
	}
	if _, _, err := p.WorkspaceService.ActWorkspaceProposal(ctx, w2.ID, proposal.ID, "confirm", 1); !errors.Is(err, core.ErrNotFound) {
		t.Fatal("cross-workspace confirmation accepted")
	}
	role := *proposal.Content.LoginRoles[0].RoleID
	if _, err := p.WorkspaceService.SaveWorkspaceCredentials(ctx, w2.ID, role, 0, workspacedomain.CredentialValues{Username: "synthetic", Password: "synthetic"}); !errors.Is(err, core.ErrNotFound) {
		t.Fatal("cross-workspace role accepted")
	}
	_, scoped, err := p.WorkspaceService.ActWorkspaceProposal(ctx, w1.ID, proposal.ID, "confirm-scope", 1)
	if err != nil || !scoped.ScopeConfirmed {
		t.Fatalf("scope confirmation: %v", err)
	}
	confirmed, applied, err := p.WorkspaceService.ActWorkspaceProposal(ctx, w1.ID, proposal.ID, "confirm", 1)
	if err != nil || confirmed.Revision != 2 || confirmed.Lifecycle != "active" || confirmed.Settings == nil || !confirmed.Capabilities.ManualExecution.Available || applied.Status != "applied" {
		t.Fatalf("confirm: %+v %v", confirmed, err)
	}
	again, _, err := p.WorkspaceService.ActWorkspaceProposal(ctx, w1.ID, proposal.ID, "confirm", 1)
	if err != nil || again.Revision != 2 {
		t.Fatal("confirmation not idempotent")
	}
	afterDraft, err := p.TestcaseService.Draft(ctx, test.ID)
	if err != nil || afterDraft.Revision != beforeDraft.Revision+1 || afterDraft.Script != beforeDraft.Script || afterDraft.ValidationRunID != nil || afterDraft.WorkspaceContext.SettingsRevision != 2 {
		t.Fatalf("active draft not invalidated: %+v %v", afterDraft, err)
	}
	oldRun, err := p.RunService.Run(ctx, a.ID)
	if err != nil || oldRun.WorkspaceContext.Config != nil || oldRun.WorkspaceContext.SettingsRevision != 1 {
		t.Fatal("existing run snapshot silently changed")
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE runs SET workspace_context='{}' WHERE id=$1`, a.ID); err == nil {
		t.Fatal("run context mutable")
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE draft_revisions SET workspace_context='{}' WHERE test_id=$1`, test.ID); err == nil {
		t.Fatal("draft context mutable")
	}
	if _, err := p.WorkspaceService.PatchWorkspace(ctx, w1.ID, workspacedomain.WorkspacePatch{Revision: 2}); !errors.Is(err, workspacedomain.ErrProposalRequired) {
		t.Fatal("PATCH bypass remains")
	}
	if _, err := p.TestcaseService.Publish(ctx, test.ID, afterDraft.EditingSessionID, afterDraft.Revision, core.NewID(), true); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("new publish not gated: %v", err)
	}
	seedTests, err := p.TestcaseService.Tests(ctx, seeded[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	run, err := p.RunService.CreateRun(ctx, seedTests[0].ID)
	if err != nil || run.ScriptOrigin != "manual" {
		t.Fatal("manual seed run", err)
	}
	if _, err := p.RunService.Cancel(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	values := workspacedomain.CredentialValues{Username: "synthetic-user", Password: "synthetic-password"}
	ref, err := p.WorkspaceService.SaveWorkspaceCredentials(ctx, w1.ID, role, 0, values)
	if err != nil || !ref.Configured || ref.SecretVersion == nil || *ref.SecretVersion != 1 {
		t.Fatalf("first credential save: %+v %v", ref, err)
	}
	if _, err := p.WorkspaceService.SaveWorkspaceCredentials(ctx, w1.ID, role, 0, values); !errors.Is(err, core.ErrConflict) {
		t.Fatal("stale credential version accepted")
	}
	revoked, err := p.WorkspaceService.RevokeWorkspaceCredentials(ctx, w1.ID, role, 1)
	if err != nil || revoked.Configured || *revoked.SecretVersion != 1 {
		t.Fatal("revocation reset version")
	}
	ref, err = p.WorkspaceService.SaveWorkspaceCredentials(ctx, w1.ID, role, 1, values)
	if err != nil || *ref.SecretVersion != 2 {
		t.Fatal("revoked version reused")
	}
	var nonce, sealed []byte
	if err := p.DB.QueryRowContext(ctx, `SELECT nonce,ciphertext FROM workspace_secrets WHERE role_id=$1 AND secret_version=2`, role).Scan(&nonce, &sealed); err != nil {
		t.Fatal(err)
	}
	opened, err := p.WorkspaceService.SecretVault().Open(w1.ID, role, *ref.SecretRef, 2, nonce, sealed)
	if err != nil || opened != values || bytes.Contains(sealed, []byte(values.Password)) {
		t.Fatal("AEAD persisted values invalid")
	}
	// Listing must preserve current proposals and the role-derived capabilities
	// while still applying each member's projection after capability evaluation.
	p.WithWorkspace(workspacedomain.Config{Secrets: p.WorkspaceService.SecretVault(), CredentialTLS: true})
	detail, err := p.WorkspaceService.Workspace(ctx, w1.ID)
	if err != nil || !detail.Capabilities.CredentialLogin.Available {
		t.Fatal("expected configured credential capability", err)
	}
	checkList := func(items []workspacedomain.Workspace, expected workspacedomain.Workspace) {
		t.Helper()
		if len(items) != 3 || items[0].ID >= items[1].ID || items[1].ID >= items[2].ID {
			t.Fatal("expected three workspaces in ascending ID order")
		}
		for _, item := range items {
			if item.ID == w2.ID && (item.CurrentProposal != nil || len(item.Roles) != 0) {
				t.Fatal("proposal or role crossed workspace")
			}
			if item.ID == w1.ID && core.JSONText(item) != core.JSONText(expected) {
				t.Fatal("list and detail disagree for workspace with proposal and credentials")
			}
		}
	}
	items, err := p.WorkspaceService.Workspaces(ctx)
	if err != nil {
		t.Fatal(err)
	}
	checkList(items, detail)
	items, err = p.WorkspaceService.MemberWorkspaces(ctx, access.DevelopmentQA)
	if err != nil {
		t.Fatal(err)
	}
	checkList(items, workspacedomain.Present(detail, access.PermissionsForWorkspace(core.NoSiteRole, access.WorkspaceQA)))
	p.WithWorkspace(workspacedomain.Config{CredentialTLS: p.WorkspaceService.CredentialTransportProtected()})
	if _, err := p.WorkspaceService.SaveWorkspaceCredentials(ctx, w1.ID, role, 2, values); !errors.Is(err, workspacedomain.ErrSecretsUnavailable) {
		t.Fatal("missing key fallback")
	}
	// A subsequent interview invalidates an older proposal. Cross-workspace
	// conversations stay empty, and result/cancel never overwrites active config.
	second := submit(w1)
	same := *confirmed.Settings
	complete(second, &same)
	newest, err := p.WorkspaceService.Workspace(ctx, w1.ID)
	if err != nil {
		t.Fatal(err)
	}
	noOp, _, err := p.WorkspaceService.ActWorkspaceProposal(ctx, w1.ID, newest.CurrentProposal.ID, "confirm", 2)
	if err != nil || noOp.Revision != 2 {
		t.Fatal("no-op confirm bumped revision")
	}
	third := submit(w1)
	same.BackgroundSummary = "候選背景"
	complete(third, &same)
	newest, err = p.WorkspaceService.Workspace(ctx, w1.ID)
	if err != nil {
		t.Fatal(err)
	}
	staleID := newest.CurrentProposal.ID
	if _, _, err := p.WorkspaceService.ActWorkspaceProposal(ctx, w1.ID, staleID, "confirm", 1); !errors.Is(err, core.ErrConflict) {
		t.Fatal("old revision confirmed")
	}
	stale, err := p.WorkspaceService.WorkspaceProposal(ctx, w1.ID, staleID)
	if err != nil || stale.Status != "stale" || stale.InvalidationReason == nil {
		t.Fatal("stale reason not persisted")
	}
	fourth := submit(w1)
	complete(fourth, &same)
	newest, err = p.WorkspaceService.Workspace(ctx, w1.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, cancelled, err := p.WorkspaceService.ActWorkspaceProposal(ctx, w1.ID, newest.CurrentProposal.ID, "cancel", 2)
	if err != nil || cancelled.Status != "cancelled" || cancelled.ScopeConfirmed {
		t.Fatal("cancel proposal")
	}
	fifth := submit(w1)
	if _, err := p.RunService.Cancel(ctx, fifth.ID); err != nil {
		t.Fatal(err)
	}
	complete(fifth, &same)
	last, err := p.WorkspaceService.Workspace(ctx, w1.ID)
	if err != nil || last.Revision != 2 || last.Settings.BackgroundSummary != confirmed.Settings.BackgroundSummary || last.CurrentProposal.Status != "cancelled" {
		t.Fatal("late cancelled result applied")
	}
	other, err := p.WorkspaceService.WorkspaceConversation(ctx, w2.ID)
	if err != nil || len(other.Messages) != 0 || other.ContextRevision != 0 {
		t.Fatal("conversation crossed workspace")
	}
	owner, _, err := p.AccessService.ResolveWorkspace(ctx, "runs", a.ID)
	if err != nil || owner != w1.ID {
		t.Fatal("resource owner not derived from DB")
	}
	public, _ := json.Marshal(last)
	if bytes.Contains(public, []byte(values.Password)) || bytes.Contains(public, []byte(values.Username)) {
		t.Fatal("credential values exposed")
	}
}

func seedAssignedProposalRole(t *testing.T, p *services, ctx context.Context, proposal workspacedomain.WorkspaceProposal, role workspacedomain.WorkspaceRole) workspacedomain.WorkspaceProposal {
	t.Helper()
	// A saved proposal may retain a role with its own ID, independent of test accounts.
	role.RoleID = core.StringPointer(core.NewID())
	if _, err := p.DB.ExecContext(ctx, `INSERT INTO workspace_roles(id,workspace_id) VALUES($1,$2)`, role.RoleID, proposal.WorkspaceID); err != nil {
		t.Fatal(err)
	}
	proposal.Content.LoginRoles = append(proposal.Content.LoginRoles, role)
	if _, err := p.DB.ExecContext(ctx, `UPDATE workspace_proposals SET content=$2,scope_hash=$3 WHERE id=$1`,
		proposal.ID, core.JSONText(proposal.Content), workspacedomain.ScopeHash(proposal.Content)); err != nil {
		t.Fatal(err)
	}
	return proposal
}
