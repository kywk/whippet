//go:build integration

package assembly

import (
	"testing"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/notice"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
)

// A reply that the Server extends stores the code of the added sentence, and
// every conversation view returns it. Free text and older rows have none.
func TestPostgresRepliesStoreNotices(t *testing.T) {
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
	session, _, err := p.TestcaseService.StartEditingSession(ctx, testID)
	if err != nil {
		t.Fatal(err)
	}
	edit, err := p.AuthorService.CreateAuthor(ctx, testID, session.ID, "調整標題驗證", session.Draft.Revision)
	if err != nil {
		t.Fatal(err)
	}
	a := h.claim(edit.Run.ID)
	if _, err = p.DB.ExecContext(ctx, `UPDATE editing_sessions SET context_revision=context_revision+1 WHERE id=$1`, session.ID); err != nil {
		t.Fatal(err)
	}
	h.upload(a, "author.json", `{"message":"已調整標題驗證。","requestValidation":false}`)
	h.complete(a, "succeeded")

	const content = "已調整標題驗證。\n\n編輯背景已變更，建議未自動套用或驗證；請先檢視差異。"
	convo, err := p.AuthorService.Conversation(ctx, testID, session.ID)
	if err != nil || len(convo.Messages) != 2 {
		t.Fatalf("%+v %v", convo, err)
	}
	page, err := p.AuthorService.ConversationPage(ctx, testID, session.ID, author.ConversationPageQuery{})
	if err != nil || len(page.Messages) != 2 {
		t.Fatalf("%+v %v", page, err)
	}
	if convo.Messages[0].Notices != nil || page.Messages[0].Notices != nil {
		t.Fatal("a person's message carries a notice")
	}
	for _, reply := range []struct {
		content string
		notices notice.List
	}{{convo.Messages[1].Content, convo.Messages[1].Notices}, {page.Messages[1].Content, page.Messages[1].Notices}} {
		if reply.content != content || len(reply.notices) != 1 || reply.notices[0].Code != notice.ContextChanged || reply.notices[0].Message != "編輯背景已變更，建議未自動套用或驗證；請先檢視差異。" {
			t.Fatalf("%+v", reply)
		}
	}
	// A row written before the column existed.
	if _, err = p.DB.ExecContext(ctx, `UPDATE messages SET notices=NULL WHERE conversation_id=$1`, session.ConversationID); err != nil {
		t.Fatal(err)
	}
	if convo, err = p.AuthorService.Conversation(ctx, testID, session.ID); err != nil || convo.Messages[1].Content != content || convo.Messages[1].Notices != nil {
		t.Fatalf("%+v %v", convo, err)
	}
}
