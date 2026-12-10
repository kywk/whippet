package server

import (
	"testing"
)

func TestM9HistoryToolRouting(t *testing.T) {
	a := Assignment{Run: Run{Kind: "author"}, Author: &AuthorInput{AllowedTools: []string{"read_conversation_history", "record_conversation_memory"}}}
	if !offlineAuthorAllowed(a) || hasBrowserTools(a.Author) || !workspaceAuthorToolsValid(a.Author.AllowedTools) {
		t.Fatal("history-only task acquired browser requirements")
	}
	summary := editingAuthorInput(EditingSession{}, draftState{}, "acceptance-summary", []ChatMessage{})
	if summary.History != nil || len(summary.AllowedTools) != 0 {
		t.Fatal("summary acquired history tools")
	}
}
