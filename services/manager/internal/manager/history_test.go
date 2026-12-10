package manager

import (
	"bytes"
	"context"
	"encoding/json"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func historyFixture(t *testing.T) (record, historyRequest, historyPage) {
	t.Helper()
	d := m8Dispatch(t)
	d.Author.History = &HistoryPin{MaxSequence: "9007199254740993"}
	*d.Author.AllowedTools = []string{"read_conversation_history"}
	r := record{ScriptOrigin: "manual", RunID: newID(), AttemptID: newID(), Kind: "author", Author: d.Author, WorkspaceID: d.WorkspaceID, TestID: d.TestID, WorkspaceContext: d.WorkspaceContext}
	q := historyRequest{Kind: "history_request", RequestID: newID(), AttemptID: r.AttemptID}
	p := historyPage{WorkspaceID: r.WorkspaceID, TestID: nil, RunID: r.RunID, AttemptID: r.AttemptID, ConversationID: r.Author.ConversationID, MaxSequence: r.Author.History.MaxSequence, Items: []historyItem{{Sequence: "9007199254740992", Role: "user", Content: "較早決策", OffsetBytes: 0, HasMoreContent: false}}}
	return r, q, p
}
func TestM9HistoryFragmentBoundsAndStrictMetadata(t *testing.T) {
	r, q, page := historyFixture(t)
	check := func(p historyPage, q historyRequest) error {
		raw, _ := json.Marshal(p)
		_, err := validHistoryPage(raw, r, q)
		return err
	}
	page.Items[0].Content = "繁體"
	page.Items[0].HasMoreContent = true
	cursor := "9007199254740992:6"
	page.NextCursor = &cursor
	if err := check(page, q); err != nil {
		t.Fatal(err)
	}
	q.Cursor = &cursor
	page.Items[0].OffsetBytes = 6
	page.Items[0].HasMoreContent = false
	page.NextCursor = nil
	if err := check(page, q); err != nil {
		t.Fatal(err)
	}
	page.Items[0].OffsetBytes = 3
	if check(page, q) == nil {
		t.Fatal("wrong byte continuation accepted")
	}
	q.Cursor = nil
	page.Items[0].OffsetBytes = 0
	page.Items[0].Content = strings.Repeat("測", 2731)
	if check(page, q) == nil {
		t.Fatal("byte limit ignored")
	}
	_, _, page = historyFixture(t)
	page.WorkspaceID = r.WorkspaceID
	page.RunID = r.RunID
	page.AttemptID = r.AttemptID
	page.ConversationID = r.Author.ConversationID
	raw, _ := json.Marshal(page)
	raw = bytes.Replace(raw, []byte(`"offsetBytes":0`), []byte(`"offsetBytes":null`), 1)
	if _, err := validHistoryPage(raw, r, q); err == nil {
		t.Fatal("null offset accepted")
	}
	d := m8Dispatch(t)
	d.Author.History = &HistoryPin{MaxSequence: "42"}
	*d.Author.AllowedTools = []string{"read_conversation_history"}
	if err := validDispatch(d); err != nil {
		t.Fatal(err)
	}
	*d.Author.SkillID = "acceptance-summary"
	if validDispatch(d) == nil {
		t.Fatal("summary gained history")
	}
	d = m8Dispatch(t)
	*d.Author.AllowedTools = []string{"read_conversation_history"}
	if validDispatch(d) == nil {
		t.Fatal("history without fixed cutoff")
	}
	if !authorProgressPattern.MatchString("author:tool:1:read_conversation_history:succeeded") {
		t.Fatal("safe progress missing")
	}
}

type splitWriter struct{ data bytes.Buffer }

func (w *splitWriter) Write(p []byte) (int, error) {
	for _, b := range p {
		w.data.WriteByte(b)
		runtime.Gosched()
	}
	return len(p), nil
}
func TestM9AttemptStdinWritesWholeCredentialAndHistoryFrames(t *testing.T) {
	sink := &splitWriter{}
	input := attemptInputWriter{ctx: context.Background(), input: sink}
	var wg sync.WaitGroup
	for _, kind := range []string{"credential_response", "history_response"} {
		wg.Add(1)
		go func(kind string) {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				raw, _ := json.Marshal(map[string]any{"kind": kind, "padding": strings.Repeat("合成", 30)})
				if _, err := input.Write(append(raw, '\n')); err != nil {
					t.Error(err)
				}
			}
		}(kind)
	}
	wg.Wait()
	lines := strings.Split(strings.TrimSpace(sink.data.String()), "\n")
	if len(lines) != 40 {
		t.Fatal("frames interleaved")
	}
	for _, line := range lines {
		if !json.Valid([]byte(line)) {
			t.Fatal("invalid atomic frame")
		}
	}
	input.close()
	if _, err := input.Write([]byte("late\n")); err == nil {
		t.Fatal("closed writer accepted reply")
	}
}
