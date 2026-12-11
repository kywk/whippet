package assembly

import (
	"testing"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

func TestM9HistoryToolRouting(t *testing.T) {
	a := rundomain.Assignment{Run: rundomain.Run{Kind: "author"}, Author: &author.AuthorInput{AllowedTools: []string{"read_conversation_history", "record_conversation_memory"}}}
	if !offlineAuthorAllowed(a) || author.HasBrowserTools(a.Author) || !author.WorkspaceAuthorToolsValid(a.Author.AllowedTools) {
		t.Fatal("history-only task acquired browser requirements")
	}
	summary := author.EditingAuthorInput(testcase.EditingSession{}, testcase.DraftState{}, "acceptance-summary", []core.ChatMessage{})
	if summary.History != nil || len(summary.AllowedTools) != 0 {
		t.Fatal("summary acquired history tools")
	}
}
