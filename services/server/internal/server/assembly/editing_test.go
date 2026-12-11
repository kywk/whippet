package assembly

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/testcase"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func TestM7SummaryOutputAndEditRecapLimits(t *testing.T) {
	valid := `{"message":"請確認報告","description":"目的、前置條件、步驟與檢查","backgroundSummary":"非機密背景","name":" 新名稱 "}`
	if out, err := author.DecodeSummaryOutput([]byte(valid)); err != nil || out.Name == nil || *out.Name != "新名稱" {
		t.Fatalf("valid summary: %+v %v", out, err)
	}
	for _, body := range []string{
		`{"message":"ok","description":"d","backgroundSummary":"b","script":"danger"}`,
		`{"message":"ok","description":"d","backgroundSummary":"b","requestValidation":true}`,
		`{"message":"ok","description":"","backgroundSummary":"b"}`,
		`{"message":"ok","description":"d"}`,
		`{"message":"ok","description":"d","backgroundSummary":"b","name":""}`,
		`{"message":"ok","description":"d","backgroundSummary":"` + strings.Repeat("b", 8193) + `"}`,
		valid + ` {}`,
	} {
		if _, err := author.DecodeSummaryOutput([]byte(body)); err == nil {
			t.Fatal("invalid summary output accepted")
		}
	}
	if _, err := decodeAuthorOutput([]byte(`{"message":"完成","requestValidation":false,"conversationSummary":"` + strings.Repeat("a", 8192) + `"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := decodeAuthorOutput([]byte(`{"message":"完成","requestValidation":false,"conversationSummary":"` + strings.Repeat("a", 8193) + `"}`)); err == nil {
		t.Fatal("oversize conversation recap accepted")
	}
}

func TestM7SummaryBindingRejectsOldContextSessionAndSettings(t *testing.T) {
	authoring := (&services{}).WithPlan().WithAuthor().AuthorService
	validationID := core.NewID()
	s := testcase.EditingSession{ID: core.NewID(), TestID: core.NewID(), Status: "active", ConversationID: core.NewID(), ContextRevision: 2}
	settings := &workspacedomain.WorkspaceSettings{Revision: 1, Sites: []workspacedomain.WorkspaceSite{}, TimeoutMS: 60000}
	d := testcase.DraftState{Draft: testcase.Draft{TestID: s.TestID, EditingSessionID: s.ID, Revision: 4, Script: "fixed script", WorkspaceSettings: settings, ValidationRunID: &validationID}, TimeoutMS: 60000}
	d.Hash = core.ScriptHash(d.Script)
	input := author.EditingAuthorInput(s, d, "acceptance-summary", []core.ChatMessage{})
	input.ValidationEvidence = &author.ValidationEvidence{RunID: validationID, AttemptID: core.NewID(), DraftRevision: 4, ScriptHash: d.Hash, TimeoutMS: 60000, Status: "succeeded", ReportsReady: true, Stats: author.ValidationStats{Expected: 1}}
	if !authoring.SummaryBindingMatches(s, d, input, d.Script, settings) {
		t.Fatal("valid summary binding rejected")
	}
	cases := []struct {
		name   string
		change func(*testcase.EditingSession, *author.AuthorInput, *workspacedomain.WorkspaceSettings)
	}{
		{"closing", func(s *testcase.EditingSession, _ *author.AuthorInput, _ *workspacedomain.WorkspaceSettings) {
			s.Status = "discarding"
		}},
		{"other_session", func(_ *testcase.EditingSession, a *author.AuthorInput, _ *workspacedomain.WorkspaceSettings) {
			a.EditingSessionID = core.NewID()
		}},
		{"other_conversation", func(_ *testcase.EditingSession, a *author.AuthorInput, _ *workspacedomain.WorkspaceSettings) {
			a.ConversationID = core.NewID()
		}},
		{"old_context", func(s *testcase.EditingSession, _ *author.AuthorInput, _ *workspacedomain.WorkspaceSettings) {
			s.ContextRevision++
		}},
		{"old_revision", func(_ *testcase.EditingSession, a *author.AuthorInput, _ *workspacedomain.WorkspaceSettings) {
			a.BaseRevision--
		}},
		{"wrong_validation", func(_ *testcase.EditingSession, a *author.AuthorInput, _ *workspacedomain.WorkspaceSettings) {
			a.ValidationEvidence.RunID = core.NewID()
		}},
		{"missing_attempt", func(_ *testcase.EditingSession, a *author.AuthorInput, _ *workspacedomain.WorkspaceSettings) {
			a.ValidationEvidence.AttemptID = ""
		}},
		{"wrong_hash", func(_ *testcase.EditingSession, a *author.AuthorInput, _ *workspacedomain.WorkspaceSettings) {
			a.ValidationEvidence.ScriptHash = "other"
		}},
		{"wrong_timeout", func(_ *testcase.EditingSession, a *author.AuthorInput, _ *workspacedomain.WorkspaceSettings) {
			a.ValidationEvidence.TimeoutMS++
		}},
		{"not_ready", func(_ *testcase.EditingSession, a *author.AuthorInput, _ *workspacedomain.WorkspaceSettings) {
			a.ValidationEvidence.ReportsReady = false
		}},
		{"wrong_settings", func(_ *testcase.EditingSession, _ *author.AuthorInput, w *workspacedomain.WorkspaceSettings) {
			w.DefaultTestURL = "https://other.test/"
		}},
		{"wrong_skill", func(_ *testcase.EditingSession, a *author.AuthorInput, _ *workspacedomain.WorkspaceSettings) {
			a.SkillID = "test-author"
		}},
		{"wrong_skill_version", func(_ *testcase.EditingSession, a *author.AuthorInput, _ *workspacedomain.WorkspaceSettings) {
			a.SkillVersion = "2"
		}},
		{"write_tool", func(_ *testcase.EditingSession, a *author.AuthorInput, _ *workspacedomain.WorkspaceSettings) {
			a.AllowedTools = []string{"update_draft"}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			session, a, w := s, input, *settings
			e := *input.ValidationEvidence
			a.ValidationEvidence = &e
			tc.change(&session, &a, &w)
			if authoring.SummaryBindingMatches(session, d, a, d.Script, &w) {
				t.Fatal("stale or unauthorized summary accepted")
			}
		})
	}
	data, err := json.Marshal(input)
	if err != nil || strings.Contains(string(data), `"mode"`) || !strings.Contains(string(data), `"skillId":"acceptance-summary"`) || !strings.Contains(string(data), `"skillVersion":"1"`) || !strings.Contains(string(data), `"messages":[]`) || !strings.Contains(string(data), `"allowedTools":[]`) {
		t.Fatalf("wrong M7 wire shape: %s %v", data, err)
	}
}

type m7DiscardSweepStore struct {
	*flowStore
	calls int
}

func (s *m7DiscardSweepStore) FinalizeDiscardingSessions(context.Context) error {
	s.calls++
	return nil
}

func TestM7DiscardFinalizesWithoutConnectedManager(t *testing.T) {
	store := &m7DiscardSweepStore{flowStore: newFlowStore()}
	engine := newFixtureEngine(store, nil)
	if err := engine.Tick(context.Background()); err != nil || store.calls != 1 {
		t.Fatalf("offline discard sweep skipped: calls=%d err=%v", store.calls, err)
	}
}
