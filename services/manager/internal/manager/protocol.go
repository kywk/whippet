package manager

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

const maxScriptBytes = 2 << 20
const maxArtifactBytes = 64 << 20

var uuidPattern = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

type Envelope struct {
	ProtocolVersion int             `json:"protocolVersion"`
	MessageID       string          `json:"messageId"`
	Type            string          `json:"type"`
	ManagerID       string          `json:"managerId"`
	RunID           string          `json:"runId,omitempty"`
	AttemptID       string          `json:"attemptId,omitempty"`
	Payload         json.RawMessage `json:"payload"`
	teamOnly        bool
}

func (e *Envelope) UnmarshalJSON(raw []byte) error {
	type wire Envelope
	if err := json.Unmarshal(raw, (*wire)(e)); err != nil {
		return err
	}
	if e.Type == supervisorProbeFrame || e.Type == supervisorCancelFrame || e.Type == teamWorkerStartFrame || e.Type == teamWorkerStopFrame {
		if !utf8.Valid(raw) || !exactAdminFields(raw, "protocolVersion", "messageId", "type", "managerId", "payload") {
			return errProvision
		}
	}
	return nil
}

type Dispatch struct {
	Gateway           bool             `json:"agentGateway,omitempty"`
	Team              *teamAssignment  `json:"team,omitempty"`
	LoginVerification json.RawMessage  `json:"loginVerification,omitempty"`
	Retest            json.RawMessage  `json:"retest,omitempty"`
	CustomReport      json.RawMessage  `json:"customReport,omitempty"`
	Files             []RunFile        `json:"files,omitempty"`
	ModuleABI         *ModuleABI       `json:"moduleAbi,omitempty"`
	ScriptOrigin      string           `json:"scriptOrigin,omitempty"`
	Kind              string           `json:"kind"`
	Script            string           `json:"script"`
	TimeoutMS         int64            `json:"timeoutMs"`
	Author            *AuthorTask      `json:"author,omitempty"`
	ModelCredential   *modelCredential `json:"modelCredential,omitempty"`
	WorkspaceSettings json.RawMessage  `json:"workspaceSettings,omitempty"`
	WorkspaceID       string           `json:"workspaceId,omitempty"`
	TestID            json.RawMessage  `json:"testId,omitempty"`
	VersionID         string           `json:"versionId,omitempty"`
	Revision          *int64           `json:"revision,omitempty"`
	WorkspaceContext  json.RawMessage  `json:"workspaceContext,omitempty"`
}

func (d *Dispatch) UnmarshalJSON(data []byte) error {
	type fields Dispatch
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if len(data) > maxWorkerInputBytes || !utf8.Valid(data) {
		return errBundle
	}
	if err := decoder.Decode((*fields)(d)); err != nil {
		return err
	}
	var keys map[string]json.RawMessage
	if json.Unmarshal(data, &keys) != nil {
		return errBundle
	}
	if d.Kind == workspaceLoginVerificationKind {
		keys, unique := uniqueBudgetFields(data)
		if !unique {
			return errWorkspaceSnapshot
		}
		for _, field := range []string{"kind", "script", "scriptOrigin", "timeoutMs", "workspaceId", "testId", "workspaceContext", "loginVerification"} {
			if keys[field] == nil {
				return errWorkspaceSnapshot
			}
		}
		delete(keys, "workspaceSettings")
		if len(keys) != 8 || !bytes.Equal(keys["script"], []byte(`""`)) {
			return errWorkspaceSnapshot
		}
	} else if len(d.LoginVerification) > 0 {
		return errWorkspaceSnapshot
	}
	if raw, exists := keys["team"]; exists {
		if _, unique := uniqueBudgetFields(data); !unique || !exactAdminFields(raw, "supervisorId", "workerId", "workspaceId", "assignmentVersion") ||
			d.Team == nil || !d.Team.validWorkspace(d.WorkspaceID) {
			return errTeamWorker
		}
		d.Team.SupervisorID, d.Team.WorkerID, d.Team.WorkspaceID = strings.ToLower(d.Team.SupervisorID), strings.ToLower(d.Team.WorkerID), strings.ToLower(d.Team.WorkspaceID)
	}
	if _, exists := keys["modelCredential"]; exists || d.ModelCredential != nil {
		if _, unique := uniqueBudgetFields(data); !unique || !exists || d.ModelCredential == nil {
			return errModelKey
		}
	}
	if len(d.CustomReport) != 0 {
		if _, unique := uniqueBudgetFields(data); !unique || keys["customReport"] == nil {
			return errCustomReport
		}
	}
	if _, present := keys["revision"]; present != (d.Revision != nil) {
		return errCustomReport
	}
	if raw, ok := keys["files"]; ok {
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return errBundle
		}
		if _, hasScript := keys["script"]; hasScript {
			found := false
			for _, file := range d.Files {
				if file.Path == "tests/test.spec.ts" {
					found = true
					if d.Script != file.Content {
						return errBundle
					}
				}
			}
			if !found {
				return errBundle
			}
		}
	}
	return normalizeBundle(d)
}

type AuthorMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

func (m *AuthorMessage) UnmarshalJSON(data []byte) error {
	type fields AuthorMessage
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode((*fields)(m)); err != nil {
		return err
	}
	if !exactWorkspaceObject(data, "role", "content") {
		return fmt.Errorf("invalid author message fields")
	}
	var raw map[string]json.RawMessage
	json.Unmarshal(data, &raw)
	if bytes.Equal(raw["content"], []byte("null")) {
		return fmt.Errorf("invalid author message content")
	}
	return nil
}

type AuthorTask struct {
	CompanyAgent        *companyAuthorSettings    `json:"companyAgent,omitempty"`
	SkillFiles          skillFileSet              `json:"skillFiles,omitempty"`
	ModuleSummary       json.RawMessage           `json:"moduleSummary,omitempty"`
	Batch               json.RawMessage           `json:"batch,omitempty"`
	Platform            json.RawMessage           `json:"platform,omitempty"`
	Skills              json.RawMessage           `json:"skills,omitempty"`
	Budget              json.RawMessage           `json:"budget,omitempty"`
	Model               json.RawMessage           `json:"model,omitempty"`
	Runtime             json.RawMessage           `json:"runtime,omitempty"`
	ToolRegistryVersion *string                   `json:"toolRegistryVersion,omitempty"`
	ToolRegistrySHA256  *string                   `json:"toolRegistrySha256,omitempty"`
	ConversationID      string                    `json:"conversationId"`
	BaseRevision        int64                     `json:"baseRevision"`
	Messages            []AuthorMessage           `json:"messages"`
	Validation          *AuthorValidation         `json:"validation,omitempty"`
	SkillID             *string                   `json:"skillId,omitempty"`
	SkillVersion        *string                   `json:"skillVersion,omitempty"`
	AllowedTools        *[]string                 `json:"allowedTools,omitempty"`
	EditingSessionID    *string                   `json:"editingSessionId,omitempty"`
	ContextRevision     *int64                    `json:"contextRevision,omitempty"`
	TestName            *string                   `json:"testName,omitempty"`
	SourceVersion       json.RawMessage           `json:"sourceVersion,omitempty"`
	ConversationSummary json.RawMessage           `json:"conversationSummary,omitempty"`
	WorkspaceProposal   json.RawMessage           `json:"workspaceProposal,omitempty"`
	CustomReport        *authorCustomReport       `json:"customReport,omitempty"`
	ValidationEvidence  *AuthorValidationEvidence `json:"validationEvidence,omitempty"`
	History             *HistoryPin               `json:"history,omitempty"`
}

func (a *AuthorTask) UnmarshalJSON(data []byte) error {
	if _, ok := uniqueBudgetFields(data); !ok {
		return fmt.Errorf("invalid author fields")
	}
	type fields AuthorTask
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode((*fields)(a)); err != nil {
		return err
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err != nil {
		return err
	}
	count := 0
	for _, name := range []string{"skills", "budget", "model", "toolRegistryVersion", "toolRegistrySha256"} {
		if value, exists := keys[name]; exists {
			count++
			if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
				return fmt.Errorf("null capability snapshot")
			}
		}
	}
	if (count != 0 || a.SkillFiles != nil) && count != 5 {
		return fmt.Errorf("incomplete capability snapshot")
	}
	if value, exists := keys["companyAgent"]; exists {
		var fields map[string]*string
		if count != 5 || !exactWorkspaceObject(value, "id", "harness", "domainInstructions") ||
			json.Unmarshal(value, &fields) != nil || fields["id"] == nil || fields["harness"] == nil || fields["domainInstructions"] == nil {
			return errCapability
		}
	}
	if value, exists := keys["runtime"]; exists && (count != 5 || !validRuntimeSnapshot(value)) {
		return fmt.Errorf("invalid runtime snapshot")
	}
	if _, exists := keys["testName"]; exists && (a.TestName == nil || a.SkillID == nil || *a.SkillID != "test-author" || !boundedAuthorText(*a.TestName, 200, true)) {
		return fmt.Errorf("invalid test name")
	}
	if len(a.WorkspaceProposal) > 0 && (keys["workspaceProposal"] == nil || !workspaceAuthor(a)) {
		return errWorkspaceSnapshot
	}
	if value, exists := keys["customReport"]; exists || a.CustomReport != nil {
		if value == nil || a.CustomReport == nil || count != 5 || !testAuthor(a) || a.CustomReport.DraftRevision != a.BaseRevision {
			return errCustomReport
		}
	}
	for _, name := range []string{"skillId", "skillVersion", "allowedTools", "editingSessionId", "contextRevision", "sourceVersion", "conversationSummary", "validationEvidence", "history"} {
		if _, exists := keys[name]; exists && (a.SkillID == nil || a.SkillVersion == nil) {
			return fmt.Errorf("incomplete author skill pin")
		}
	}
	if value, exists := keys["history"]; exists {
		if a.History == nil || !exactWorkspaceObject(value, "maxSequence") {
			return fmt.Errorf("invalid history pin")
		}
	}
	if workspaceAuthor(a) && !bytes.Equal(bytes.TrimSpace(keys["editingSessionId"]), []byte("null")) {
		return fmt.Errorf("workspace author requires null editingSessionId")
	}
	if workspaceAuthor(a) {
		if _, exists := keys["validationEvidence"]; exists {
			return fmt.Errorf("workspace interview has no validation evidence")
		}
	}
	return nil
}

func (a AuthorTask) MarshalJSON() ([]byte, error) {
	type fields AuthorTask
	if workspaceAuthor(&a) {
		return json.Marshal(struct {
			fields
			EditingSessionID *string `json:"editingSessionId"`
		}{fields(a), a.EditingSessionID})
	}
	return json.Marshal(fields(a))
}

type AuthorValidationEvidence struct {
	RunID         string `json:"runId"`
	AttemptID     string `json:"attemptId"`
	DraftRevision int64  `json:"draftRevision"`
	ScriptHash    string `json:"scriptHash"`
	TimeoutMS     int64  `json:"timeoutMs"`
	Status        string `json:"status"`
	ReportsReady  bool   `json:"reportsReady"`
	Stats         struct {
		Expected   int64   `json:"expected"`
		Unexpected int64   `json:"unexpected"`
		Flaky      int64   `json:"flaky"`
		Skipped    int64   `json:"skipped"`
		Duration   float64 `json:"duration"`
	} `json:"stats"`
}

func (e *AuthorValidationEvidence) UnmarshalJSON(data []byte) error {
	type fields AuthorValidationEvidence
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode((*fields)(e)); err != nil {
		return err
	}
	var object map[string]json.RawMessage
	var stats map[string]json.RawMessage
	if json.Unmarshal(data, &object) != nil || len(object) != 8 || json.Unmarshal(object["stats"], &stats) != nil || len(stats) != 5 {
		return fmt.Errorf("invalid validation evidence fields")
	}
	return nil
}

type AuthorValidation struct {
	RunID  string `json:"runId"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

type WorkerInput struct {
	Gateway           bool             `json:"agentGateway,omitempty"`
	LoginVerification json.RawMessage  `json:"loginVerification,omitempty"`
	Retest            json.RawMessage  `json:"retest,omitempty"`
	CustomReport      json.RawMessage  `json:"customReport,omitempty"`
	Files             []RunFile        `json:"files,omitempty"`
	ModuleABI         *ModuleABI       `json:"moduleAbi,omitempty"`
	ScriptOrigin      string           `json:"scriptOrigin,omitempty"`
	RunID             string           `json:"runId"`
	AttemptID         string           `json:"attemptId"`
	Script            string           `json:"script"`
	TimeoutMS         int64            `json:"timeoutMs"`
	Kind              string           `json:"kind,omitempty"`
	Author            *AuthorTask      `json:"author,omitempty"`
	ModelCredential   *modelCredential `json:"modelCredential,omitempty"`
	WorkspaceSettings json.RawMessage  `json:"workspaceSettings,omitempty"`
	WorkspaceID       string           `json:"workspaceId,omitempty"`
	TestID            json.RawMessage  `json:"testId,omitempty"`
	VersionID         string           `json:"versionId,omitempty"`
	Revision          *int64           `json:"revision,omitempty"`
	WorkspaceContext  json.RawMessage  `json:"workspaceContext,omitempty"`
}

type Result struct {
	LoginVerification json.RawMessage `json:"loginVerification,omitempty"`
	Retest            json.RawMessage `json:"retest,omitempty"`
	TargetOrigin      string          `json:"targetOrigin,omitempty"`
	Assertion         string          `json:"assertion,omitempty"`
	Status            string          `json:"status"`
	Error             string          `json:"error,omitempty"`
}

func (r Result) valid() bool {
	return len(r.LoginVerification) == 0 && len(r.Retest) <= 16<<10 && (r.Status == "succeeded" || r.Status == "failed" || r.Status == "timed_out" || r.Status == "cancelled")
}

func newID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err) // Without OS entropy, generating protocol IDs is unsafe.
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func message(managerID, kind, runID, attemptID string, payload any) Envelope {
	data, err := json.Marshal(payload)
	if err != nil {
		panic(err) // Payloads are internal structs/maps containing JSON primitives.
	}
	return Envelope{ProtocolVersion: 1, MessageID: newID(), Type: kind, ManagerID: managerID, RunID: runID, AttemptID: attemptID, Payload: data}
}
