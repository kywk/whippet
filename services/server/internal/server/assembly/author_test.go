package assembly

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/server"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func TestAuthorOutputAndArtifactKindLimits(t *testing.T) {
	output, err := decodeAuthorOutput([]byte(`{"message":"請補充預期結果","requestValidation":false}`))
	if err != nil || output.Script != nil || *output.Message == "" {
		t.Fatal("author success must support a question without report or script")
	}
	for _, invalid := range []string{`{}`, `{"message":"x"}`, `{"message":null,"requestValidation":false}`,
		`{"message":"x","requestValidation":true} {}`, `{"message":"x","requestValidation":false,"error":"raw body"}`,
		`{"message":"\u0000","requestValidation":false}`} {
		if _, err := decodeAuthorOutput([]byte(invalid)); err == nil {
			t.Fatalf("invalid author output accepted: %s", invalid)
		}
	}
	for _, kind := range []string{"author", "run", "validation"} {
		for _, name := range []string{"author.json", "report.html", "results.json"} {
			expected := (kind == "author") == (name == "author.json")
			if rundomain.ArtifactAllowed(kind, name) != expected {
				t.Fatalf("cross-kind artifact access: %s %s", kind, name)
			}
		}
	}
	files, err := rundomain.NewLocalArtifacts(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := files.Save(core.NewID(), core.NewID(), "author.json", strings.NewReader(strings.Repeat("x", int(rundomain.MaxAuthorArtifactBytes)+1))); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("author artifact size cap not enforced: %v", err)
	}
}

func TestDispatchAuthorAndValidationUseDistinctKinds(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	engine := newFixtureEngine(newFlowStore(), log)
	peer := &recordPeer{}
	session := attachDispatchTest(t, engine, "manager-test", peer)
	input := &author.AuthorInput{ConversationID: core.NewID(), BaseRevision: 2, Messages: []core.ChatMessage{{Role: "user", Content: "update"}}}
	input.Validation = author.ValidationSnapshot(core.NewID(), "failed", "expected alpha list item to be visible")
	assignment := rundomain.Assignment{Run: rundomain.Run{ID: core.NewID(), Kind: "author"}, AttemptID: core.NewID(), Script: "saved script", TimeoutMS: author.AuthorTimeoutMS, Author: input}
	if err := engine.SendDispatch(session, server.DispatchFor(assignment), "dispatch"); err != nil {
		t.Fatal(err)
	}
	var payload struct {
		Kind      string              `json:"kind"`
		TimeoutMS int                 `json:"timeoutMs"`
		Author    *author.AuthorInput `json:"author"`
	}
	if err := json.Unmarshal(peer.messages[0].Payload, &payload); err != nil || payload.Kind != "author" || payload.TimeoutMS != author.AuthorTimeoutMS || payload.Author == nil || payload.Author.BaseRevision != 2 || payload.Author.Validation == nil || payload.Author.Validation.RunID != input.Validation.RunID {
		t.Fatalf("invalid author dispatch: %+v %v", payload, err)
	}
	assignment.Kind, assignment.Author, assignment.AttemptID = "validation", nil, core.NewID()
	if err := engine.SendDispatch(session, server.DispatchFor(assignment), "dispatch"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(peer.messages[1].Payload), `"author"`) || !strings.Contains(string(peer.messages[1].Payload), `"kind":"run"`) {
		t.Fatal("validation must retain M2 run dispatch without author data")
	}
}

func TestAuthorValidationSnapshotIsBoundedAndOptional(t *testing.T) {
	fullError := strings.Repeat("錯", 4001)
	snapshot := author.ValidationSnapshot(core.NewID(), "failed", fullError)
	if utf8.RuneCountInString(snapshot.Error) != 4000 || snapshot.Status != "failed" || utf8.RuneCountInString(fullError) != 4001 {
		t.Fatal("validation error must be a fixed 4000-character snapshot")
	}
	input := author.AuthorInput{ConversationID: core.NewID(), BaseRevision: 2, Messages: []core.ChatMessage{{Role: "user", Content: "fix this"}}, Validation: snapshot, SkillID: "test-author"}
	if err := author.SnapshotAuthor(&input); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	assignment := rundomain.Assignment{Run: rundomain.Run{Kind: "author"}}
	if err := rundomain.DecodeAssignmentAuthor(&assignment, string(data)); err != nil || assignment.Author.Validation == nil || assignment.Author.Validation.Error != snapshot.Error {
		t.Fatalf("persisted author snapshot lost validation context: %v", err)
	}
	input.Validation = nil
	legacy, err := json.Marshal(input)
	if err != nil || strings.Contains(string(legacy), `"validation"`) {
		t.Fatal("validation must remain optional for old payloads")
	}
	assignment.Author = nil
	if err := rundomain.DecodeAssignmentAuthor(&assignment, string(legacy)); err != nil || assignment.Author.Validation != nil {
		t.Fatal("old author snapshots must decode without validation context")
	}
}

type conversationHTTPStore struct{ fixtureAuthor }

func (conversationHTTPStore) Conversation(_ context.Context, testID, sessionID string) (author.Conversation, error) {
	revision := 2
	base, proposed := "original script", "generated script"
	return author.Conversation{ID: core.NewID(), TestID: testID, Messages: []workspacedomain.Message{{ID: core.NewID(), Role: "assistant", Content: "updated", BaseRevision: &revision, AppliedRevision: &revision, BaseScript: &base, ProposedScript: &proposed}}}, nil
}

func (conversationHTTPStore) LatestMessage(context.Context, string, string) (*author.MessageReceipt, error) {
	return nil, nil
}
func (conversationHTTPStore) MessageStatus(context.Context, string, bool) (author.MessageReceipt, error) {
	return author.MessageReceipt{}, core.ErrNotFound
}
func (conversationHTTPStore) AcceptMessage(_ context.Context, key string, in author.MessageInput) (author.MessageReceipt, error) {
	if in.Revision != 2 {
		return author.MessageReceipt{}, core.ErrConflict
	}
	return author.MessageReceipt{RequestID: key, State: "accepted", Sequence: 1}, nil
}

func TestConversationHTTPAndStoredDiffFields(t *testing.T) {
	store := conversationHTTPStore{}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler := newFixtureAPI(store, nil, newFixtureEngine(store, log), "token", log).WithAdminAccess(fixtureAdminKey, "").Handler(nil)
	id := core.NewID()
	r := httptest.NewRequest("GET", "/api/tests/"+id+"/conversation", nil)
	r.Header.Set("X-Whippet-Admin-Token", fixtureAdminKey)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"baseScript":"original script"`) || !strings.Contains(w.Body.String(), `"proposedScript":"generated script"`) {
		t.Fatal("reopened conversation must expose original and applied proposal for diff", w.Body.String())
	}
	for _, tc := range []struct {
		body   string
		status int
	}{
		{`{"editingSessionId":"00000000-0000-4000-8000-000000000001","content":"修改測試","revision":2}`, 202},
		{`{"editingSessionId":"00000000-0000-4000-8000-000000000001","content":"修改測試","revision":1}`, 409},
		{`{"content":"  ","revision":2}`, 400},
		{`{"content":"修改測試","revision":0}`, 400},
	} {
		r := httptest.NewRequest("POST", "/api/tests/"+id+"/messages", strings.NewReader(tc.body))
		r.Header.Set("X-Whippet-Admin-Token", fixtureAdminKey)
		r.Header.Set("Idempotency-Key", core.NewID())
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Fatalf("message expected %d, got %d %s", tc.status, w.Code, w.Body)
		}
	}
}
