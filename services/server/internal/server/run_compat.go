package server

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/access/audit"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

type (
	Run             = run.Run
	RunOptions      = run.RunOptions
	RunService      = run.Service
	Result          = run.Result
	Artifact        = run.Artifact
	ArtifactInfo    = run.ArtifactInfo
	ArtifactStorage = run.ArtifactStorage
	LocalArtifacts  = run.LocalArtifacts

	AuthorCheckpoint    = run.AuthorCheckpoint
	AuthorPartialOutput = run.AuthorPartialOutput
	AuthorPartial       = run.AuthorPartial
	AuthorUsage         = run.AuthorUsage

	customReportItem     = run.CustomReportItem
	customReportSettings = run.CustomReportSettings

	InspectionConfig  = run.InspectionConfig
	inspectionSource  = run.InspectionSource
	inspectionTest    = run.InspectionTest
	retestCheckConfig = run.RetestCheckConfig
	retestObservation = run.RetestObservation
	retestTarget      = run.RetestTarget

	historyPageQuery = run.HistoryQuery
	runSummaryQuery  = run.SummaryQuery
)

const (
	archiveProgressEventID = core.ArchiveProgressEventID

	MaxArtifactBytes             = run.MaxArtifactBytes
	MaxScreenshotBytes           = run.MaxScreenshotBytes
	MaxScreenshotTotalBytes      = run.MaxScreenshotTotalBytes
	MaxScreenshotCount           = run.MaxScreenshotCount
	MaxMarkdownBytes             = run.MaxMarkdownBytes
	MaxEvidenceTotalBytes        = run.MaxEvidenceTotalBytes
	MaxEvidenceCount             = run.MaxEvidenceCount
	MaxAuthorArtifactBytes       = run.MaxAuthorArtifactBytes
	MaxModuleAuthorArtifactBytes = run.MaxModuleAuthorArtifactBytes

	customReportHTML              = run.CustomReportHTML
	customReportIndex             = run.CustomReportIndex
	maxCustomReportIndexBytes     = run.MaxCustomReportIndexBytes
	maxCustomReportCandidateBytes = 1000 << 10
)

var (
	NewLocalArtifacts            = run.NewLocalArtifacts
	LoadInspectionConfig         = run.LoadInspectionConfig
	errCustomReportNotConfigured = run.ErrCustomReportNotConfigured
	decodeCustomReport           = run.DecodeCustomReport
	customReportTextFits         = run.CustomReportTextFits
	customReportArtifactKind     = run.CustomReportArtifactKind
	validArtifact                = run.ValidArtifact
	artifactAllowed              = run.ArtifactAllowed
	isScreenshotArtifact         = run.IsScreenshotArtifact
	isEvidenceArtifact           = run.IsEvidenceArtifact
	artifactContentType          = run.ArtifactContentType
	artifactLimit                = run.ArtifactLimit
	runArtifactLimit             = run.RunArtifactLimit
	reportContent                = run.ReportContent
	lookupRetestTarget           = run.LookupRetestTarget

	lockAttempt  = run.LockAttempt
	runReclaimed = run.RunReclaimed
)

func (p *Postgres) WithRun(artifacts ArtifactStorage) *Postgres {
	p.Artifacts = artifacts
	p.RunService = run.NewService(p.DB, artifacts, runTestcases{p}, runWorkspaces{p}, runHooks{p}, runHooks{p}, validateModuleArguments)
	return p
}

type runTestcases struct{ *Postgres }

func (runTestcases) LockForRun(ctx context.Context, tx *sql.Tx, id string) (*workspace.WorkspaceSettings, error) {
	return testcase.LockEditingTest(ctx, tx, id)
}

func (runTestcases) VersionForRun(ctx context.Context, q queryDB, testID, versionID string) (testcase.Version, error) {
	return testcase.ReadVersionForRun(ctx, q, testID, versionID)
}

func (runTestcases) PublishedBundleHash(ctx context.Context, q queryDB, id string) (*string, error) {
	return testcase.ReadPublishedBundleHash(ctx, q, id)
}

func (runTestcases) PublishedTestKind(ctx context.Context, q queryDB, id string) (string, error) {
	return testcase.ReadPublishedTestKind(ctx, q, id)
}

type runWorkspaces struct{ *Postgres }

func (runWorkspaces) ForTest(ctx context.Context, q queryDB, id string) (workspace.Workspace, error) {
	return workspace.ForTest(ctx, q, id)
}

func (runWorkspaces) LockWorkStatus(ctx context.Context, tx *sql.Tx, id string) (workspace.ArchiveStatus, error) {
	return workspace.LockWorkStatus(ctx, tx, id)
}

type runHooks struct{ store *Postgres }

func (runHooks) CancelExternalClaim(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := tx.ExecContext(ctx, `UPDATE external_author_claims SET state='cancelled' WHERE run_id=$1 AND state='active'`, id)
	return err
}

func (runHooks) CloseRunBrowserLeases(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := tx.ExecContext(ctx, `UPDATE agent_browser_leases SET state='closing'
 WHERE author_run_id=$1 AND NOT reclaimed AND state IN ('opening','ready')`, id)
	return err
}

func (h runHooks) Append(ctx context.Context, exec managementExecer, entry audit.Entry, outcome string, code *string) error {
	return h.store.accessAudits.Append(ctx, exec, entry, outcome, code)
}

func (h runHooks) StageGatewayWorkerResult(ctx context.Context, managerID, runID, attemptID string, result Result) (bool, error) {
	return h.store.stageGatewayWorkerResult(ctx, managerID, runID, attemptID, result)
}

func (h runHooks) CompleteAuthor(ctx context.Context, testID, managerID, runID, attemptID string, result Result) error {
	return h.store.completeAuthor(ctx, testID, managerID, runID, attemptID, result)
}

func (h runHooks) CompleteWorkspaceAuthor(ctx context.Context, workspaceID, managerID, runID, attemptID string, result Result) error {
	return h.store.completeWorkspaceAuthor(ctx, workspaceID, managerID, runID, attemptID, result)
}

func (h runHooks) CompleteWorkspaceLogin(ctx context.Context, workspaceID, managerID, runID, attemptID string, result Result) error {
	return h.store.completeWorkspaceLogin(ctx, workspaceID, managerID, runID, attemptID, result)
}

func (h runHooks) RefreshPlanOutcomes(ctx context.Context, testID string) error {
	return refreshPlanOutcomes(ctx, h.store.DB, testID)
}
