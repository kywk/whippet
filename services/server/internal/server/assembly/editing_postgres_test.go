//go:build integration

package assembly

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

type m7DBHarness struct {
	t     *testing.T
	p     *services
	ctx   context.Context
	files *rundomain.LocalArtifacts
}

func (h m7DBHarness) claim(id string) *rundomain.Assignment {
	h.t.Helper()
	a, err := claimFixtureAssignment(h.ctx, h.p, "m7-test", 1)
	if err != nil || a == nil || a.ID != id {
		h.t.Fatalf("claim %s: %+v %v", id, a, err)
	}
	return a
}
func (h m7DBHarness) upload(a *rundomain.Assignment, name, body string) {
	h.t.Helper()
	item, err := h.files.Save(a.ID, a.AttemptID, name, strings.NewReader(body))
	if err != nil {
		h.t.Fatal(err)
	}
	if err = h.p.RunService.SaveArtifact(h.ctx, item); err != nil {
		h.t.Fatal(err)
	}
}
func (h m7DBHarness) complete(a *rundomain.Assignment, status string) {
	h.t.Helper()
	if err := completeFixtureAssignment(h.ctx, h.p, "m7-test", a.ID, a.AttemptID, rundomain.Result{Status: status}); err != nil {
		h.t.Fatal(err)
	}
}
func (h m7DBHarness) release() {
	h.t.Helper()
	if err := h.p.managerWork().ReleaseSlots(h.ctx, "m7-test", nil); err != nil {
		h.t.Fatal(err)
	}
}

func TestM7EditingLifecycle(t *testing.T) {
	p, ctx := workspaceTestDB(t)
	ctx = enableSeedAuthorGateway(t, ctx, p)

	manualSeedVersions(t, p, ctx)
	files, err := rundomain.NewLocalArtifacts(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p.WithRun(files)
	h := m7DBHarness{t, p, ctx, files}
	const testID = "10000000-0000-4000-8000-000000000001"
	const otherID = "10000000-0000-4000-8000-000000000002"
	var initialReadRows int
	if err := p.DB.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM drafts)+(SELECT count(*) FROM editing_sessions)+(SELECT count(*) FROM conversations)`).Scan(&initialReadRows); err != nil {
		t.Fatal(err)
	}
	item, err := p.TestcaseService.Test(ctx, testID)
	if err != nil || item.ActiveEditingSession != nil {
		t.Fatalf("test pure read: %+v %v", item, err)
	}
	if s, err := p.TestcaseService.EditingSession(ctx, testID, ""); err != nil || s != nil {
		t.Fatalf("session pure read: %+v %v", s, err)
	}
	if _, err := p.TestcaseService.Draft(ctx, testID); !errors.Is(err, core.ErrNotFound) {
		t.Fatal("GET draft created a draft")
	}
	if _, err := p.AuthorService.Conversation(ctx, testID, ""); !errors.Is(err, core.ErrNotFound) {
		t.Fatal("GET conversation created data")
	}
	var count int
	if err := p.DB.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM drafts)+(SELECT count(*) FROM editing_sessions)+(SELECT count(*) FROM conversations)`).Scan(&count); err != nil || count != initialReadRows {
		t.Fatalf("reads added data: %d %v", count, err)
	}
	versions, err := p.TestcaseService.Versions(ctx, testID)
	if err != nil || versions[0].Description == "" || versions[0].BackgroundSummary == "" {
		t.Fatal("seed version metadata missing", err)
	}
	type started struct {
		s       testcase.EditingSession
		created bool
		err     error
	}
	ch := make(chan started, 2)
	for i := 0; i < 2; i++ {
		go func() {
			s, created, err := p.TestcaseService.StartEditingSession(ctx, testID)
			ch <- started{s, created, err}
		}()
	}
	first, second := <-ch, <-ch
	if first.err != nil || second.err != nil || first.s.ID != second.s.ID || first.created == second.created {
		t.Fatalf("concurrent start/resume: %+v %+v", first, second)
	}
	session := first.s
	draft := *session.Draft
	if _, err := p.TestcaseService.EditingSession(ctx, otherID, session.ID); !errors.Is(err, core.ErrNotFound) {
		t.Fatal("cross-Test session visible")
	}
	if _, err := p.AuthorService.Conversation(ctx, otherID, session.ID); !errors.Is(err, core.ErrNotFound) {
		t.Fatal("cross-Test conversation visible")
	}
	unnamed, err := p.TestcaseService.CreateTest(ctx, session.WorkspaceID, "", "")
	if err != nil || unnamed.Name != "未命名測試" {
		t.Fatalf("new Test form gate: %+v %v", unnamed, err)
	}
	if err := p.Nodes.RegisterManager(ctx, "m7-test", 1); err != nil {
		t.Fatal(err)
	}
	validation, err := (testcaseHTTP{p.TestcaseService}).ValidateDraft(ctx, testID, session.ID, draft.Revision)
	if err != nil {
		t.Fatal(err)
	}
	v := h.claim(validation.ID)
	h.upload(v, "report.html", "<!doctype html><h1>passed</h1>")
	h.upload(v, "results.json", `{"stats":{"expected":1,"unexpected":0,"flaky":0,"skipped":0,"duration":12},"errors":[]}`)
	h.complete(v, "succeeded")
	summary, err := p.AuthorService.CreateSummary(ctx, testID, session.ID, draft.Revision, validation.ID)
	if err != nil {
		t.Fatal(err)
	}
	duplicate, err := p.AuthorService.CreateSummary(ctx, testID, session.ID, draft.Revision, validation.ID)
	if err != nil || duplicate.ID != summary.ID {
		t.Fatalf("summary not idempotent: %+v %v", duplicate, err)
	}
	if _, err := p.TestcaseService.Publish(ctx, testID, session.ID, draft.Revision, summary.ID, true); !errors.Is(err, core.ErrConflict) {
		t.Fatal("queued summary published")
	}
	h.release()
	a := h.claim(summary.ID)
	if a.Author.SkillID != "acceptance-summary" || a.Author.SkillVersion != "1" || len(a.Author.AllowedTools) != 0 || len(a.Author.Messages) != 0 || a.Author.ContextRevision != 0 || a.Author.ValidationEvidence.AttemptID != v.AttemptID || a.Author.ValidationEvidence.ScriptHash != core.ScriptHash(draft.Script) || a.Author.ValidationEvidence.Stats.Expected != 1 {
		t.Fatalf("wrong summary input: %+v", a.Author)
	}
	h.upload(a, "author.json", `{"message":"bad","description":"","backgroundSummary":"b"}`)
	h.complete(a, "succeeded")
	h.release()
	failed, err := p.RunService.Run(ctx, summary.ID)
	if err != nil || failed.Status != "failed" {
		t.Fatalf("invalid summary accepted: %+v %v", failed, err)
	}
	summary, err = p.AuthorService.CreateSummary(ctx, testID, session.ID, draft.Revision, validation.ID)
	if err != nil {
		t.Fatal(err)
	}
	a = h.claim(summary.ID)
	const output = `{"message":"請確認","description":"Purpose; prerequisites; steps; assertions; limitations","backgroundSummary":"Non-secret context","name":"M7 published name"}`
	h.upload(a, "author.json", output)
	h.complete(a, "succeeded")
	h.release()
	ready, err := p.TestcaseService.EditingSession(ctx, testID, session.ID)
	if err != nil || ready.Summary == nil || !ready.Summary.ValidForCurrentDraft || len(ready.Summary.SuggestedTags) != 0 || ready.ContextRevision != 0 {
		t.Fatalf("ready summary: %+v %v", ready, err)
	}
	convo, err := p.AuthorService.Conversation(ctx, testID, session.ID)
	if err != nil || len(convo.Messages) != 0 {
		t.Fatal("summary added fake chat", err)
	}
	before, err := p.TestcaseService.Test(ctx, testID)
	if err != nil || before.Name == "M7 published name" {
		t.Fatal("summary renamed Test before confirmation")
	}
	edit, err := p.AuthorService.CreateAuthor(ctx, testID, session.ID, "補充新的目的", draft.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.TestcaseService.Publish(ctx, testID, session.ID, draft.Revision, summary.ID, true); !errors.Is(err, core.ErrConflict) {
		t.Fatal("old context summary published")
	}
	a = h.claim(edit.Run.ID)
	if a.Author.SkillID != "test-author" || a.Author.ContextRevision != 1 || !a.Gateway || author.HasBrowserTools(a.Author) || !containsHistoryTool(a.Author.AllowedTools) || a.Author.History == nil {
		t.Fatalf("wrong edit input: %+v", a.Author)
	}
	h.upload(a, "author.json", `{"message":"已理解新目的","requestValidation":false,"conversationSummary":"新目的與原檢查保持不變"}`)
	h.complete(a, "succeeded")
	h.release()
	current, err := p.TestcaseService.EditingSession(ctx, testID, session.ID)
	if err != nil || current.ContextRevision != 2 || current.ConversationSummary == nil || *current.ConversationSummary != "新目的與原檢查保持不變" || current.Draft.ValidationRunID == nil || *current.Draft.ValidationRunID != validation.ID {
		t.Fatalf("edit recap/context invalidation: %+v %v", current, err)
	}
	summary, err = p.AuthorService.CreateSummary(ctx, testID, session.ID, draft.Revision, validation.ID)
	if err != nil {
		t.Fatal(err)
	}
	a = h.claim(summary.ID)
	h.upload(a, "author.json", strings.TrimSuffix(output, "}")+`,"suggestedTags":["購物車","回歸","購物車"]}`)
	h.complete(a, "succeeded")
	h.release()
	ready, err = p.TestcaseService.EditingSession(ctx, testID, session.ID)
	if err != nil || ready == nil || ready.Summary == nil || !ready.Summary.ValidForCurrentDraft || strings.Join(ready.Summary.SuggestedTags, ",") != "購物車,回歸" {
		t.Fatalf("tag suggestions missing from qualified draft summary: %+v %v", ready, err)
	}
	manualTags := []string{"人工標籤"}
	tagged, err := p.TestcaseService.PatchTestMetadata(ctx, testID, testcase.TestMetadataPatch{MetadataRevision: before.MetadataRevision, Tags: &manualTags})
	if err != nil || tagged.ActiveEditingSession == nil || tagged.ActiveEditingSession.DraftRevision != draft.Revision {
		t.Fatalf("independent tag update changed the editing session: %+v %v", tagged, err)
	}
	if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM runs WHERE editing_session_id=$1 AND kind='validation'`, session.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("summary retry reran validation: %d %v", count, err)
	}
	published, err := p.TestcaseService.Publish(ctx, testID, session.ID, draft.Revision, summary.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if published.Description == "" || published.BackgroundSummary == "" || published.SummaryRunID == nil || *published.SummaryRunID != summary.ID ||
		strings.Join(published.SuggestedTags, ",") != "購物車,回歸" {
		t.Fatal("published summary missing")
	}
	repeated, err := p.TestcaseService.Publish(ctx, testID, session.ID, draft.Revision, summary.ID, true)
	if err != nil || repeated.ID != published.ID {
		t.Fatal("publish not idempotent", err)
	}
	h.complete(a, "succeeded") // Replay after publication cannot reconstruct a draft.
	if _, err := p.TestcaseService.Draft(ctx, testID); !errors.Is(err, core.ErrNotFound) {
		t.Fatal("publication left/recreated draft")
	}
	published = assertPublishedTestMetadataPatch(h, published, tagged.MetadataRevision)
	next, created, err := p.TestcaseService.StartEditingSession(ctx, testID)
	if err != nil || !created || next.ID == session.ID || next.Draft.Revision <= draft.Revision || next.SourceVersion == nil || next.SourceVersion.Description != published.Description {
		t.Fatalf("new session source: %+v %v", next, err)
	}
	edit, err = p.AuthorService.CreateAuthor(ctx, testID, next.ID, "換成忘記密碼流程", next.Draft.Revision)
	if err != nil {
		t.Fatal(err)
	}
	a = h.claim(edit.Run.ID)
	if a.Script != next.Draft.Script || a.Script != published.Script || a.Author.TestName != "M7 published name" ||
		a.Author.SourceVersion == nil || a.Author.SourceVersion.ID != published.ID || a.Author.SourceVersion.Description != published.Description ||
		a.Author.SourceVersion.BackgroundSummary != published.BackgroundSummary {
		t.Fatalf("missing revision baseline: %+v", a.Author)
	}
	h.upload(a, "author.json", `{"message":"兩者驗證的功能不同。","requestValidation":false,"newTestNeeded":true}`)
	h.complete(a, "succeeded")
	h.release()
	replyRun, err := p.RunService.Run(ctx, edit.Run.ID)
	if err != nil || !replyRun.AuthorRepliedOnly {
		t.Fatalf("run should indicate a conversation-only reply: %+v %v", replyRun, err)
	}
	afterRedirect, err := p.TestcaseService.EditingSession(ctx, testID, next.ID)
	if err != nil || afterRedirect.Draft.Revision != next.Draft.Revision || afterRedirect.Draft.Script != next.Draft.Script || afterRedirect.Draft.ValidationRunID != nil {
		t.Fatalf("a conversation reply changed the case: %+v %v", afterRedirect, err)
	}
	convo, err = p.AuthorService.Conversation(ctx, testID, next.ID)
	if err != nil || len(convo.Messages) != 2 || !convo.Messages[1].NewTestNeeded || convo.Messages[1].ProposedScript != nil {
		t.Fatalf("missing conversation reply: %+v %v", convo, err)
	}
	formal, err := p.RunService.CreateRun(ctx, testID)
	if err != nil || formal.VersionID == nil || *formal.VersionID != published.ID || formal.EditingSessionID != nil {
		t.Fatalf("formal snapshot: %+v %v", formal, err)
	}
	edit, err = p.AuthorService.CreateAuthor(ctx, testID, next.ID, "候選稿稍後放棄", next.Draft.Revision)
	if err != nil {
		t.Fatal(err)
	}
	// Discarding an editing period must not cancel a formal Run.
	if _, err = p.RunService.Cancel(ctx, edit.Run.ID); err != nil {
		t.Fatal(err)
	}
	if err := fixtureCorgiController(p, false).reconcile(ctx, edit.Run.ID); err != nil {
		t.Fatal(err)
	}
	done, err := p.TestcaseService.DiscardEditingSession(ctx, testID, next.ID, next.Draft.Revision)
	if err != nil || done.Status != "discarded" || done.TestDeleted {
		t.Fatalf("queued discard: %+v %v", done, err)
	}
	formalState, err := p.RunService.Run(ctx, formal.ID)
	if err != nil || formalState.Status != "queued" {
		t.Fatal("discard cancelled formal Run")
	}
	if _, err = p.RunService.Cancel(ctx, formal.ID); err != nil {
		t.Fatal(err)
	} // Explicit test cleanup of unrelated queued work.
	next, _, err = p.TestcaseService.StartEditingSession(ctx, testID)
	if err != nil {
		t.Fatal(err)
	}
	edit, err = p.AuthorService.CreateAuthor(ctx, testID, next.ID, "這個正在執行的修改要放棄", next.Draft.Revision)
	if err != nil {
		t.Fatal(err)
	}
	a = h.claim(edit.Run.ID)
	h.upload(a, "author.json", `{"message":"late","script":"must not apply","requestValidation":true,"conversationSummary":"must not replace"}`)
	closing, err := p.TestcaseService.DiscardEditingSession(ctx, testID, next.ID, next.Draft.Revision)
	if err != nil || closing.Status != "discarding" || closing.Draft == nil || !closing.ReclaimPending {
		t.Fatalf("discard did not wait for cleanup: %+v %v", closing, err)
	}
	if err = p.RunService.Complete(ctx, "m7-test", a.ID, a.AttemptID, rundomain.Result{Status: "succeeded"}); err != nil {
		t.Fatal(err)
	}
	if err = p.TestcaseService.FinalizeDiscardingSessions(ctx); err != nil {
		t.Fatal(err)
	}
	closingPtr, err := p.TestcaseService.EditingSession(ctx, testID, next.ID)
	if err != nil || closingPtr.Status != "discarding" {
		t.Fatal("terminal result released cleanup barrier", err)
	}
	if err = p.managerWork().ReleaseSlots(ctx, "m7-test", []core.ActiveAttempt{{RunID: a.ID, AttemptID: a.AttemptID}}); err != nil {
		t.Fatal(err)
	}
	if err = p.TestcaseService.FinalizeDiscardingSessions(ctx); err != nil {
		t.Fatal(err)
	}
	if err = settleFixtureResult(ctx, p, a.ID, "cancelled"); err != nil {
		t.Fatal(err)
	}
	h.release()
	restarted := (&services{DB: p.DB}).WithRun(files).WithTestcase().WithWorkspace(workspacedomain.Config{}).WithCorgi().WithPlan().WithAuthor()
	if err = restarted.TestcaseService.FinalizeDiscardingSessions(ctx); err != nil {
		t.Fatal(err)
	}
	closed, err := p.TestcaseService.EditingSession(ctx, testID, next.ID)
	if err != nil || closed.Status != "discarded" || closed.Draft != nil {
		t.Fatalf("discard not durable: %+v %v", closed, err)
	}
	newest, _, err := p.TestcaseService.StartEditingSession(ctx, testID)
	if err != nil || newest.Draft.Revision <= next.Draft.Revision {
		t.Fatal("revision reused", err)
	}
	h.complete(a, "succeeded")
	unchanged, err := p.TestcaseService.Draft(ctx, testID)
	if err != nil || unchanged.Revision != newest.Draft.Revision || unchanged.Script != newest.Draft.Script || unchanged.ValidationRunID != nil {
		t.Fatal("late result revived or changed draft", err)
	}
	if _, err = p.RunService.Artifact(ctx, a.ID, "author.json"); err != nil {
		t.Fatal("discard removed historical evidence", err)
	}
	if _, err = p.DB.ExecContext(ctx, `UPDATE test_versions SET description='overwritten' WHERE id=$1`, published.ID); err == nil {
		t.Fatal("version description mutable")
	}
}

func assertPublishedTestMetadataPatch(h m7DBHarness, published testcase.Version, beforePublish int) testcase.Version {
	h.t.Helper()
	before, err := h.p.TestcaseService.Test(h.ctx, published.TestID)
	if err != nil || strings.Join(before.Tags, ",") != "人工標籤" {
		h.t.Fatalf("AI suggestions overwrote the user's tags: %+v %v", before, err)
	}
	runs, err := h.p.RunService.Runs(h.ctx, before.ID)
	if err != nil {
		h.t.Fatal(err)
	}
	history, err := h.p.TestcaseService.Versions(h.ctx, before.ID)
	if err != nil || len(history) < 2 {
		h.t.Fatalf("published history fixture missing: %v", err)
	}
	token := core.NewID()
	handler := newFixtureAPI(h.p, h.files, nil, core.NewID(), slog.New(slog.NewTextHandler(io.Discard, nil))).
		WithAdminAccess(token, "https://whippet.test").Handler(nil)
	patch := func(query string, headers map[string]string, body any, status int) *httptest.ResponseRecorder {
		h.t.Helper()
		req := httptest.NewRequest(http.MethodPatch, "/api/tests/"+before.ID+"/metadata"+query, strings.NewReader(core.JSONText(body)))
		for key, value := range headers {
			req.Header.Set(key, value)
		}
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, req)
		if out.Code != status {
			h.t.Fatalf("metadata PATCH returned %d, want %d: %s", out.Code, status, out.Body)
		}
		return out
	}
	headers := map[string]string{"X-Whippet-Admin-Token": token}
	body := map[string]any{"metadataRevision": before.MetadataRevision, "description": "## 自訂測試說明", "backgroundSummary": "QA 維護的背景", "tags": []string{"人工標籤", "購物車"}}
	patch("", nil, body, http.StatusUnauthorized)
	patch("", map[string]string{"Authorization": "Bearer agent"}, body, http.StatusForbidden)
	patch("?workspaceId="+core.NewID(), headers, body, http.StatusNotFound)
	patch("", headers, map[string]any{"metadataRevision": before.MetadataRevision, "script": "different script"}, http.StatusBadRequest)
	patch("", headers, testcase.TestMetadataPatch{MetadataRevision: beforePublish, Tags: &[]string{"過期修改"}}, http.StatusConflict)
	out := patch("", headers, body, http.StatusOK)
	var test testcase.Test
	if json.Unmarshal(out.Body.Bytes(), &test) != nil || test.MetadataRevision != before.MetadataRevision+1 || core.StringValue(test.PublishedVersionID) != published.ID ||
		test.ActiveEditingSession != nil || test.Description != body["description"] || strings.Join(test.Tags, ",") != "人工標籤,購物車" {
		h.t.Fatalf("incorrect metadata update: %+v", test)
	}
	patch("", headers, body, http.StatusConflict)
	out = patch("", headers, testcase.TestMetadataPatch{MetadataRevision: test.MetadataRevision, Tags: &[]string{}}, http.StatusOK)
	if !strings.Contains(out.Body.String(), `"tags":[]`) {
		h.t.Fatal("clearing tags did not save an explicit empty list")
	}
	versions, err := h.p.TestcaseService.Versions(h.ctx, test.ID)
	if err != nil || len(versions) != len(history) {
		h.t.Fatalf("metadata edits created a version: %v", err)
	}
	updated := versions[0]
	if updated.ID != published.ID || updated.Revision != published.Revision || updated.Script != published.Script ||
		core.StringValue(updated.ValidationRunID) != core.StringValue(published.ValidationRunID) || core.StringValue(updated.SummaryRunID) != core.StringValue(published.SummaryRunID) ||
		updated.Description != body["description"] || updated.BackgroundSummary != body["backgroundSummary"] || versions[1].Description != history[1].Description {
		h.t.Fatalf("metadata edit changed the version or its proof: %+v", updated)
	}
	var sourceDescription, sourceBackground string
	err = h.p.DB.QueryRowContext(h.ctx, `SELECT description,background_summary FROM test_versions WHERE id=$1`, published.ID).Scan(&sourceDescription, &sourceBackground)
	if err != nil || sourceDescription != published.Description || sourceBackground != published.BackgroundSummary {
		h.t.Fatalf("metadata edit altered the original acceptance summary: %v", err)
	}
	if _, err := h.p.TestcaseService.Draft(h.ctx, test.ID); !errors.Is(err, core.ErrNotFound) {
		h.t.Fatal("metadata edit opened an editing session")
	}
	if after, err := h.p.RunService.Runs(h.ctx, test.ID); err != nil || len(after) != len(runs) {
		h.t.Fatalf("metadata edit enqueued a Run: %v", err)
	}
	return updated
}

func TestDiscardUnpublishedTest(t *testing.T) {
	p, ctx := workspaceTestDB(t)
	ctx = enableSeedAuthorGateway(t, ctx, p)

	const workspaceID = "00000000-0000-4000-8000-000000000001"
	item, err := p.TestcaseService.CreateTest(ctx, workspaceID, "Discard before publication", "")
	if err != nil {
		t.Fatal(err)
	}
	session, _, err := p.TestcaseService.StartEditingSession(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	revision := session.Draft.Revision
	if err := p.Nodes.RegisterManager(ctx, "m7-test", 1); err != nil {
		t.Fatal(err)
	}
	sent, err := p.AuthorService.CreateAuthor(ctx, item.ID, session.ID, "QA cancellation fixture", revision)
	if err != nil {
		t.Fatal(err)
	}
	h := m7DBHarness{t: t, p: p, ctx: ctx}
	assignment := h.claim(sent.Run.ID)
	closing, err := p.TestcaseService.DiscardEditingSession(ctx, item.ID, session.ID, revision)
	if err != nil || closing.Status != "discarding" || closing.TestDeleted || closing.Draft == nil {
		t.Fatalf("discard should wait for Worker release: %+v %v", closing, err)
	}
	if _, err := p.TestcaseService.Test(ctx, item.ID); err != nil {
		t.Fatalf("test disappeared before Worker release: %v", err)
	}
	h.complete(assignment, "cancelled")
	h.release()
	if err := p.TestcaseService.FinalizeDiscardingSessions(ctx); err != nil {
		t.Fatal(err)
	}
	closed, err := p.TestcaseService.DiscardEditingSession(ctx, item.ID, session.ID, revision)
	if err != nil || closed.Status != "discarded" || !closed.TestDeleted || closed.Draft != nil {
		t.Fatalf("discard replay should report the deleted Test: %+v %v", closed, err)
	}
	if _, err := p.TestcaseService.Test(ctx, item.ID); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("deleted test is still readable: %v", err)
	}
	if _, _, err := p.TestcaseService.StartEditingSession(ctx, item.ID); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("deleted test could be reopened: %v", err)
	}
	if _, err := p.AuthorService.Conversation(ctx, item.ID, session.ID); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("deleted conversation is still readable: %v", err)
	}
	items, err := p.TestcaseService.Tests(ctx, workspaceID)
	if err != nil {
		t.Fatal(err)
	}
	for _, visible := range items {
		if visible.ID == item.ID {
			t.Fatal("deleted test is still listed")
		}
	}
}
