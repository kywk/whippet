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

var errCustomReport = errors.New("invalid customReport dispatch")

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
