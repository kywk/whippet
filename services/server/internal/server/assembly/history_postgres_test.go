//go:build integration

package assembly

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

// Production author Runs carry the current tool snapshot. History for those
// Runs must use the harness tool contract; the v9 /history route is legacy only.
func snapshotHistory(p *services, ctx context.Context, manager, run, attempt string, cursor *string) (author.HistoryPage, error) {
	registry, err := toolregistry.Load()
	if err != nil {
		return author.HistoryPage{}, err
	}
	args, _ := json.Marshal(struct {
		Cursor *string `json:"cursor"`
	}{cursor})
	return p.AuthorService.HarnessHistory(ctx, manager, run, attempt,
		author.HarnessToolRequest{CallID: core.NewID(), Name: "read_conversation_history", Arguments: args}, registry)
}

// Exercise the real API, Engine session and PostgreSQL together. The original
// M9 tests checked HTTP and persistence separately, missing this call-site seam.
func TestM9HistoryRealHandlerCancelledFixture(t *testing.T) {
	p, ctx := workspaceTestDB(t)
	ctx = withActor(ctx, platformActor{user: access.PresentUser(access.DevelopmentAdmin, "Super Admin", core.SuperAdmin)})

	w, err := managedAuthorTestWorkspace(t, ctx, p, "handler fixture")
	if err != nil {
		t.Fatal(err)
	}
	test, err := p.TestcaseService.CreateTest(ctx, w.ID, "handler fixture", "")
	if err != nil {
		t.Fatal(err)
	}
	s, _, err := p.TestcaseService.StartEditingSession(ctx, test.ID)
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	engine := newFixtureEngine(p, log)
	defer engine.Close()
	session, err := engine.Attach(ctx, "m9-handler", 1, &recordPeer{})
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.Handle(ctx, session, core.NewEnvelope("heartbeat", "m9-handler", "", "", struct {
		Active []core.ActiveAttempt `json:"active"`
	}{[]core.ActiveAttempt{}})); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 12; n++ {
		content := "short filler " + strconv.Itoa(n)
		if n == 0 {
			content = "M9-handler-synthetic-marker"
		}
		submitted, err := p.AuthorService.CreateAuthor(ctx, test.ID, s.ID, content, s.Draft.Revision)
		if err != nil {
			t.Fatal(err)
		}
		if r, err := p.RunService.Cancel(ctx, submitted.Run.ID); err != nil || r.Status != "cancelled" {
			t.Fatal("queued fixture cancellation", err)
		}
	}
	submitted, err := p.AuthorService.CreateAuthor(ctx, test.ID, s.ID, "read the earliest decision", s.Draft.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := claimFixtureAssignment(ctx, p, "m9-handler", 1); err != nil {
		t.Fatal(err)
	}
	if err := engine.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	assignments, err := p.AssignmentService.Assignments(ctx, "m9-handler")
	if err != nil || len(assignments) != 1 || assignments[0].ID != submitted.Run.ID || assignments[0].Author.ContextRevision != 13 {
		t.Fatal("dispatch fixture context", err)
	}
	a := assignments[0]
	if err := engine.Handle(ctx, session, core.NewEnvelope("event", "m9-handler", a.ID, a.AttemptID, core.Event{EventID: core.NewID(), Kind: "started", Message: "Worker container starting"})); err != nil {
		t.Fatal(err)
	}
	handler := newFixtureAPI(p, nil, engine, "synthetic-m9-token", log).Handler(nil)
	var cursor *string
	found := false
	for n := 0; n < 2; n++ {
		request := author.HarnessToolRequest{CallID: core.NewID(), Name: "read_conversation_history", Arguments: json.RawMessage(core.JSONText(struct {
			Cursor *string `json:"cursor"`
		}{cursor}))}
		r := httptest.NewRequest("POST", "https://server/api/manager/runs/"+a.ID+"/attempts/"+a.AttemptID+"/tools", strings.NewReader(core.JSONText(request)))
		r.TLS = &tls.ConnectionState{}
		r.Header.Set("Authorization", "Bearer synthetic-m9-token")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, r)
		var envelope struct {
			RunID, AttemptID, CallID string
			Result                   author.HistoryPage
		}
		if response.Code != 200 || response.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(response.Body.Bytes(), &envelope) != nil || envelope.RunID != a.ID || envelope.AttemptID != a.AttemptID || envelope.CallID != request.CallID || envelope.Result.MaxSequence != a.Author.History.MaxSequence || len(envelope.Result.Items) != 6 {
			t.Fatalf("real handler page %d status=%d body=%s", n, response.Code, response.Body.String())
		}
		for _, item := range envelope.Result.Items {
			found = found || item.Content == "M9-handler-synthetic-marker"
		}
		cursor = envelope.Result.NextCursor
	}
	if !found || cursor != nil {
		t.Fatal("real handler failed to recover the marker in two pages")
	}
}

func historyInsert(t *testing.T, p *services, ctx context.Context, conversation, content string) int64 {
	t.Helper()
	var seq int64
	if err := p.DB.QueryRowContext(ctx, `INSERT INTO messages(id,conversation_id,role,content,proposed_script)
 VALUES($1,$2,'user',$3,'private proposed script') RETURNING sequence`, core.NewID(), conversation, content).Scan(&seq); err != nil {
		t.Fatal(err)
	}
	return seq
}

func TestM9HistoryOwnersAndCutoff(t *testing.T) {
	p, ctx := workspaceTestDB(t)
	ctx = withActor(ctx, platformActor{user: access.PresentUser(access.DevelopmentAdmin, "Super Admin", core.SuperAdmin)})

	w, err := managedAuthorTestWorkspace(t, ctx, p, "M9 history")
	if err != nil {
		t.Fatal(err)
	}
	other, err := managedAuthorTestWorkspace(t, ctx, p, "M9 other")
	if err != nil {
		t.Fatal(err)
	}
	test, err := p.TestcaseService.CreateTest(ctx, w.ID, "history", "")
	if err != nil {
		t.Fatal(err)
	}
	s, _, err := p.TestcaseService.StartEditingSession(ctx, test.ID)
	if err != nil {
		t.Fatal(err)
	}
	foreignTest, err := p.TestcaseService.CreateTest(ctx, w.ID, "other session", "")
	if err != nil {
		t.Fatal(err)
	}
	foreignSession, _, err := p.TestcaseService.StartEditingSession(ctx, foreignTest.ID)
	if err != nil {
		t.Fatal(err)
	}
	first := historyInsert(t, p, ctx, s.ConversationID, "old decision outside recent window")
	foreignSeq := historyInsert(t, p, ctx, foreignSession.ConversationID, "foreign session must stay hidden")
	foreignWorkspaceSeq := historyInsert(t, p, ctx, other.ConversationID, "foreign workspace must stay hidden")
	for n := 0; n < 13; n++ {
		historyInsert(t, p, ctx, s.ConversationID, "recent "+strconv.Itoa(n))
	}
	long := strings.Repeat("台🙂", 1800)
	last := historyInsert(t, p, ctx, s.ConversationID, long)
	submitted, err := p.AuthorService.CreateAuthor(ctx, test.ID, s.ID, "current turn excluded from history", s.Draft.Revision)
	if err != nil {
		t.Fatal(err)
	}
	const manager = "m9-history"
	if err := p.Nodes.RegisterManager(ctx, manager, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := snapshotHistory(p, ctx, manager, submitted.Run.ID, core.NewID(), nil); !errors.Is(err, author.ErrHistoryUnavailable) {
		t.Fatal("queued run read history", err)
	}
	a, err := claimFixtureAssignment(ctx, p, manager, 1)
	if err != nil || a == nil || a.ID != submitted.Run.ID || a.Author.History == nil || a.Author.History.MaxSequence != strconv.FormatInt(last, 10) || !containsHistoryTool(a.Author.AllowedTools) || !offlineAuthorAllowed(*a) {
		t.Fatal("test author cutoff/routing", err)
	}
	for _, m := range a.Author.Messages {
		if strings.Contains(m.Content, "old decision") {
			t.Fatal("full history was eagerly sent")
		}
	}
	late := historyInsert(t, p, ctx, s.ConversationID, "late message must stay hidden")
	var cursor *string
	contents := map[string]string{}
	for n := 0; n < 4; n++ {
		page, err := snapshotHistory(p, ctx, manager, a.ID, a.AttemptID, cursor)
		if err != nil || page.WorkspaceID != w.ID || core.StringValue(page.TestID) != test.ID || core.StringValue(page.EditingSessionID) != s.ID || page.ConversationID != s.ConversationID || page.MaxSequence != strconv.FormatInt(last, 10) || len(page.Items) > 6 {
			t.Fatalf("bound page: %+v %v", page, err)
		}
		size := 0
		for _, item := range page.Items {
			contents[item.Sequence] += item.Content
			size += len(item.Content)
		}
		data, _ := json.Marshal(page)
		if size > 8192 || bytes.Contains(data, []byte("private proposed script")) || bytes.Contains(data, []byte("current turn")) || bytes.Contains(data, []byte("late message")) || bytes.Contains(data, []byte("foreign")) {
			t.Fatal("history exceeded its data/size boundary")
		}
		cursor = page.NextCursor
		if cursor == nil {
			break
		}
	}
	if cursor != nil || contents[strconv.FormatInt(first, 10)] != "old decision outside recent window" || contents[strconv.FormatInt(last, 10)] != long {
		t.Fatal("bounded pagination lost old decision or UTF-8 content")
	}
	// The complete pagination consumes this attempt's four-call tool quota.
	// Reset only the fixture's call ledger before independent cursor probes.
	if _, err := p.DB.ExecContext(ctx, `DELETE FROM harness_history_calls WHERE run_id=$1 AND attempt_id=$2`, a.ID, a.AttemptID); err != nil {
		t.Fatal(err)
	}
	for _, seq := range []int64{foreignSeq, foreignWorkspaceSeq} {
		page, err := snapshotHistory(p, ctx, manager, a.ID, a.AttemptID, historyPosition(seq, 0))
		if err != nil || len(page.Items) != 1 || page.Items[0].Sequence != strconv.FormatInt(first, 10) {
			t.Fatal("foreign cursor widened scope", err)
		}
		if _, err := snapshotHistory(p, ctx, manager, a.ID, a.AttemptID, historyPosition(seq, 1)); !errors.Is(err, core.ErrInvalid) {
			t.Fatal("offset entered foreign sequence", err)
		}
	}
	for _, cursor := range []*string{historyPosition(late, 0), historyPosition(last, 1), historyPosition(last, int64(len(long)+1))} {
		if _, err := snapshotHistory(p, ctx, manager, a.ID, a.AttemptID, cursor); !errors.Is(err, core.ErrInvalid) {
			t.Fatal("future/misaligned/outside cursor accepted", err)
		}
	}
	for _, identity := range [][2]string{{"wrong", a.AttemptID}, {manager, core.NewID()}} {
		if _, err := snapshotHistory(p, ctx, identity[0], a.ID, identity[1], nil); !errors.Is(err, author.ErrHistoryUnavailable) {
			t.Fatal("wrong Manager/attempt read history", err)
		}
	}
	for _, status := range []string{"collecting", "cancelling", "cancelled", "succeeded", "failed", "interrupted", "timed_out"} {
		if _, err := p.DB.ExecContext(ctx, `UPDATE runs SET status=$2 WHERE id=$1`, a.ID, status); err != nil {
			t.Fatal(err)
		}
		if _, err := snapshotHistory(p, ctx, manager, a.ID, a.AttemptID, nil); !errors.Is(err, author.ErrHistoryUnavailable) {
			t.Fatalf("%s read history: %v", status, err)
		}
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE runs SET status='running' WHERE id=$1`, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE runs SET slot_released=true WHERE id=$1`, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := snapshotHistory(p, ctx, manager, a.ID, a.AttemptID, nil); !errors.Is(err, author.ErrHistoryUnavailable) {
		t.Fatal("released slot read history", err)
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE runs SET slot_released=false WHERE id=$1`, a.ID); err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"discarding", "discarded", "published"} {
		if _, err := p.DB.ExecContext(ctx, `UPDATE editing_sessions SET status=$2 WHERE id=$1`, s.ID, status); err != nil {
			t.Fatal(err)
		}
		if _, err := snapshotHistory(p, ctx, manager, a.ID, a.AttemptID, nil); !errors.Is(err, author.ErrHistoryUnavailable) {
			t.Fatal("closed session read history", err)
		}
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE editing_sessions SET status='active',context_revision=context_revision+1 WHERE id=$1`, s.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := snapshotHistory(p, ctx, manager, a.ID, a.AttemptID, nil); !errors.Is(err, author.ErrHistoryUnavailable) {
		t.Fatal("stale context read history", err)
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE editing_sessions SET context_revision=context_revision-1 WHERE id=$1`, s.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := p.TestcaseService.SaveDraft(ctx, test.ID, s.ID, s.Draft.Revision, "new manual script"); err != nil {
		t.Fatal(err)
	}
	if _, err := snapshotHistory(p, ctx, manager, a.ID, a.AttemptID, nil); !errors.Is(err, author.ErrHistoryUnavailable) {
		t.Fatal("stale draft read history", err)
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE runs SET status='cancelled',slot_released=true WHERE id=$1`, a.ID); err != nil {
		t.Fatal(err)
	}
	input := *a.Author
	input.SkillID = "acceptance-summary"
	summary, summaryAttempt := core.NewID(), core.NewID()
	if _, err := p.DB.ExecContext(ctx, `INSERT INTO runs(script_origin,id,workspace_id,test_id,kind,draft_revision,editing_session_id,script_snapshot,script_hash,timeout_ms,author_payload,workspace_settings,workspace_context,status,manager_id,attempt_id,slot_released)
 SELECT 'ai',$1,workspace_id,test_id,'author',draft_revision,editing_session_id,script_snapshot,script_hash,timeout_ms,$2,workspace_settings,workspace_context,'running',manager_id,$3,false FROM runs WHERE id=$4`, summary, core.JSONText(input), summaryAttempt, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := snapshotHistory(p, ctx, manager, summary, summaryAttempt, nil); !errors.Is(err, author.ErrHistoryUnavailable) {
		t.Fatal("summary obtained history even with a forged allowed tool", err)
	}
}

func TestM9WorkspaceHistoryAndLegacyDenial(t *testing.T) {
	p, ctx := workspaceTestDB(t)
	ctx = withActor(ctx, platformActor{user: access.PresentUser(access.DevelopmentAdmin, "Super Admin", core.SuperAdmin)})

	w, err := managedAuthorTestWorkspace(t, ctx, p, "M9 workspace history")
	if err != nil {
		t.Fatal(err)
	}
	const manager = "m9-workspace"
	if err := p.Nodes.RegisterManager(ctx, manager, 1); err != nil {
		t.Fatal(err)
	}
	s, err := p.AuthorService.CreateWorkspaceAuthor(ctx, w.ID, "first turn", w.Revision, 0)
	if err != nil {
		t.Fatal(err)
	}
	a, err := claimFixtureAssignment(ctx, p, manager, 1)
	if err != nil || a == nil || a.ID != s.Run.ID || a.Author.History == nil || a.Author.History.MaxSequence != "0" || !author.WorkspaceAuthorToolsValid(a.Author.AllowedTools) {
		t.Fatal("empty Workspace cutoff", err)
	}
	page, err := snapshotHistory(p, ctx, manager, a.ID, a.AttemptID, nil)
	if err != nil || page.TestID != nil || page.EditingSessionID != nil || page.Items == nil || len(page.Items) != 0 || page.NextCursor != nil {
		t.Fatal("workspace owner/empty page", err)
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE runs SET status='cancelled',slot_released=true WHERE id=$1`, a.ID); err != nil {
		t.Fatal(err)
	}
	old := historyInsert(t, p, ctx, w.ConversationID, "old workspace decision")
	s, err = p.AuthorService.CreateWorkspaceAuthor(ctx, w.ID, "follow-up", w.Revision, 1)
	if err != nil {
		t.Fatal(err)
	}
	a, err = claimFixtureAssignment(ctx, p, manager, 1)
	if err != nil || a == nil || a.ID != s.Run.ID || a.Author.History.MaxSequence != strconv.FormatInt(old, 10) {
		t.Fatal("follow-up bound", err)
	}
	page, err = snapshotHistory(p, ctx, manager, a.ID, a.AttemptID, nil)
	if err != nil || len(page.Items) != 2 || page.Items[0].Content != "old workspace decision" || page.Items[1].Content != "first turn" {
		t.Fatal("Workspace history contents", err)
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE conversations SET context_revision=context_revision+1 WHERE id=$1`, w.ConversationID); err != nil {
		t.Fatal(err)
	}
	if _, err := snapshotHistory(p, ctx, manager, a.ID, a.AttemptID, nil); !errors.Is(err, author.ErrHistoryUnavailable) {
		t.Fatal("Workspace stale context read history", err)
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE conversations SET context_revision=context_revision-1 WHERE id=$1`, w.ConversationID); err != nil {
		t.Fatal(err)
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE workspaces SET settings=jsonb_set(settings,'{revision}',to_jsonb($2::integer)) WHERE id=$1`, w.ID, w.Revision+1); err != nil {
		t.Fatal(err)
	}
	if _, err := snapshotHistory(p, ctx, manager, a.ID, a.AttemptID, nil); !errors.Is(err, author.ErrHistoryUnavailable) {
		t.Fatal("Workspace stale revision read history", err)
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE workspaces SET settings=jsonb_set(settings,'{revision}',to_jsonb($2::integer)) WHERE id=$1`, w.ID, w.Revision); err != nil {
		t.Fatal(err)
	}
	foreign, err := managedAuthorTestWorkspace(t, ctx, p, "foreign history owner")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE runs SET status='cancelled',slot_released=true WHERE id=$1`, a.ID); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*author.AuthorInput){
		func(input *author.AuthorInput) { input.History = nil },
		func(input *author.AuthorInput) { input.ConversationID = foreign.ConversationID },
		func(input *author.AuthorInput) { input.AllowedTools = []string{} },
	} {
		input := *a.Author
		mutate(&input)
		id, attempt := core.NewID(), core.NewID()
		_, err = p.DB.ExecContext(ctx, `INSERT INTO runs(script_origin,id,workspace_id,kind,script_snapshot,script_hash,timeout_ms,author_payload,workspace_settings,workspace_context,status,manager_id,attempt_id,slot_released)
 SELECT 'ai',$1,workspace_id,'author',script_snapshot,script_hash,timeout_ms,$2,workspace_settings,workspace_context,'running',manager_id,$3,false FROM runs WHERE id=$4`, id, core.JSONText(input), attempt, a.ID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := snapshotHistory(p, ctx, manager, id, attempt, nil); !errors.Is(err, author.ErrHistoryUnavailable) {
			t.Fatal("legacy/summary/foreign owner read history", err)
		}
		if _, err := p.DB.ExecContext(ctx, `UPDATE runs SET status='cancelled',slot_released=true WHERE id=$1`, id); err != nil {
			t.Fatal(err)
		}
	}
}

func TestM9SettingsResumeAndRevocation(t *testing.T) {
	p, ctx := workspaceTestDB(t)
	ctx = enableSeedAuthorGateway(t, ctx, p)

	files, err := rundomain.NewLocalArtifacts(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p.WithRun(files)
	vault, err := workspacedomain.NewSecretVault(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{29}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	p.WithWorkspace(workspacedomain.Config{Secrets: vault, CredentialTLS: true})
	if err = p.Nodes.RegisterManager(ctx, "m7-test", 1); err != nil {
		t.Fatal(err)
	}
	h := m7DBHarness{t, p, ctx, files}
	workspaces, err := p.WorkspaceService.Workspaces(ctx)
	if err != nil {
		t.Fatal(err)
	}
	w := workspaces[0]
	tests, err := p.TestcaseService.Tests(ctx, w.ID)
	if err != nil {
		t.Fatal(err)
	}
	test := tests[0]
	var oldVersion string
	if err = p.DB.QueryRowContext(ctx, `SELECT row_to_json(v)::text FROM test_versions v WHERE id=$1`, test.PublishedVersionID).Scan(&oldVersion); err != nil {
		t.Fatal(err)
	}
	s, _, err := p.TestcaseService.StartEditingSession(ctx, test.ID)
	if err != nil {
		t.Fatal(err)
	}
	c, err := p.WorkspaceService.WorkspaceConversation(ctx, w.ID)
	if err != nil {
		t.Fatal(err)
	}
	submission, err := p.AuthorService.CreateWorkspaceAuthor(ctx, w.ID, "update background", w.Revision, c.ContextRevision)
	if err != nil {
		t.Fatal(err)
	}
	a := h.claim(submission.Run.ID)
	config := workspaceConfigFixture()
	config.Targets[0].TestScope = workspacedomain.TestScopeGuest
	config.BackgroundSummary = "M9 new confirmed background"
	h.upload(a, "author.json", core.JSONText(workspaceAuthorOutput{Message: "proposal", Proposal: &config}))
	h.complete(a, "succeeded")
	h.release()
	w, err = p.WorkspaceService.Workspace(ctx, w.ID)
	if err != nil || w.CurrentProposal == nil {
		t.Fatal("proposal", err)
	}
	legacyProposal := seedAssignedProposalRole(t, p, ctx, *w.CurrentProposal, config.LoginRoles[0])
	w, proposal, err := p.WorkspaceService.ActWorkspaceProposal(ctx, w.ID, legacyProposal.ID, "confirm", w.Revision)
	if err != nil {
		t.Fatal(err)
	}
	resumed, created, err := p.TestcaseService.StartEditingSession(ctx, test.ID)
	if err != nil || created || resumed.ID != s.ID || resumed.Draft.Revision != s.Draft.Revision+1 || resumed.Draft.Script != s.Draft.Script || resumed.Draft.ScriptOrigin != s.Draft.ScriptOrigin || resumed.Draft.WorkspaceContext.Config.BackgroundSummary != config.BackgroundSummary || resumed.Draft.ValidationRunID != nil || resumed.Summary != nil {
		t.Fatal("same-session resume did not retain new snapshot", err)
	}
	role := *proposal.Content.LoginRoles[0].RoleID
	ref, err := p.WorkspaceService.SaveWorkspaceCredentials(ctx, w.ID, role, 0, workspacedomain.CredentialValues{Username: "synthetic-m9-user", Password: "synthetic-m9-password"})
	if err != nil {
		t.Fatal(err)
	}
	resumed, _, err = p.TestcaseService.StartEditingSession(ctx, test.ID)
	if err != nil {
		t.Fatal(err)
	}
	submission, err = p.AuthorService.CreateAuthor(ctx, test.ID, s.ID, "continue using updated background", resumed.Draft.Revision)
	if err != nil {
		t.Fatal(err)
	}
	a = h.claim(submission.Run.ID)
	if a.WorkspaceContext.Config.BackgroundSummary != config.BackgroundSummary || a.Author.EditingSessionID != s.ID {
		t.Fatal("new author lost confirmed background")
	}
	request := workspacedomain.CredentialRequest{RoleID: role, SecretRef: *ref.SecretRef, SecretVersion: *ref.SecretVersion}
	if _, err := p.WorkspaceService.ResolveWorkspaceCredentials(ctx, "m7-test", a.ID, a.AttemptID, request); err != nil {
		t.Fatal("current role unavailable", err)
	}
	browserRole := browserRoleLease(t, p, ctx, w.ID, role)
	if _, err := p.WorkspaceService.RevokeWorkspaceCredentials(ctx, w.ID, role, *ref.SecretVersion); err != nil {
		t.Fatal(err)
	}
	if _, err := p.WorkspaceService.ResolveWorkspaceCredentials(ctx, "m7-test", a.ID, a.AttemptID, request); !errors.Is(err, workspacedomain.ErrCredentialUnavailable) {
		t.Fatal("revoked role resolved", err)
	}
	if err := browserRole(); !errors.Is(err, workspacedomain.ErrCredentialUnavailable) {
		t.Fatal("revoked role resolved for a browser session", err)
	}
	if _, err := snapshotHistory(p, ctx, "m7-test", a.ID, a.AttemptID, nil); !errors.Is(err, author.ErrHistoryUnavailable) {
		t.Fatal("revoked/stale attempt read history", err)
	}
	run, err := p.RunService.Run(ctx, a.ID)
	if err != nil || run.Status != "cancelling" {
		t.Fatal("resolved-role revocation did not cancel attempt", err)
	}
	var version string
	if err = p.DB.QueryRowContext(ctx, `SELECT row_to_json(v)::text FROM test_versions v WHERE id=$1`, test.PublishedVersionID).Scan(&version); err != nil || version != oldVersion {
		t.Fatal("settings/role changes overwrote historical version", err)
	}
}
