package author

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/testcase"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

type ValidationStats struct {
	Expected   int     `json:"expected"`
	Unexpected int     `json:"unexpected"`
	Flaky      int     `json:"flaky"`
	Skipped    int     `json:"skipped"`
	Duration   float64 `json:"duration"`
}
type ValidationEvidence struct {
	RunID         string          `json:"runId"`
	AttemptID     string          `json:"attemptId"`
	DraftRevision int             `json:"draftRevision"`
	ScriptHash    string          `json:"scriptHash"`
	TimeoutMS     int             `json:"timeoutMs"`
	Status        string          `json:"status"`
	ReportsReady  bool            `json:"reportsReady"`
	Stats         ValidationStats `json:"stats"`
}

type SummaryOutput struct {
	Message           string   `json:"message"`
	Description       string   `json:"description"`
	BackgroundSummary string   `json:"backgroundSummary"`
	Name              *string  `json:"name,omitempty"`
	SuggestedTags     []string `json:"suggestedTags,omitempty"`
}

func validOutputText(s string, limit int) bool { return core.ValidOutputText(s, limit) }
func DecodeSummaryOutput(data []byte) (SummaryOutput, error) {
	var out SummaryOutput
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if len(data) > int(MaxAuthorArtifactBytes) || dec.Decode(&out) != nil || dec.Decode(new(any)) != io.EOF || ValidateUserMessage(out.Message) != nil ||
		!validOutputText(out.Description, 16384) || !validOutputText(out.BackgroundSummary, 8192) || (out.Name != nil && !validOutputText(*out.Name, 200)) {
		return out, fmt.Errorf("invalid acceptance summary")
	}
	if out.Name != nil {
		trimmed := strings.TrimSpace(*out.Name)
		out.Name = &trimmed
	}
	tags, err := testcase.CleanTestTags(out.SuggestedTags, 5)
	if err != nil {
		return out, err
	}
	out.SuggestedTags = tags
	return out, nil
}

func DecodeExternalSummaryOutput(data []byte) (SummaryOutput, error) {
	if core.StrictJSONNoDuplicates(data) != nil {
		return SummaryOutput{}, core.ErrInvalid
	}
	return DecodeSummaryOutput(data)
}

func EditingAuthorInput(s testcase.EditingSession, d testcase.DraftState, skill string, messages []core.ChatMessage) AuthorInput {
	tools := []string{}
	if skill == "test-author" {
		tools = []string{"read_draft", "read_validation_report", "update_draft"}
	}
	return AuthorInput{SkillID: skill, SkillVersion: "1", AllowedTools: tools, EditingSessionID: s.ID, ContextRevision: s.ContextRevision,
		SourceVersion: s.SourceVersion, ConversationSummary: s.ConversationSummary, ConversationID: s.ConversationID, BaseRevision: d.Revision, Messages: messages}
}

func (p *Service[R]) EnqueueAuthor(ctx context.Context, tx *sql.Tx, d testcase.DraftState, input AuthorInput, bindings ...EnqueueBinding) (R, error) {
	if err := SnapshotAuthor(&input); err != nil {
		return zero[R](), err
	}
	return p.EnqueueAuthorSnapshot(ctx, tx, d, input, bindings...)
}

func (p *Service[R]) EnqueueAuthorSnapshot(ctx context.Context, tx *sql.Tx, d testcase.DraftState, input AuthorInput, bindings ...EnqueueBinding) (R, error) {
	var workspace string
	var status workspacedomain.ArchiveStatus
	if err := lockAuthorWorkspace(ctx, tx, d.TestID).Scan(&workspace, &status); err != nil {
		return zero[R](), core.DBError(err)
	}
	if err := status.WorkError(); err != nil {
		return zero[R](), err
	}
	if err := reserveRepair(ctx, tx, d, &input); err != nil {
		return zero[R](), err
	}
	var binding EnqueueBinding
	if len(bindings) > 0 {
		binding = bindings[0]
	}
	admission, err := p.admitAuthor(ctx, tx, workspace, input.SkillID)
	if err != nil {
		return zero[R](), err
	}
	if err = SnapshotRuntime(ctx, tx, workspace, &input); err != nil {
		return zero[R](), err
	}
	id := core.NewID()
	if input.Batch != nil && binding.ChainBudget == nil {
		// Summary failures have no trusted usage receipt. Reserve one manual
		// retry up front and charge each attempt its full allocation.
		b := *input.Budget
		binding.ChainBudget = &ChainBudget{RootRunID: id, Ordinal: 1, MaxRuns: 3, Limit: b}
		if b.MaxModelRequests >= 2 && b.MaxDurationMS >= 2 {
			b.MaxModelRequests--
			b.MaxDurationMS = (b.MaxDurationMS + 1) / 2
			input.Budget = &b
		}
	}
	payload, err := json.Marshal(input)
	if err != nil {
		return zero[R](), err
	}
	if _, err = insertAuthorRun(ctx, tx, id, d.TestID, d.Revision, d.Script, d.Hash, input.Budget.MaxDurationMS, string(payload), workspacedomain.SettingsJSON(d.WorkspaceSettings), d.EditingSessionID, core.JSONText(d.WorkspaceContext), d.ScriptOrigin, binding.AuthorizationRevision, binding.ScopeProposalID); err != nil {
		return zero[R](), err
	}
	if err = SaveAuthorChainBudget(ctx, tx, id, input, binding.ChainBudget); err != nil {
		return zero[R](), err
	}
	err = p.SaveGatewayAuthor(ctx, tx, admission, id, workspace, input)
	if err != nil {
		return zero[R](), err
	}
	return p.runs.ReadRun(ctx, tx, id)
}

func (p *Service[R]) SummaryBindingMatches(s testcase.EditingSession, d testcase.DraftState, input AuthorInput, script string, settings *workspacedomain.WorkspaceSettings, contexts ...*workspacedomain.WorkspaceContext) bool {
	e := input.ValidationEvidence
	var snapshot *workspacedomain.WorkspaceContext
	if len(contexts) > 0 {
		snapshot = contexts[0]
	}
	if !workspacedomain.SameContext(d.WorkspaceContext, snapshot) || !p.plans.ModuleSummaryMatches(d, input) {
		return false
	}
	expectedHash := d.Hash
	if input.ModuleSummary != nil {
		expectedHash = input.ModuleSummary.HarnessHash
	}
	return s.Status == "active" && s.ID == d.EditingSessionID && input.SkillID == "acceptance-summary" && input.SkillVersion == "1" && len(input.AllowedTools) == 0 &&
		input.EditingSessionID == s.ID && input.ConversationID == s.ConversationID && input.ContextRevision == s.ContextRevision && input.BaseRevision == d.Revision &&
		script == d.Script && workspacedomain.SameSettings(settings, d.WorkspaceSettings) && e != nil && d.ValidationRunID != nil && e.RunID == *d.ValidationRunID &&
		core.ValidID(e.AttemptID) && e.DraftRevision == d.Revision && e.ScriptHash == expectedHash && e.TimeoutMS == d.TimeoutMS && e.Status == "succeeded" && e.ReportsReady
}

func readSummaryRun(ctx context.Context, q core.QueryDB, id string, lock bool) (summaryRun, AuthorInput, string, *workspacedomain.WorkspaceSettings, error) {
	var run summaryRun
	var input AuthorInput
	var script string
	var raw, settings, context []byte
	err := readSummaryRunInput(ctx, q, id, lock).
		Scan(&run.ID, &run.Status, &run.TestID, &script, &settings, &raw, &context, &run.ScriptOrigin)
	if err != nil {
		return run, input, script, nil, core.DBError(err)
	}
	if json.Unmarshal(raw, &input) != nil {
		return run, input, script, nil, core.ErrConflict
	}
	ws, err := workspacedomain.DecodeSettings(settings)
	if err == nil {
		run.WorkspaceContext, err = workspacedomain.DecodeContext(context)
	}
	return run, input, script, ws, err
}

func (p *Service[R]) ReadEditingSummary(ctx context.Context, q core.QueryDB, s testcase.EditingSession, d testcase.DraftState) (*testcase.EditingSummary, error) {
	if d.SummaryRunID == nil {
		return nil, nil
	}
	run, input, script, settings, err := readSummaryRun(ctx, q, *d.SummaryRunID, false)
	if err != nil {
		return nil, err
	}
	info := &testcase.EditingSummary{RunID: run.ID, Status: run.Status, Revision: input.BaseRevision, Description: d.SummaryDescription, BackgroundSummary: d.SummaryBackground, Name: d.SummaryName, SuggestedTags: d.SummarySuggestedTags}
	if input.ValidationEvidence != nil {
		info.ValidationRunID = input.ValidationEvidence.RunID
	}
	info.ValidForCurrentDraft = run.ScriptOrigin == d.ScriptOrigin && core.StringValue(run.TestID) == s.TestID && run.Status == "succeeded" && d.SummaryDescription != nil && d.SummaryBackground != nil && p.SummaryBindingMatches(s, d, input, script, settings, run.WorkspaceContext)
	return info, nil
}

func (p *Service[R]) AcceptedSummary(ctx context.Context, tx *sql.Tx, s testcase.EditingSession, d testcase.DraftState, id string, proof testcase.PublicationProof) (SummaryOutput, error) {
	var out SummaryOutput
	if d.SummaryRunID == nil || *d.SummaryRunID != id || d.SummaryDescription == nil || d.SummaryBackground == nil {
		return out, fmt.Errorf("%w: current revision needs an acceptance summary", core.ErrConflict)
	}
	run, input, script, settings, err := readSummaryRun(ctx, tx, id, true)
	if err != nil {
		return out, err
	}
	if run.ScriptOrigin != d.ScriptOrigin || core.StringValue(run.TestID) != s.TestID || run.Status != "succeeded" || !p.SummaryBindingMatches(s, d, input, script, settings, run.WorkspaceContext) || input.ValidationEvidence.AttemptID != proof.AttemptID {
		return out, fmt.Errorf("%w: acceptance summary is stale", core.ErrConflict)
	}
	return SummaryOutput{Description: *d.SummaryDescription, BackgroundSummary: *d.SummaryBackground, Name: d.SummaryName, SuggestedTags: d.SummarySuggestedTags}, nil
}

func (p *Service[R]) CreateSummary(ctx context.Context, testID, sessionID string, revision int, validationID string) (R, error) {
	tx, err := p.store.db.BeginTx(ctx, nil)
	if err != nil {
		return zero[R](), err
	}
	defer tx.Rollback()
	d, s, err := p.tests.RequireEditingDraft(ctx, tx, testID, sessionID)
	if err != nil {
		return zero[R](), err
	}
	kind, err := p.tests.SummaryTargetKind(ctx, tx, testID)
	if err != nil {
		return zero[R](), err
	}
	if err = core.CheckRevision(revision, d.Revision); err != nil {
		return zero[R](), err
	}
	if d.ValidationRunID == nil || *d.ValidationRunID != validationID {
		return zero[R](), core.ErrConflict
	}
	proof, err := p.runs.ValidationProof(ctx, tx, d)
	if err != nil {
		return zero[R](), err
	}
	if err = testcase.CheckPublication(revision, true, d, proof); err != nil {
		return zero[R](), err
	}
	if kind == "module" && !p.runs.Reclaimed(ctx, tx, proof.ID) {
		return zero[R](), core.ErrConflict
	}
	if d.SummaryRunID != nil {
		r, input, script, settings, err := readSummaryRun(ctx, tx, *d.SummaryRunID, true)
		if err != nil {
			return zero[R](), err
		}
		if r.ScriptOrigin == d.ScriptOrigin && p.SummaryBindingMatches(s, d, input, script, settings, r.WorkspaceContext) && (r.Status == "succeeded" || !core.Terminal(r.Status)) {
			return p.runs.ReadRun(ctx, tx, r.ID)
		}
	}
	var active bool
	if err = hasActiveAuthor(ctx, tx, testID).Scan(&active); err != nil {
		return zero[R](), err
	}
	if active {
		return zero[R](), core.ErrConflict
	}
	data, err := p.runs.ReadValidationResults(ctx, tx, proof.ID, proof.AttemptID)
	if err != nil {
		return zero[R](), fmt.Errorf("%w: validation JSON evidence unavailable", core.ErrConflict)
	}
	var report struct {
		Stats  *ValidationStats  `json:"stats"`
		Errors []json.RawMessage `json:"errors"`
	}
	if json.Unmarshal(data, &report) != nil || report.Stats == nil || report.Stats.Expected < 1 || report.Stats.Unexpected != 0 || report.Stats.Flaky < 0 || report.Stats.Skipped < 0 || report.Stats.Duration < 0 || report.Errors == nil || len(report.Errors) != 0 {
		return zero[R](), fmt.Errorf("%w: invalid successful validation statistics", core.ErrConflict)
	}
	rows, err := listRecentMessages(ctx, tx, s.ConversationID, 12)
	if err != nil {
		return zero[R](), err
	}
	newest := []core.ChatMessage{}
	for rows.Next() {
		var m core.ChatMessage
		if err = rows.Scan(&m.Role, &m.Content); err != nil {
			rows.Close()
			return zero[R](), err
		}
		newest = append(newest, m)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return zero[R](), err
	}
	input := EditingAuthorInput(s, d, "acceptance-summary", authorContext(newest))
	input.ValidationEvidence = &ValidationEvidence{RunID: proof.ID, AttemptID: proof.AttemptID, DraftRevision: d.Revision, ScriptHash: d.Hash, TimeoutMS: d.TimeoutMS, Status: "succeeded", ReportsReady: true, Stats: *report.Stats}
	if kind == "module" {
		input.ModuleSummary, err = p.plans.ModuleSummarySnapshot(d)
		if err != nil {
			return zero[R](), err
		}
		evidence, bundleHash, err := p.plans.BatchEvidence(ctx, tx, d)
		if err != nil || bundleHash != input.ModuleSummary.BundleHash {
			return zero[R](), core.ErrConflict
		}
		input.ValidationEvidence = &evidence
	}
	run, err := p.EnqueueAuthor(ctx, tx, d, input)
	if err != nil {
		return zero[R](), err
	}
	if err := p.tests.BindDraftSummary(ctx, tx, testID, run.AuthorRunID()); err != nil {
		return zero[R](), err
	}
	if err = tx.Commit(); err != nil {
		return zero[R](), err
	}
	return run, nil
}
