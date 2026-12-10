package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf16"

	"github.com/whippet/whippet/services/server/internal/core"
)

const (
	customReportSchemaVersion     = core.CustomReportSchemaVersion
	customReportHTML              = "custom-report.html"
	customReportIndex             = "custom-report.json"
	maxCustomReportItems          = 64
	maxCustomReportIndexBytes     = 1 << 20
	maxCustomReportCandidateBytes = 1000 << 10
)

var errCustomReportNotConfigured = errors.New("custom report is not configured for this version")
var customReportID = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)

type RunOptions struct {
	VersionID    string `json:"versionId"`
	CustomReport *bool  `json:"customReport"`
}

type customReportSettings struct {
	SchemaVersion int                `json:"schemaVersion"`
	Items         []customReportItem `json:"items"`
}

type customReportItem struct {
	ID          string `json:"id"`
	StepID      string `json:"stepId"`
	Timing      string `json:"timing"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Capture     string `json:"capture,omitempty"`
	Target      string `json:"target,omitempty"`
	Highlight   string `json:"highlight,omitempty"`
}

func readRunOptions(w http.ResponseWriter, r *http.Request) (RunOptions, error) {
	var options RunOptions
	if r.Body == nil || r.Body == http.NoBody {
		return options, nil
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, managementBodyLimit))
	if err != nil {
		return options, ErrInvalid
	}
	if len(bytes.TrimSpace(raw)) > 0 && decodeManagementJSON(raw, &options) != nil {
		return options, ErrInvalid
	}
	return options, nil
}

func decodeCustomReport(raw []byte) (*customReportSettings, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var settings customReportSettings
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&settings) != nil || decoder.Decode(new(any)) != io.EOF ||
		settings.SchemaVersion != customReportSchemaVersion || settings.Items == nil || len(settings.Items) > maxCustomReportItems {
		return nil, fmt.Errorf("%w: invalid custom report settings", ErrInvalid)
	}
	seen := make(map[string]bool, len(settings.Items))
	for _, item := range settings.Items {
		if !customReportID.MatchString(item.ID) || !customReportID.MatchString(item.StepID) || seen[item.ID] ||
			strings.TrimSpace(item.Title) == "" || !customReportTextFits(item.Title, 256) || !customReportTextFits(item.Description, 2048) ||
			!customReportTextFits(item.Target, 1024) || !customReportTextFits(item.Highlight, 1024) ||
			(item.Timing != "before" && item.Timing != "after") {
			return nil, fmt.Errorf("%w: invalid custom report item", ErrInvalid)
		}
		seen[item.ID] = true
		switch item.Capture {
		case "":
			if item.Target != "" || item.Highlight != "" {
				return nil, fmt.Errorf("%w: custom report locator requires capture", ErrInvalid)
			}
		case "page":
		case "element":
			if strings.TrimSpace(item.Target) == "" {
				return nil, fmt.Errorf("%w: custom report element capture requires a target", ErrInvalid)
			}
		default:
			return nil, fmt.Errorf("%w: invalid custom report capture", ErrInvalid)
		}
	}
	return &settings, nil
}

func customReportTextFits(value string, limit int) bool {
	// Use the same UTF-16 units as the Worker's JavaScript input parser.
	return len(utf16.Encode([]rune(value))) <= limit
}

type customReportIndexMetadata struct {
	complete bool
	pngs     []string
}

func decodeCustomReportIndex(raw []byte, runID, attemptID string) (*customReportIndexMetadata, error) {
	var index struct {
		SchemaVersion int    `json:"schemaVersion"`
		RunID         string `json:"runId"`
		AttemptID     string `json:"attemptId"`
		Status        string `json:"status"`
		Items         []struct {
			Status   string `json:"status"`
			Artifact string `json:"artifact"`
		} `json:"items"`
	}
	if json.Unmarshal(raw, &index) != nil || index.SchemaVersion != customReportSchemaVersion ||
		(index.RunID != "" && index.RunID != runID) || (index.AttemptID != "" && index.AttemptID != attemptID) ||
		(index.Status != "complete" && index.Status != "partial") || index.Items == nil || len(index.Items) > maxCustomReportItems {
		return nil, fmt.Errorf("%w: invalid custom report index", ErrInvalid)
	}
	metadata := &customReportIndexMetadata{complete: index.Status == "complete"}
	for _, item := range index.Items {
		switch item.Status {
		case "complete":
		case "partial", "missing", "not_run":
			metadata.complete = false
		default:
			return nil, fmt.Errorf("%w: invalid custom report item status", ErrInvalid)
		}
		if item.Artifact != "" {
			if !isScreenshotArtifact(item.Artifact) {
				return nil, fmt.Errorf("%w: invalid custom report screenshot reference", ErrInvalid)
			}
			metadata.pngs = append(metadata.pngs, item.Artifact)
		}
	}
	return metadata, nil
}

func customReportArtifactKind(name string) string {
	switch name {
	case customReportHTML:
		return "custom-report"
	case customReportIndex:
		return "custom-report-index"
	default:
		return ""
	}
}

func runArtifactAllowed(kind, name string, customReportEnabled bool) bool {
	if customReportArtifactKind(name) != "" {
		return customReportEnabled && (kind == "run" || kind == "validation")
	}
	return artifactAllowed(kind, name)
}

func (r *Run) setCustomReportStatus(hasHTML bool, indexStatus string) {
	if !r.CustomReportEnabled {
		return
	}
	if hasHTML {
		r.CustomReportURL = "/api/runs/" + r.ID + "/artifacts/" + customReportHTML
	}
	switch {
	case hasHTML && indexStatus == "complete":
		r.CustomReportStatus = "ready"
	case !Terminal(r.Status):
		r.CustomReportStatus = "pending"
	case hasHTML || indexStatus != "":
		r.CustomReportStatus = "partial"
	default:
		r.CustomReportStatus = "unavailable"
	}
}
