package run

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

type inspectionSchedule struct {
	source    *InspectionSource
	test      InspectionTest
	VersionID string `json:"versionId"`
	RequestID string `json:"requestId"`
}

func (s inspectionSchedule) matches(workspaceID, version string, snapshot *workspace.WorkspaceContext) bool {
	if workspaceID != s.source.WorkspaceID || version != s.VersionID || snapshot == nil || snapshot.Config == nil {
		return false
	}
	cfg := snapshot.Config
	if len(cfg.Targets) != 1 || cfg.Targets[0].Origin != s.source.TargetOrigin || !workspace.ValidWebsiteURL(cfg.DefaultTestURL) {
		return false
	}
	u, err := url.Parse(cfg.DefaultTestURL)
	if err != nil {
		return false
	}
	origin, err := workspace.NormalizeOrigin(u.Scheme + "://" + u.Host)
	return err == nil && origin == s.source.TargetOrigin
}

type InspectionResult struct {
	WorkspaceID      string     `json:"workspaceId"`
	TestID           string     `json:"testId"`
	RunID            string     `json:"runId"`
	AttemptID        *string    `json:"attemptId,omitempty"`
	VersionID        string     `json:"versionId"`
	Environment      string     `json:"environment"`
	Purpose          string     `json:"purpose"`
	Status           string     `json:"status"`
	StartedAt        *time.Time `json:"startedAt,omitempty"`
	FinishedAt       time.Time  `json:"finishedAt"`
	Outcome          string     `json:"outcome"`
	CheckKey         string     `json:"checkKey,omitempty"`
	FailureSignature string     `json:"failureSignature,omitempty"`
	ReportURL        string     `json:"reportUrl,omitempty"`
}

type inspectionTerminalRow struct {
	InspectionResult
	serial          int64
	checkKey        string
	assertion       string
	hasCurrentScope bool
	observedTarget  bool
	reportKey       sql.NullString
	reportSize      sql.NullInt64
}

type InspectionRequest struct {
	TestID      string `json:"testId"`
	VersionID   string `json:"versionId"`
	Environment string `json:"environment"`
	RequestID   string `json:"requestId"`
}

func (p *Service) ScheduleInspection(ctx context.Context, source *InspectionSource, input InspectionRequest) (Run, error) {
	if !ValidInspectionID(input.VersionID) || !ValidInspectionID(input.RequestID) {
		return Run{}, core.ErrInvalid
	}
	test, allowed := source.test(input.TestID)
	if !allowed || !slices.Contains(test.VersionIDs, input.VersionID) || input.Environment != source.Environment {
		return Run{}, core.ErrForbidden
	}
	return p.createRun(ctx, input.TestID, &inspectionSchedule{source, test, input.VersionID, input.RequestID})
}

func (p *Service) inspectionEvidence(ctx context.Context, tx *sql.Tx, item inspectionTerminalRow, source *InspectionSource) InspectionResult {
	run := item.InspectionResult
	switch run.Status {
	case "cancelled", "timed_out":
		run.Outcome = run.Status
		return run
	case "interrupted":
		run.Outcome = "infrastructure"
		return run
	case "failed":
		if !item.observedTarget {
			run.Outcome = "infrastructure"
			return run
		}
	}
	run.Outcome = "unverified"
	test, _ := source.test(run.TestID)
	if run.AttemptID == nil || run.StartedAt == nil || !item.hasCurrentScope || !item.observedTarget || item.checkKey != test.CheckKey ||
		!p.ReportReady(item.reportKey, item.reportSize) {
		return run
	}
	if run.Status == "failed" && item.assertion != core.ScriptHash(test.TestTitle+"\x00"+test.AssertionTitle) {
		return run
	}
	stats := p.verifiedRunStats(ctx, tx, run.RunID, *run.AttemptID)
	if stats == nil {
		return run
	}
	if run.Status == "succeeded" && stats.Expected > 0 && stats.Unexpected == 0 {
		run.Outcome = "passed"
	} else if run.Status == "failed" && stats.Unexpected == 1 {
		run.Outcome = "assertion_failed"
		run.CheckKey = item.checkKey
		run.FailureSignature = core.ScriptHash("whippet.assertion.v1\x00" + run.CheckKey)
	}
	if run.Outcome == "passed" || run.Outcome == "assertion_failed" {
		run.ReportURL = "/api/runs/" + run.RunID + "/artifacts/report.html"
	}
	return run
}

type verifiedPlaywrightStats struct {
	Expected   int `json:"expected"`
	Unexpected int `json:"unexpected"`
}

func (p *Service) verifiedRunStats(ctx context.Context, tx *sql.Tx, runID, attemptID string) *verifiedPlaywrightStats {
	data, err := p.ReadArtifactBytes(ctx, tx, runID, attemptID, "results.json", 4<<20)
	if err != nil {
		return nil
	}
	var report struct {
		Stats  *verifiedPlaywrightStats `json:"stats"`
		Errors []json.RawMessage        `json:"errors"`
	}
	if json.Unmarshal(data, &report) != nil || report.Stats == nil || report.Errors == nil || len(report.Errors) != 0 {
		return nil
	}
	return report.Stats
}

type InspectionPage struct {
	Items      []InspectionResult `json:"items"`
	NextCursor string             `json:"nextCursor,omitempty"`
}

func (p *Service) InspectionPage(ctx context.Context, source *InspectionSource, after int64, limit int) (InspectionPage, error) {
	page := InspectionPage{Items: []InspectionResult{}}
	tx, err := p.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	items, err := readInspectionPage(ctx, tx, source, after, limit)
	if err != nil {
		return page, err
	}
	for _, item := range items {
		page.Items = append(page.Items, p.inspectionEvidence(ctx, tx, item, source))
		page.NextCursor = strconv.FormatInt(item.serial, 10)
	}
	return page, tx.Commit()
}

func (p *Service) InspectionRun(ctx context.Context, source *InspectionSource, runID string) (InspectionResult, error) {
	tx, err := p.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return InspectionResult{}, err
	}
	defer tx.Rollback()
	item, err := readInspectionResult(ctx, tx, source, runID, false)
	if err != nil {
		return InspectionResult{}, err
	}
	return p.inspectionEvidence(ctx, tx, item, source), tx.Commit()
}

type InspectionLink struct {
	WorkspaceID    string `json:"workspaceId"`
	RunID          string `json:"runId"`
	AttemptID      string `json:"attemptId"`
	ProjectSlug    string `json:"projectSlug"`
	ReportPublicID string `json:"reportPublicId"`
}

func (p *Service) AddInspectionLink(ctx context.Context, source *InspectionSource, link InspectionLink) (InspectionLink, error) {
	if link.ProjectSlug != source.ProjectSlug {
		return link, core.ErrForbidden
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return link, err
	}
	defer tx.Rollback()
	item, err := readInspectionResult(ctx, tx, source, link.RunID, true)
	if err != nil {
		return link, err
	}
	if item.AttemptID == nil || *item.AttemptID != link.AttemptID {
		return link, core.ErrConflict
	}
	savedAttempt, savedReport, err := readInspectionLink(ctx, tx, link.RunID)
	if err == nil {
		if savedAttempt != link.AttemptID || savedReport != link.ReportPublicID {
			return link, core.ErrConflict
		}
		return link, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return link, err
	}
	if p.inspectionEvidence(ctx, tx, item, source).Outcome != "assertion_failed" {
		return link, core.ErrConflict
	}
	reportURL := source.FeedbackOrigin + "/p/" + url.PathEscape(link.ProjectSlug) + "/reports/" + url.PathEscape(link.ReportPublicID)
	if err := writeInspectionLink(ctx, tx, link, reportURL); err != nil {
		return link, err
	}
	return link, tx.Commit()
}
