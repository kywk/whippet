package run

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode/utf16"

	"github.com/whippet/whippet/services/server/internal/core"
)

const (
	customReportSchemaVersion     = core.CustomReportSchemaVersion
	CustomReportHTML              = "custom-report.html"
	CustomReportIndex             = "custom-report.json"
	maxCustomReportItems          = 64
	MaxCustomReportIndexBytes     = 1 << 20
	MaxCustomReportCandidateBytes = 1000 << 10
)

var ErrCustomReportNotConfigured = errors.New("custom report is not configured for this version")
var customReportID = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)

type CustomReportSettings struct {
	SchemaVersion int                `json:"schemaVersion"`
	Items         []CustomReportItem `json:"items"`
}

type CustomReportItem struct {
	ID          string `json:"id"`
	StepID      string `json:"stepId"`
	Timing      string `json:"timing"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Capture     string `json:"capture,omitempty"`
	Target      string `json:"target,omitempty"`
	Highlight   string `json:"highlight,omitempty"`
}

func DecodeCustomReport(raw []byte) (*CustomReportSettings, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var settings CustomReportSettings
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&settings) != nil || decoder.Decode(new(any)) != io.EOF ||
		settings.SchemaVersion != customReportSchemaVersion || settings.Items == nil || len(settings.Items) > maxCustomReportItems {
		return nil, fmt.Errorf("%w: invalid custom report settings", core.ErrInvalid)
	}
	seen := make(map[string]bool, len(settings.Items))
	for _, item := range settings.Items {
		if !customReportID.MatchString(item.ID) || !customReportID.MatchString(item.StepID) || seen[item.ID] ||
			strings.TrimSpace(item.Title) == "" || !CustomReportTextFits(item.Title, 256) || !CustomReportTextFits(item.Description, 2048) ||
			!CustomReportTextFits(item.Target, 1024) || !CustomReportTextFits(item.Highlight, 1024) ||
			(item.Timing != "before" && item.Timing != "after") {
			return nil, fmt.Errorf("%w: invalid custom report item", core.ErrInvalid)
		}
		seen[item.ID] = true
		switch item.Capture {
		case "":
			if item.Target != "" || item.Highlight != "" {
				return nil, fmt.Errorf("%w: custom report locator requires capture", core.ErrInvalid)
			}
		case "page":
		case "element":
			if strings.TrimSpace(item.Target) == "" {
				return nil, fmt.Errorf("%w: custom report element capture requires a target", core.ErrInvalid)
			}
		default:
			return nil, fmt.Errorf("%w: invalid custom report capture", core.ErrInvalid)
		}
	}
	return &settings, nil
}

func CustomReportTextFits(value string, limit int) bool {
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
		return nil, fmt.Errorf("%w: invalid custom report index", core.ErrInvalid)
	}
	metadata := &customReportIndexMetadata{complete: index.Status == "complete"}
	for _, item := range index.Items {
		switch item.Status {
		case "complete":
		case "partial", "missing", "not_run":
			metadata.complete = false
		default:
			return nil, fmt.Errorf("%w: invalid custom report item status", core.ErrInvalid)
		}
		if item.Artifact != "" {
			if !IsScreenshotArtifact(item.Artifact) {
				return nil, fmt.Errorf("%w: invalid custom report screenshot reference", core.ErrInvalid)
			}
			metadata.pngs = append(metadata.pngs, item.Artifact)
		}
	}
	return metadata, nil
}

func CustomReportArtifactKind(name string) string {
	switch name {
	case CustomReportHTML:
		return "custom-report"
	case CustomReportIndex:
		return "custom-report-index"
	default:
		return ""
	}
}

func ArtifactAllowedForRun(kind, name string, customReportEnabled bool) bool {
	if CustomReportArtifactKind(name) != "" {
		return customReportEnabled && (kind == "run" || kind == "validation")
	}
	return ArtifactAllowed(kind, name)
}

func (r *Run) SetCustomReportStatus(hasHTML bool, indexStatus string) {
	if !r.CustomReportEnabled {
		return
	}
	if hasHTML {
		r.CustomReportURL = "/api/runs/" + r.ID + "/artifacts/" + CustomReportHTML
	}
	switch {
	case hasHTML && indexStatus == "complete":
		r.CustomReportStatus = "ready"
	case !core.Terminal(r.Status):
		r.CustomReportStatus = "pending"
	case hasHTML || indexStatus != "":
		r.CustomReportStatus = "partial"
	default:
		r.CustomReportStatus = "unavailable"
	}
}
func ValidArtifact(name string) bool {
	return name == "report.html" || name == "results.json" || name == "author.json" || CustomReportArtifactKind(name) != "" || IsScreenshotArtifact(name) || IsEvidenceArtifact(name)
}

var screenshotNamePattern = regexp.MustCompile(`^data/[0-9a-f]{40}[.]png$`)
var evidenceNamePattern = regexp.MustCompile(`^data/[0-9a-f]{40}[.](zip|md)$`)

func IsScreenshotArtifact(name string) bool { return screenshotNamePattern.MatchString(name) }
func IsEvidenceArtifact(name string) bool   { return evidenceNamePattern.MatchString(name) }

func ArtifactAllowed(kind, name string) bool {
	if kind == "author" {
		return name == "author.json"
	}
	return (kind == "run" || kind == "validation") && (name == "report.html" || name == "results.json" || IsScreenshotArtifact(name) || IsEvidenceArtifact(name))
}
