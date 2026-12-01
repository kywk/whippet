package manager

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"
)

var authorToolNames = []string{"read_draft", "read_validation_report", "update_draft", "browser_navigate", "browser_snapshot", "browser_click", "browser_fill", "browser_login", "request_validation", "read_conversation_history"}

func testAuthor(a *AuthorTask) bool {
	return a != nil && a.SkillID != nil && *a.SkillID == "test-author"
}

func summaryAuthor(a *AuthorTask) bool {
	return a != nil && a.SkillID != nil && *a.SkillID == "acceptance-summary"
}

func workspaceAuthor(a *AuthorTask) bool {
	return a != nil && a.SkillID != nil && *a.SkillID == "workspace-author"
}

type authorValidationMode uint8

const (
	executionAuthorValidation authorValidationMode = iota
	terminalJournalAuthorValidation
)

func validAuthorMetadata(a *AuthorTask, script *string) error {
	return validAuthorMetadataForMode(a, script, executionAuthorValidation)
}

// Only loadRecords may select historical validation after proving complete/reclaimed/result.
func validAuthorMetadataForMode(a *AuthorTask, script *string, mode authorValidationMode) error {
	if a == nil {
		return errors.New("missing author snapshot")
	}
	if len(a.WorkspaceProposal) > 0 {
		if _, err := parseWorkspaceProposalSnapshot(a.WorkspaceProposal); err != nil || !workspaceAuthor(a) {
			return errWorkspaceSnapshot
		}
	}
	if !validModuleSummary(a, script) {
		return errCapability
	}
	if !validAuthorBatch(a) {
		return errCapability
	}
	platformScript := ""
	if script != nil {
		platformScript = *script
	}
	if !validPlatformForMode(a.Platform, a, platformScript, mode) {
		return errCapability
	}
	registry, err := validCapabilitySnapshotForMode(a, mode)
	if err != nil {
		return err
	}
	if s := a.CustomReport; s != nil && (registry == nil || !testAuthor(a) || s.DraftRevision != a.BaseRevision || !s.valid() || !s.validCandidate(registry)) {
		return errCustomReport
	}
	if a.CompanyAgent != nil && (registry == nil || !a.CompanyAgent.valid()) {
		return errCapability
	}
	modern := a.SkillID != nil || a.SkillVersion != nil || a.AllowedTools != nil || a.EditingSessionID != nil || a.ContextRevision != nil || len(a.SourceVersion) > 0 || len(a.ConversationSummary) > 0 || a.ValidationEvidence != nil
	if !modern {
		return nil
	}
	if a.History != nil {
		if _, ok := historySequence(a.History.MaxSequence); !ok || !historyAuthor(a) {
			return errors.New("invalid history pin")
		}
	}
	if a.AllowedTools != nil {
		for _, tool := range *a.AllowedTools {
			if tool == "read_conversation_history" && a.History == nil {
				return errors.New("missing history pin")
			}
		}
	}
	invalid := errors.New("invalid M7 author snapshot")
	if a.SkillID == nil || (*a.SkillID != "test-author" && *a.SkillID != "acceptance-summary" && !workspaceAuthor(a) && !moduleAuthor(a) && !plannerAuthor(a)) || a.SkillVersion == nil || *a.SkillVersion != "1" || a.AllowedTools == nil ||
		(!workspaceAuthor(a) && (a.EditingSessionID == nil || !uuidPattern.MatchString(*a.EditingSessionID))) || a.ContextRevision == nil || *a.ContextRevision < 0 || *a.ContextRevision > 9007199254740991 || a.BaseRevision < 1 || len(a.SourceVersion) == 0 || len(a.ConversationSummary) == 0 {
		return invalid
	}
	var source *struct {
		ID                string  `json:"id"`
		Description       *string `json:"description"`
		BackgroundSummary *string `json:"backgroundSummary"`
	}
	d := json.NewDecoder(bytes.NewReader(a.SourceVersion))
	d.DisallowUnknownFields()
	if d.Decode(&source) != nil {
		return invalid
	}
	if source != nil && (!uuidPattern.MatchString(source.ID) || source.Description != nil && !boundedAuthorText(*source.Description, 16384, false) || source.BackgroundSummary != nil && !boundedAuthorText(*source.BackgroundSummary, 8192, false)) {
		return invalid
	}
	if source != nil {
		var fields map[string]json.RawMessage
		if json.Unmarshal(a.SourceVersion, &fields) != nil || len(fields) != 3 {
			return invalid
		}
	}
	if workspaceAuthor(a) && (a.EditingSessionID != nil || source != nil || a.Validation != nil || a.ValidationEvidence != nil || script != nil && *script != "") {
		return invalid
	}
	if workspaceAuthor(a) {
		for _, tool := range *a.AllowedTools {
			if !strings.HasPrefix(tool, "browser_") && tool != "read_conversation_history" && !(registry != nil && (tool == "read_skill_reference" || tool == "record_conversation_memory")) {
				return invalid
			}
		}
	}
	var conversation *string
	if json.Unmarshal(a.ConversationSummary, &conversation) != nil || conversation != nil && !boundedAuthorText(*conversation, 8192, false) {
		return invalid
	}
	seen := map[string]bool{}
	for _, name := range *a.AllowedTools {
		known := false
		for _, allowed := range authorToolNames {
			known = known || name == allowed
		}
		if registry != nil {
			// Only runtime-implemented capabilities can be advertised.
			known = known || name == "read_skill_reference" || name == "record_conversation_memory" || name == "read_author_snapshot" || name == "browser_login_account" || platformTool(name)
			registered := false
			for _, tool := range registry.Tools {
				registered = registered || tool.Name == name
			}
			known = known && registered
		}
		if name == "record_conversation_memory" && (registry == nil || a.History == nil || !historyAuthor(a) || !hasAllowedTool(a, "read_conversation_history")) {
			return invalid
		}
		if !known || seen[name] || !allowedPlatformTool(a, name) {
			return invalid
		}
		seen[name] = true
	}
	if summaryAuthor(a) {
		e := a.ValidationEvidence
		if len(*a.AllowedTools) != 0 || e == nil || !uuidPattern.MatchString(e.RunID) || !uuidPattern.MatchString(e.AttemptID) || e.DraftRevision != a.BaseRevision ||
			e.Status != "succeeded" || !e.ReportsReady || e.TimeoutMS < 1 || e.TimeoutMS > 3600000 || len(e.ScriptHash) != 64 || strings.IndexFunc(e.ScriptHash, func(r rune) bool { return !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') }) >= 0 ||
			e.Stats.Expected < 1 || e.Stats.Unexpected != 0 || e.Stats.Flaky < 0 || e.Stats.Skipped < 0 || e.Stats.Duration < 0 || math.IsNaN(e.Stats.Duration) || math.IsInf(e.Stats.Duration, 0) {
			return invalid
		}
		if script != nil && (strings.TrimSpace(*script) == "" || len(a.ModuleSummary) == 0 && e.ScriptHash != fmt.Sprintf("%x", sha256.Sum256([]byte(*script)))) {
			return invalid
		}
	} else if a.ValidationEvidence != nil {
		return invalid
	}
	return nil
}

func boundedAuthorText(value string, limit int, nonempty bool) bool {
	return utf8.ValidString(value) && len(value) <= limit && !strings.ContainsRune(value, '\x00') && (!nonempty || strings.TrimSpace(value) != "")
}

func validPlaywrightSpec(script string) bool {
	trimmed := strings.TrimSpace(script)
	if trimmed == "" {
		return false
	}
	hasImport := strings.Contains(trimmed, "@playwright/test") || strings.Contains(trimmed, "whippet/login")
	hasTestBlock := strings.Contains(trimmed, "test(") || strings.Contains(trimmed, "test (") || strings.Contains(trimmed, "test.describe(")
	return hasImport && hasTestBlock
}

func hasAllowedTool(a *AuthorTask, name string) bool {
	if a == nil || a.AllowedTools == nil {
		return true
	}
	for _, tool := range *a.AllowedTools {
		if tool == name {
			return true
		}
	}
	return false
}

func validAuthorArtifact(taskDir string, a *AuthorTask, context json.RawMessage) bool {
	var raw json.RawMessage
	if readOutput(taskDir, "author.json", &raw, a) != nil {
		return false
	}
	if !utf8.Valid(raw) {
		return false
	}
	if moduleAuthor(a) || plannerAuthor(a) {
		return validPlatformArtifact(raw, a)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if workspaceAuthor(a) {
		fields, ok := uniqueBudgetFields(raw)
		if !ok {
			return false
		}
		for key := range fields {
			if key != "message" && key != "proposal" && key != "conversationSummary" {
				return false
			}
		}
		var out struct {
			Message             *string         `json:"message"`
			Proposal            json.RawMessage `json:"proposal,omitempty"`
			ConversationSummary *string         `json:"conversationSummary,omitempty"`
		}
		if decoder.Decode(&out) != nil || out.Message == nil || !boundedAuthorText(*out.Message, 128000, true) || utf8.RuneCountInString(*out.Message) > 32000 ||
			out.ConversationSummary != nil && !boundedAuthorText(*out.ConversationSummary, 8192, false) {
			return false
		}
		// Explicit null is not a valid optional string/config in author output.
		if bytes.Equal(fields["conversationSummary"], []byte("null")) {
			return false
		}
		if len(out.Proposal) == 0 {
			return true
		}
		snapshot, err := parseWorkspaceContext(context, "")
		if err != nil || snapshot == nil {
			return false
		}
		if len(a.WorkspaceProposal) > 0 {
			return validWorkspaceProposalOutput(out.Proposal, a.WorkspaceProposal, snapshot)
		}
		roles := map[string]bool{}
		for _, role := range snapshot.RoleRefs {
			roles[role.RoleID] = true
		}
		return validWorkspaceConfig(out.Proposal, roles) == nil
	}
	if summaryAuthor(a) {
		var out struct {
			Message           *string  `json:"message"`
			Description       *string  `json:"description"`
			BackgroundSummary *string  `json:"backgroundSummary"`
			Name              *string  `json:"name,omitempty"`
			SuggestedTags     []string `json:"suggestedTags,omitempty"`
		}
		return decoder.Decode(&out) == nil && out.Message != nil && boundedAuthorText(*out.Message, 128000, true) && utf8.RuneCountInString(*out.Message) <= 32000 &&
			out.Description != nil && boundedAuthorText(*out.Description, 16384, true) && out.BackgroundSummary != nil && boundedAuthorText(*out.BackgroundSummary, 8192, true) &&
			(out.Name == nil || boundedAuthorText(*out.Name, 200, true)) && validSuggestedTags(out.SuggestedTags)
	}
	var out struct {
		Partial             json.RawMessage `json:"partial,omitempty"`
		Message             *string         `json:"message"`
		Script              *string         `json:"script,omitempty"`
		RequestValidation   *bool           `json:"requestValidation"`
		ConversationSummary *string         `json:"conversationSummary,omitempty"`
	}
	if decoder.Decode(&out) != nil || out.Message == nil || !boundedAuthorText(*out.Message, 128000, true) || utf8.RuneCountInString(*out.Message) > 32000 || out.RequestValidation == nil ||
		(out.Script != nil && !boundedAuthorText(*out.Script, maxScriptBytes, false)) || (out.ConversationSummary != nil && !boundedAuthorText(*out.ConversationSummary, 8192, false)) {
		return false
	}
	if len(out.Partial) > 0 && !validPartialArtifact(raw, out.Partial, a, out.Script, *out.RequestValidation) {
		return false
	}
	if out.Script != nil && !hasAllowedTool(a, "update_draft") {
		return false
	}
	if out.RequestValidation != nil && *out.RequestValidation && !hasAllowedTool(a, "request_validation") {
		return false
	}
	if len(context) > 0 && a != nil && a.SkillID != nil && *a.SkillID == "test-author" && out.Script != nil && !validPlaywrightSpec(*out.Script) {
		return false
	}
	return true
}

func validSuggestedTags(tags []string) bool {
	if len(tags) > 5 {
		return false
	}
	for _, tag := range tags {
		if tag == "" || utf8.RuneCountInString(tag) > 32 || strings.HasPrefix(tag, "#") || strings.ContainsAny(tag, ",，") ||
			strings.ContainsFunc(tag, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || r == '\uFEFF' }) {
			return false
		}
	}
	return true
}
