package manager

import (
	"bytes"
	"encoding/json"
	"errors"
)

const customReportSchemaVersion = 1
const workerCustomReportLabel = "org.whippet.worker.custom-report"
const customReportHTML = "custom-report.html"
const customReportIndex = "custom-report.json"
const maxCustomReportIndexBytes = 1 << 20
const maxCustomReportRevision = 9007199254740991

var errCustomReport = errors.New("invalid customReport dispatch")

type authorCustomReport struct {
	DraftRevision     int64           `json:"draftRevision"`
	StateRevision     int64           `json:"stateRevision"`
	ValidationReady   bool            `json:"validationReady"`
	BehaviorConfirmed bool            `json:"behaviorConfirmed"`
	Decision          string          `json:"decision"`
	Candidate         json.RawMessage `json:"candidate,omitempty"`
	LatestPreviewID   *string         `json:"latestPreviewId,omitempty"`
	PreviewRequestID  *string         `json:"previewRequestId,omitempty"`
}

func (s *authorCustomReport) UnmarshalJSON(raw []byte) error {
	fields, unique := uniqueBudgetFields(raw)
	if !unique {
		return errCustomReport
	}
	for _, required := range []string{"draftRevision", "stateRevision", "validationReady", "behaviorConfirmed", "decision"} {
		if fields[required] == nil {
			return errCustomReport
		}
	}
	for name, value := range fields {
		switch name {
		case "draftRevision", "stateRevision", "validationReady", "behaviorConfirmed", "decision", "candidate", "latestPreviewId", "previewRequestId":
			if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
				return errCustomReport
			}
		default:
			return errCustomReport
		}
	}
	type wire authorCustomReport
	if json.Unmarshal(raw, (*wire)(s)) != nil || !s.valid() {
		return errCustomReport
	}
	return nil
}

func (s *authorCustomReport) valid() bool {
	return s.DraftRevision >= 1 && s.DraftRevision <= maxCustomReportRevision &&
		s.StateRevision >= 0 && s.StateRevision <= maxCustomReportRevision &&
		(s.Decision == "undecided" || s.Decision == "configure" || s.Decision == "skip") &&
		(s.LatestPreviewID == nil || uuidPattern.MatchString(*s.LatestPreviewID)) &&
		(s.PreviewRequestID == nil || uuidPattern.MatchString(*s.PreviewRequestID)) &&
		(len(s.Candidate) == 0 || validCustomReport(s.Candidate) && validateJSONObjectStrings(s.Candidate, func(string) error { return nil }) == nil)
}

func (s *authorCustomReport) validCandidate(registry *toolRegistry) bool {
	if len(s.Candidate) == 0 {
		return true
	}
	for _, tool := range registry.Tools {
		if tool.Name == "propose_custom_report" && tool.Side == "server" {
			args, err := json.Marshal(struct {
				StateRevision int64           `json:"stateRevision"`
				Settings      json.RawMessage `json:"settings"`
			}{s.StateRevision, s.Candidate})
			return err == nil && validToolArguments(tool, args)
		}
	}
	return false
}

func validCustomReport(raw json.RawMessage) bool {
	fields, ok := uniqueBudgetFields(raw)
	var version int
	items := bytes.TrimSpace(fields["items"])
	return ok && len(fields) == 2 && json.Unmarshal(fields["schemaVersion"], &version) == nil &&
		version == customReportSchemaVersion && len(items) > 0 && items[0] == '['
}

func isCustomReportArtifact(name string) bool {
	return name == customReportHTML || name == customReportIndex
}

// The Worker republishes redacted report text before writing its final manifest.
// A credential-using attempt stopped before that point may have older snapshots.
func finalizedCustomReport(taskDir string) bool {
	var manifest struct {
		CustomReport struct {
			Status string `json:"status"`
		} `json:"customReport"`
	}
	return readOutput(taskDir, "result.json", &manifest) == nil &&
		(manifest.CustomReport.Status == "complete" || manifest.CustomReport.Status == "partial")
}
