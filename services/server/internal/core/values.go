package core

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

func NewID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(fmt.Errorf("generate UUID: %w", err))
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func ValidID(id string) bool {
	if len(id) != 36 || id[8] != '-' || id[13] != '-' || id[18] != '-' || id[23] != '-' {
		return false
	}
	raw := id[:8] + id[9:13] + id[14:18] + id[19:23] + id[24:]
	_, err := hex.DecodeString(raw)
	return err == nil
}

type ModuleABI struct {
	Slug       string `json:"slug"`
	ExportName string `json:"exportName"`
}

func StringPointer(value string) *string { return &value }
func StringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type SourceVersion struct {
	ID                string `json:"id"`
	Description       string `json:"description"`
	BackgroundSummary string `json:"backgroundSummary"`
}

func Terminal(status string) bool {
	switch status {
	case "succeeded", "failed", "cancelled", "timed_out", "interrupted":
		return true
	}
	return false
}

type ActiveAttempt struct {
	RunID     string `json:"runId"`
	AttemptID string `json:"attemptId"`
}

type Event struct {
	EventID string `json:"eventId"`
	Kind    string `json:"kind"`
	Message string `json:"message,omitempty"`
}

type Envelope struct {
	ProtocolVersion int             `json:"protocolVersion"`
	MessageID       string          `json:"messageId"`
	Type            string          `json:"type"`
	ManagerID       string          `json:"managerId"`
	RunID           string          `json:"runId,omitempty"`
	AttemptID       string          `json:"attemptId,omitempty"`
	Payload         json.RawMessage `json:"payload"`
}

func NewEnvelope(kind, managerID, runID, attemptID string, payload any) Envelope {
	data, _ := json.Marshal(payload)
	return Envelope{1, NewID(), kind, managerID, runID, attemptID, data}
}

type ManagerHello struct {
	Capacity                  int             `json:"capacity"`
	AuthorIntent              bool            `json:"authorIntent"`
	ManagedBrowser            bool            `json:"managedBrowser"`
	ManagedAuthor             bool            `json:"managedAuthor"`
	CustomReportSchemaVersion int             `json:"customReportSchemaVersion"`
	Admin                     json.RawMessage `json:"admin"`
}

// CustomReportSchemaVersion is advertised by Manager hello and used by report snapshots.
const CustomReportSchemaVersion = 1

const ArchiveProgressEventID = "server:workspace_archiving"

const BrowserLoginAccountTool = "browser_login_account"
