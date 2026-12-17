package run

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

const runReportURL = `CASE WHEN EXISTS(SELECT 1 FROM artifacts a WHERE a.run_id=r.id AND a.attempt_id=r.attempt_id AND a.name='report.html')
    THEN '/api/runs/' || r.id::text || '/artifacts/report.html' ELSE '' END`

const customReportIndexStatusSQL = `COALESCE((SELECT CASE WHEN a.custom_report_index_complete AND NOT EXISTS (
    SELECT FROM unnest(a.custom_report_index_pngs) AS referenced(name)
    WHERE NOT EXISTS (SELECT FROM artifacts png WHERE png.run_id=r.id AND png.attempt_id=r.attempt_id AND png.name=referenced.name)
    ) THEN 'complete' ELSE 'partial' END FROM artifacts a
    WHERE r.custom_report IS NOT NULL AND a.run_id=r.id AND a.attempt_id=r.attempt_id AND a.name='` + CustomReportIndex + `'),'')`

const runAuthorMode = `CASE WHEN r.kind='author' THEN CASE WHEN r.author_payload->>'skillId'='acceptance-summary' THEN 'summary' WHEN r.author_payload->>'skillId'='workspace-author' THEN 'workspace' ELSE 'edit' END ELSE '' END`

const archiveProgressEventID = core.ArchiveProgressEventID

const runProgressEvents = `COALESCE((SELECT jsonb_agg(e.message ORDER BY e.created_at) FROM run_events e
 WHERE e.run_id=r.id AND e.attempt_id=r.attempt_id AND e.kind='log' AND (r.kind='author' OR e.event_id='` + archiveProgressEventID + `')),'[]'::jsonb)`

const runAuthorRepliedOnly = `CASE WHEN r.kind='author' AND r.status='succeeded' AND r.author_partial IS NULL AND COALESCE(r.author_payload->>'skillId','test-author')='test-author'
    THEN EXISTS(SELECT 1 FROM editing_sessions s JOIN messages m ON m.conversation_id=s.conversation_id
        WHERE s.id=r.editing_session_id AND m.run_id=r.id AND m.role='assistant'
          AND m.applied_revision IS NULL AND m.proposed_script IS NULL AND m.validation_run_id IS NULL)
    ELSE false END`

const runSummaryColumns = `r.id,r.test_id,r.status,r.created_at,r.started_at,r.finished_at,r.error,` + runReportURL + `,
    r.kind,r.draft_revision,r.version_id,r.editing_session_id,r.workspace_id,` + runAuthorMode + `,
    r.script_origin,CASE WHEN EXISTS(SELECT FROM gateway_author_dispatches route WHERE route.run_id=r.id AND route.capability='whippet.author.external') OR EXISTS(SELECT FROM agent_dispatches ad WHERE ad.run_id=r.id AND ad.source_kind IN ('external','corgi')) THEN 'external' ELSE 'builtin' END,` + runAuthorRepliedOnly + `,COALESCE((SELECT l.report_url FROM inspection_report_links l WHERE l.run_id=r.id AND l.attempt_id=r.attempt_id),''),
    r.custom_report IS NOT NULL,
    r.custom_report IS NOT NULL AND EXISTS(SELECT FROM artifacts a WHERE a.run_id=r.id AND a.attempt_id=r.attempt_id AND a.name='` + CustomReportHTML + `'),
	` + customReportIndexStatusSQL + `,
	CASE WHEN r.status='cancelled' THEN coalesce(r.cancellation_reason,'result_unknown') WHEN r.status='queued' THEN COALESCE((SELECT g.last_reason_code FROM gateway_author_dispatches g WHERE g.run_id=r.id),'') ELSE '' END`

const runColumns = runSummaryColumns + `,r.workspace_settings,r.workspace_context,r.authorization_revision,r.scope_proposal_id,
    CASE WHEN r.attempt_id IS NOT NULL THEN ` + runProgressEvents + ` ELSE '[]'::jsonb END,
    COALESCE(r.author_partial,'null'::jsonb)`

func scanRunFields(row core.Scanner, r *Run, extra ...any) error {
	var reportHTML bool
	var reportIndex string
	fields := []any{&r.ID, &r.TestID, &r.Status, &r.CreatedAt, &r.StartedAt, &r.FinishedAt, &r.Error, &r.ReportURL,
		&r.Kind, &r.DraftRevision, &r.VersionID, &r.EditingSessionID, &r.WorkspaceID, &r.AuthorMode,
		&r.ScriptOrigin, &r.AuthorEngine, &r.AuthorRepliedOnly, &r.FeedbackReportURL,
		&r.CustomReportEnabled, &reportHTML, &reportIndex, &r.GatewayReasonCode}
	if err := row.Scan(append(fields, extra...)...); err != nil {
		return core.DBError(err)
	}
	r.CreatedAt = r.CreatedAt.UTC()
	r.SetCustomReportStatus(reportHTML, reportIndex)
	return nil
}

func scanRun(row core.Scanner) (Run, error) {
	var r Run
	var settings, workspaceContext, progressEvents, partial []byte
	if err := scanRunFields(row, &r, &settings, &workspaceContext, &r.AuthorizationRevision, &r.ScopeProposalID, &progressEvents, &partial); err != nil {
		return r, err
	}
	var err error
	r.WorkspaceSettings, err = workspace.DecodeSettings(settings)
	if err == nil {
		r.WorkspaceContext, err = workspace.DecodeContext(workspaceContext)
	}
	if err == nil {
		if len(progressEvents) > 0 {
			_ = json.Unmarshal(progressEvents, &r.ProgressEvents)
		}
		err = json.Unmarshal(partial, &r.AuthorPartial)
	}
	return r, err
}

func Read(ctx context.Context, q core.QueryDB, id string) (Run, error) {
	return scanRun(q.QueryRowContext(ctx, `SELECT `+runColumns+` FROM runs r WHERE r.id=$1`, id))
}

func ReadForEditingSession(ctx context.Context, q core.QueryDB, id, sessionID string) (Run, error) {
	return scanRun(q.QueryRowContext(ctx, `SELECT `+runColumns+` FROM runs r WHERE r.id=$1 AND r.editing_session_id=$2`, id, sessionID))
}

func (s store) listRuns(ctx context.Context, testID string) ([]Run, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+runColumns+` FROM runs r WHERE r.test_id=$1 ORDER BY r.queue_seq DESC`, testID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Run{}
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, r)
	}
	return items, rows.Err()
}

type publishedRunInsert struct {
	id, testID, workspaceID, versionID, script, origin string
	settings                                           *workspace.WorkspaceSettings
	snapshot                                           *workspace.WorkspaceContext
	authorizationRevision                              *int64
	scopeProposalID, bundleHash                        *string
	files, metadata, customReport                      any
}

func insertPublishedRun(ctx context.Context, tx *sql.Tx, input publishedRunInsert) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO runs(id,test_id,workspace_id,version_id,script_snapshot,script_hash,timeout_ms,workspace_settings,workspace_context,script_origin,authorization_revision,scope_proposal_id,files_snapshot,bundle_hash,bundle_metadata,custom_report)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`,
		input.id, input.testID, input.workspaceID, input.versionID, input.script, core.ScriptHash(input.script),
		input.settings.TimeoutMS, workspace.SettingsJSON(input.settings), core.JSONText(input.snapshot),
		input.origin, input.authorizationRevision, input.scopeProposalID, input.files, input.bundleHash, input.metadata, input.customReport)
	return err
}

func readCancellation(ctx context.Context, tx *sql.Tx, id string) (workspace, kind string, gateway bool, err error) {
	err = tx.QueryRowContext(ctx, `SELECT workspace_id,kind,EXISTS(SELECT FROM gateway_author_dispatches WHERE run_id=runs.id) FROM runs WHERE id=$1`, id).Scan(&workspace, &kind, &gateway)
	return
}

func cancelRun(ctx context.Context, tx *sql.Tx, id string, gateway bool) (sql.Result, error) {
	return tx.ExecContext(ctx, `UPDATE runs SET
		cancellation_reason='user_cancelled',status=CASE WHEN NOT $2 AND (status='queued' OR EXISTS(SELECT FROM gateway_author_dispatches route WHERE route.run_id=runs.id AND route.capability='whippet.author.external')) THEN 'cancelled' ELSE 'cancelling' END,
		finished_at=CASE WHEN NOT $2 AND (status='queued' OR EXISTS(SELECT FROM gateway_author_dispatches route WHERE route.run_id=runs.id AND route.capability='whippet.author.external')) THEN now() ELSE finished_at END
        WHERE id=$1 AND status IN ('queued','dispatched','running','collecting')`, id, gateway)
}
