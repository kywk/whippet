//go:build integration

package assembly

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
)

func TestEditingConversationPagesHTTP(t *testing.T) {
	p, ctx := workspaceTestDB(t)
	ctx = enableSeedAuthorGateway(t, ctx, p)

	const testID = "10000000-0000-4000-8000-000000000001"
	const otherTestID = "10000000-0000-4000-8000-000000000002"
	session, _, err := p.TestcaseService.StartEditingSession(ctx, testID)
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := p.TestcaseService.StartEditingSession(ctx, otherTestID)
	if err != nil {
		t.Fatal(err)
	}
	baseScript := strings.Repeat("// 合成測試固定腳本\n", 1300)
	base, err := p.TestcaseService.SaveDraft(ctx, testID, session.ID, session.Draft.Revision, baseScript)
	if err != nil {
		t.Fatal(err)
	}
	resultScript := baseScript + "// 已套用\n"
	applied, err := p.TestcaseService.SaveDraft(ctx, testID, session.ID, base.Revision, resultScript)
	if err != nil {
		t.Fatal(err)
	}
	proposed := baseScript + "// 待採用\n"
	var candidateID, appliedID, userID string
	for turn := 1; turn <= 100; turn++ {
		userID = core.NewID()
		gapID := core.NewID()
		if _, err := p.DB.ExecContext(ctx, `INSERT INTO messages(id,conversation_id,role,content)
 VALUES($1,$2,'user',$3),($4,$5,'user','其他對話不應出現在此')`, userID, session.ConversationID, fmt.Sprintf("需求 %03d", turn), gapID, other.ConversationID); err != nil {
			t.Fatal(err)
		}
		if turn == 100 {
			appliedID = core.NewID()
			if _, err := p.DB.ExecContext(ctx, `INSERT INTO messages(id,conversation_id,role,content,base_revision,applied_revision)
 VALUES($1,$2,'assistant',$3,$4,$5)`, appliedID, session.ConversationID, strings.Repeat("完整回覆🧪\n", 400), base.Revision, applied.Revision); err != nil {
				t.Fatal(err)
			}
		} else {
			candidateID = core.NewID()
			if _, err := p.DB.ExecContext(ctx, `INSERT INTO messages(id,conversation_id,role,content,base_revision,proposed_script)
 VALUES($1,$2,'assistant',$3,$4,$5)`, candidateID, session.ConversationID, fmt.Sprintf("回覆 %03d", turn), base.Revision, proposed); err != nil {
				t.Fatal(err)
			}
		}
	}

	const token = "synthetic-conversation-page-admin"
	handler := newFixtureAPI(p, nil, nil, "unused-manager-token", slog.Default()).WithAdminAccess(token, "").Handler(http.NotFoundHandler())
	legacyURL := "/api/tests/" + testID + "/conversation?editingSessionId=" + session.ID
	pageURL := legacyURL + "&view=page"
	scriptURL := legacyURL + "&view=script&messageId="
	get := func(path string, status int) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(http.MethodGet, path, nil)
		if status != http.StatusUnauthorized {
			request.Header.Set("X-Whippet-Admin-Token", token)
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, request)
		if res.Code != status {
			t.Fatalf("GET %s returned %d, want %d: %.200s", path, res.Code, status, res.Body.String())
		}
		return res
	}
	readPage := func(res *httptest.ResponseRecorder) author.ConversationPage {
		t.Helper()
		var page author.ConversationPage
		if err := json.Unmarshal(res.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		if res.Header().Get("Cache-Control") != "no-store" || page.ID != session.ConversationID || page.TestID != testID || page.EditingSessionID != session.ID ||
			page.Messages == nil || len(page.Messages) > conversationPageSize || bytes.Contains(res.Body.Bytes(), []byte(`"baseScript"`)) ||
			bytes.Contains(res.Body.Bytes(), []byte(`"proposedScript"`)) {
			t.Fatal("page exposed scripts, crossed scope or exceeded its bound")
		}
		return page
	}
	legacy := get(legacyURL, http.StatusOK)
	var previous author.Conversation
	if err := json.Unmarshal(legacy.Body.Bytes(), &previous); err != nil || len(previous.Messages) != 200 ||
		core.StringValue(previous.Messages[1].BaseScript) != baseScript || core.StringValue(previous.Messages[1].ProposedScript) != proposed {
		t.Fatalf("legacy API changed: %v", err)
	}
	firstResponse := get(pageURL, http.StatusOK)
	first := readPage(firstResponse)
	if len(first.Messages) != 40 || first.NextCursor == nil || *first.NextCursor != first.Messages[0].Sequence ||
		first.Messages[0].Content != "需求 081" || first.Messages[39].Content != strings.Repeat("完整回覆🧪\n", 400) ||
		!first.Messages[37].HasProposedScript || first.Messages[39].HasProposedScript {
		t.Fatal("recent page lost order, content, cursor or candidate state")
	}
	previousIndex := len(previous.Messages)
	for page := first; ; page = readPage(get(pageURL+"&before="+*page.NextCursor, http.StatusOK)) {
		previousIndex -= len(page.Messages)
		for i, item := range page.Messages {
			if item.ID != previous.Messages[previousIndex+i].ID || item.Content != previous.Messages[previousIndex+i].Content {
				t.Fatal("history page skipped, duplicated or changed a message")
			}
		}
		if page.NextCursor == nil {
			break
		}
	}
	if previousIndex != 0 {
		t.Fatal("history pages did not reach the first message")
	}
	deltaURL := pageURL + "&after=" + first.Messages[39].Sequence
	empty := get(deltaURL, http.StatusOK)
	if next := readPage(empty); len(next.Messages) != 0 || next.NextCursor != nil || next.ActiveRunID != nil {
		t.Fatal("an unchanged delta should be empty")
	}
	if legacy.Body.Len() < 100*firstResponse.Body.Len() || firstResponse.Body.Len() < 10*empty.Body.Len() {
		t.Fatal("paged and unchanged responses did not reduce the 100-round payload")
	}
	measure := func(path string) time.Duration {
		samples := make([]time.Duration, 20)
		for i := range samples {
			start := time.Now()
			get(path, http.StatusOK)
			samples[i] = time.Since(start)
		}
		slices.Sort(samples)
		return samples[18]
	}
	t.Logf("100 rounds, 20 warm requests each: legacy=%d bytes p95=%s latest=%d bytes p95=%s unchanged=%d bytes p95=%s",
		legacy.Body.Len(), measure(legacyURL), firstResponse.Body.Len(), measure(pageURL), empty.Body.Len(), measure(deltaURL))

	for id, expected := range map[string]string{candidateID: proposed, appliedID: resultScript} {
		var detail author.ConversationScript
		res := get(scriptURL+id, http.StatusOK)
		if err := json.Unmarshal(res.Body.Bytes(), &detail); err != nil || detail.MessageID != id ||
			detail.ConversationID != session.ConversationID || core.StringValue(detail.BaseScript) != baseScript || core.StringValue(detail.ResultScript) != expected {
			t.Fatalf("detail did not return the fixed snapshots: %v", err)
		}
	}
	get(scriptURL+userID, http.StatusNotFound)
	get(strings.Replace(scriptURL, session.ID, other.ID, 1)+candidateID, http.StatusNotFound)
	get(pageURL+"&workspaceId="+core.NewID(), http.StatusNotFound)
	get(pageURL, http.StatusUnauthorized)
	for _, query := range []string{"&after=-1", "&before=0", "&after=9223372036854775808", "&after=0&before=1"} {
		get(pageURL+query, http.StatusBadRequest)
	}
	for i := 0; i <= conversationPageSize; i++ {
		historyInsert(t, p, ctx, session.ConversationID, fmt.Sprintf("增量 %02d", i))
	}
	delta := readPage(get(deltaURL, http.StatusOK))
	if len(delta.Messages) != 40 || delta.NextCursor == nil || delta.Messages[0].Content != "增量 00" || delta.Messages[39].Content != "增量 39" {
		t.Fatal("delta did not advance from the newest known sequence")
	}
	submission, err := p.AuthorService.CreateAuthor(ctx, testID, session.ID, "最新完整需求", applied.Revision)
	if err != nil {
		t.Fatal(err)
	}
	delta = readPage(get(pageURL+"&after="+*delta.NextCursor, http.StatusOK))
	if len(delta.Messages) != 2 || delta.NextCursor != nil || delta.Messages[0].Content != "增量 40" ||
		delta.Messages[1].Content != "最新完整需求" || core.StringValue(delta.ActiveRunID) != submission.Run.ID {
		t.Fatal("delta did not include the active run and all remaining messages")
	}
}
