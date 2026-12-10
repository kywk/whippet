package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/lib/pq"
	"github.com/whippet/whippet/services/server/db"
	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/node"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

type Postgres struct {
	*access.Service
	*WorkspaceService
	accessRoles   workspaceRoleStore
	accessTokens  tokenStateStore
	accessAudits  transactionAuditAppender
	AuthorIntent  AuthorIntentGate
	NewTestReview NewTestReviewGate
	DB            *sql.DB
	Artifacts     ArtifactStorage
	Nodes         *node.Service
	gateway       *gatewayIntegration
}

func (p *Postgres) CheckSchemaVersion(ctx context.Context) error {
	expected := db.ExpectedVersion()
	var actual sql.NullString
	var failed bool
	err := p.DB.QueryRowContext(ctx, `SELECT
 (SELECT version FROM public.flyway_schema_history WHERE version IS NOT NULL ORDER BY installed_rank DESC LIMIT 1),
 EXISTS (SELECT FROM public.flyway_schema_history WHERE NOT success)`).Scan(&actual, &failed)
	if err != nil {
		return fmt.Errorf("schema version: expected %s, actual unavailable: %w", expected, err)
	}
	if !actual.Valid {
		return fmt.Errorf("schema version: expected %s, actual none", expected)
	}
	if actual.String != expected || failed {
		return fmt.Errorf("schema version: expected %s, actual %s (failed migration: %t)", expected, actual.String, failed)
	}
	return nil
}

func (p *Postgres) Ping(ctx context.Context) error { return p.DB.PingContext(ctx) }

const testColumns = `id,workspace_id,name,
 COALESCE((SELECT n.description_override FROM test_version_notes n WHERE n.version_id=tests.published_version_id),description),
 published_version_id,kind,slug,deleted_at IS NOT NULL AND archived_at IS NULL,archived_at IS NOT NULL,
 COALESCE(tags,'null'::jsonb),metadata_revision,
 (SELECT json_build_object('id',e.id,'status',e.status,'draftRevision',d.current_revision,'updatedAt',d.updated_at)
  FROM editing_sessions e JOIN drafts d ON d.editing_session_id=e.id
  WHERE e.test_id=tests.id AND e.status IN ('active','discarding'))`

func scanTest(row scanner) (Test, error) {
	var t Test
	var active, tags []byte
	err := row.Scan(&t.ID, &t.WorkspaceID, &t.Name, &t.Description, &t.PublishedVersionID, &t.Kind, &t.Slug, &t.Deleted, &t.Archived, &tags, &t.MetadataRevision, &active)
	if err == nil {
		err = json.Unmarshal(tags, &t.Tags)
	}
	if err == nil && len(active) > 0 {
		err = json.Unmarshal(active, &t.ActiveEditingSession)
	}
	return t, dbError(err)
}

func (p *Postgres) Tests(ctx context.Context, workspaceID string) ([]Test, error) {
	return p.listTests(ctx, workspaceID, false)
}

func (p *Postgres) ArchivedTests(ctx context.Context, workspaceID string) ([]Test, error) {
	return p.listTests(ctx, workspaceID, true)
}

func (p *Postgres) listTests(ctx context.Context, workspaceID string, archived bool) ([]Test, error) {
	var exists bool
	if err := p.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM workspaces WHERE id=$1)`, workspaceID).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrNotFound
	}
	filter := "deleted_at IS NULL"
	if archived {
		filter = "archived_at IS NOT NULL"
	}
	rows, err := p.DB.QueryContext(ctx, `SELECT `+testColumns+` FROM tests WHERE workspace_id=$1 AND `+filter+` ORDER BY id`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Test{}
	for rows.Next() {
		t, err := scanTest(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, t)
	}
	return items, rows.Err()
}

func (p *Postgres) Test(ctx context.Context, id string) (Test, error) {
	test, err := readTest(ctx, p.DB, id)
	if test.Deleted {
		return Test{}, ErrNotFound
	}
	return test, err
}

func readTest(ctx context.Context, q queryDB, id string) (Test, error) {
	return scanTest(q.QueryRowContext(ctx, `SELECT `+testColumns+` FROM tests WHERE id=$1`, id))
}

const runReportURL = `CASE WHEN EXISTS(SELECT 1 FROM artifacts a WHERE a.run_id=r.id AND a.attempt_id=r.attempt_id AND a.name='report.html')
    THEN '/api/runs/' || r.id::text || '/artifacts/report.html' ELSE '' END`

const runCustomReportIndexStatus = `COALESCE((SELECT CASE WHEN a.custom_report_index_complete AND NOT EXISTS (
    SELECT FROM unnest(a.custom_report_index_pngs) AS referenced(name)
    WHERE NOT EXISTS (SELECT FROM artifacts png WHERE png.run_id=r.id AND png.attempt_id=r.attempt_id AND png.name=referenced.name)
    ) THEN 'complete' ELSE 'partial' END FROM artifacts a
    WHERE r.custom_report IS NOT NULL AND a.run_id=r.id AND a.attempt_id=r.attempt_id AND a.name='` + customReportIndex + `'),'')`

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
    r.script_origin,CASE WHEN EXISTS(SELECT FROM gateway_author_dispatches route WHERE route.run_id=r.id AND route.capability='whippet.author.external') THEN 'external' ELSE 'builtin' END,` + runAuthorRepliedOnly + `,COALESCE((SELECT l.report_url FROM inspection_report_links l WHERE l.run_id=r.id AND l.attempt_id=r.attempt_id),''),
    r.custom_report IS NOT NULL,
    r.custom_report IS NOT NULL AND EXISTS(SELECT FROM artifacts a WHERE a.run_id=r.id AND a.attempt_id=r.attempt_id AND a.name='` + customReportHTML + `'),
	` + runCustomReportIndexStatus + `,
	CASE WHEN r.status='queued' THEN COALESCE((SELECT g.last_reason_code FROM gateway_author_dispatches g WHERE g.run_id=r.id),'') ELSE '' END`

const runColumns = runSummaryColumns + `,r.workspace_settings,r.workspace_context,r.authorization_revision,r.scope_proposal_id,
    CASE WHEN r.attempt_id IS NOT NULL THEN ` + runProgressEvents + ` ELSE '[]'::jsonb END,
    COALESCE(r.author_partial,'null'::jsonb)`

func scanRunFields(row scanner, r *Run, extra ...any) error {
	var reportHTML bool
	var reportIndex string
	fields := []any{&r.ID, &r.TestID, &r.Status, &r.CreatedAt, &r.StartedAt, &r.FinishedAt, &r.Error, &r.ReportURL,
		&r.Kind, &r.DraftRevision, &r.VersionID, &r.EditingSessionID, &r.WorkspaceID, &r.AuthorMode,
		&r.ScriptOrigin, &r.AuthorEngine, &r.AuthorRepliedOnly, &r.FeedbackReportURL,
		&r.CustomReportEnabled, &reportHTML, &reportIndex, &r.GatewayReasonCode}
	if err := row.Scan(append(fields, extra...)...); err != nil {
		return dbError(err)
	}
	r.CreatedAt = r.CreatedAt.UTC()
	r.setCustomReportStatus(reportHTML, reportIndex)
	return nil
}

func scanRun(row scanner) (Run, error) {
	var r Run
	var settings, workspaceContext, progressEvents, partial []byte
	if err := scanRunFields(row, &r, &settings, &workspaceContext, &r.authorizationRevision, &r.scopeProposalID, &progressEvents, &partial); err != nil {
		return r, err
	}
	var err error
	r.WorkspaceSettings, err = workspacedomain.DecodeSettings(settings)
	if err == nil {
		r.WorkspaceContext, err = workspacedomain.DecodeContext(workspaceContext)
	}
	if err == nil {
		if len(progressEvents) > 0 {
			_ = json.Unmarshal(progressEvents, &r.ProgressEvents)
		}
		err = json.Unmarshal(partial, &r.AuthorPartial)
	}
	return r, err
}

func (p *Postgres) CreateRun(ctx context.Context, testID string) (Run, error) {
	return p.CreateRunWithOptions(ctx, testID, RunOptions{})
}

func (p *Postgres) createRun(ctx context.Context, testID string, extension publishedRunExtension) (Run, error) {
	return p.createPublishedRun(ctx, testID, RunOptions{}, extension)
}

func (p *Postgres) CreateRunWithOptions(ctx context.Context, testID string, options RunOptions) (Run, error) {
	return p.createPublishedRun(ctx, testID, options, nil)
}

func (p *Postgres) createPublishedRun(ctx context.Context, testID string, options RunOptions, extension publishedRunExtension) (Run, error) {
	if options.VersionID != "" && !ValidID(options.VersionID) {
		return Run{}, ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return Run{}, err
	}
	defer tx.Rollback()
	if extension != nil {
		prior, err := extension.prior(ctx, tx)
		if err != nil {
			return Run{}, err
		}
		if prior != "" {
			return Run{ID: prior}, tx.Commit()
		}
	}
	if _, err = lockEditingTest(ctx, tx, testID); err != nil {
		return Run{}, err
	}
	w, err := workspacedomain.ForTest(ctx, tx, testID)
	if err != nil {
		return Run{}, err
	}
	v, err := scanVersion(tx.QueryRowContext(ctx, `SELECT `+versionColumns+` FROM test_versions WHERE test_id=$1
 AND id=COALESCE(NULLIF($2,'')::uuid,(SELECT published_version_id FROM tests WHERE id=$1))`, testID, options.VersionID))
	if err != nil {
		if err == ErrNotFound && options.VersionID == "" {
			return Run{}, ErrConflict
		}
		return Run{}, err
	}
	var customReport any
	if extension == nil {
		enabled := v.HasCustomReport
		if options.CustomReport != nil {
			enabled = *options.CustomReport
		}
		if enabled {
			if !v.HasCustomReport {
				return Run{}, errCustomReportNotConfigured
			}
			var testKind string
			if err := tx.QueryRowContext(ctx, `SELECT kind FROM tests WHERE id=$1`, testID).Scan(&testKind); err != nil {
				return Run{}, err
			}
			if testKind != "test" {
				return Run{}, errCustomReportNotConfigured
			}
			if _, err := decodeCustomReport(v.customReport); err != nil {
				return Run{}, err
			}
			customReport = string(v.customReport)
		}
	}
	d := draftState{Draft: Draft{TestID: v.TestID, Revision: v.Revision, Script: v.Script, EditingSessionID: stringValue(v.EditingSessionID), ValidationRunID: v.ValidationRunID, Module: v.Module, Stages: v.Stages, WorkspaceSettings: v.WorkspaceSettings, WorkspaceContext: v.WorkspaceContext, ScriptOrigin: v.ScriptOrigin}, hash: scriptHash(v.Script), timeoutMS: v.WorkspaceSettings.TimeoutMS}
	bundle, err := bundleForDraft(ctx, tx, d)
	if err != nil {
		return Run{}, err
	}
	script, origin := v.Script, v.ScriptOrigin
	var files, metadata any
	var bundleHash *string
	if bundle != nil {
		digest, e := bundle.hash()
		if e != nil {
			return Run{}, e
		}
		var publishedHash *string
		if e = tx.QueryRowContext(ctx, `SELECT bundle_hash FROM test_versions WHERE id=$1`, v.ID).Scan(&publishedHash); e != nil {
			return Run{}, e
		}
		if publishedHash == nil || *publishedHash != digest {
			return Run{}, ErrConflict
		}
		script, origin = bundle.entry(), bundle.origin()
		files, metadata = jsonText(bundle.Files), bundle.metadata()
		bundleHash = &digest
	}
	snapshot := v.WorkspaceContext
	if extension != nil && (!workspacedomain.ConfirmedCanonical(w) || !extension.matches(w.ID, v.ID, v.WorkspaceContext)) {
		return Run{}, ErrConflict
	}
	auth, proposal, err := workspacedomain.ExecutionBinding(w, origin, snapshot)
	if err != nil {
		return Run{}, err
	}
	id := NewID()
	if _, err = tx.ExecContext(ctx, `INSERT INTO runs(id,test_id,workspace_id,version_id,script_snapshot,script_hash,timeout_ms,workspace_settings,workspace_context,script_origin,authorization_revision,scope_proposal_id,files_snapshot,bundle_hash,bundle_metadata,custom_report)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`, id, testID, w.ID, v.ID, script, scriptHash(script), v.WorkspaceSettings.TimeoutMS, workspacedomain.SettingsJSON(v.WorkspaceSettings), jsonText(snapshot), origin, auth, proposal, files, bundleHash, metadata, customReport); err != nil {
		return Run{}, err
	}
	if extension != nil {
		if err := extension.record(ctx, tx, id); err != nil {
			return Run{}, err
		}
	}
	run, err := scanRun(tx.QueryRowContext(ctx, `SELECT `+runColumns+` FROM runs r WHERE r.id=$1`, id))
	if err != nil {
		return run, err
	}
	if err = tx.Commit(); err != nil {
		return run, err
	}
	return run, nil
}

func (p *Postgres) Runs(ctx context.Context, testID string) ([]Run, error) {
	if _, err := p.Test(ctx, testID); err != nil {
		return nil, err
	}
	rows, err := p.DB.QueryContext(ctx, `SELECT `+runColumns+` FROM runs r WHERE r.test_id=$1 ORDER BY r.queue_seq DESC`, testID)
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

func (p *Postgres) Run(ctx context.Context, id string) (Run, error) {
	return scanRun(p.DB.QueryRowContext(ctx, `SELECT `+runColumns+` FROM runs r WHERE r.id=$1`, id))
}

func (p *Postgres) Cancel(ctx context.Context, id string) (Run, error) {
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return Run{}, err
	}
	defer tx.Rollback()
	var workspace, kind string
	var gateway bool
	if err := tx.QueryRowContext(ctx, `SELECT workspace_id,kind,EXISTS(SELECT FROM gateway_author_dispatches WHERE run_id=runs.id) FROM runs WHERE id=$1`, id).Scan(&workspace, &kind, &gateway); err != nil {
		return Run{}, dbError(err)
	}
	if err := authorizeWorkspace(ctx, workspace); err != nil {
		return Run{}, err
	}
	if kind == workspaceLoginVerificationKind {
		if _, _, err := p.LockSettings(ctx, tx, workspace); err != nil {
			return Run{}, err
		}
	} else if _, err := workspacedomain.LockWorkStatus(ctx, tx, workspace); err != nil {
		return Run{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE external_author_claims SET state='cancelled' WHERE run_id=$1 AND state='active'`, id); err != nil {
		return Run{}, err
	}
	changed, err := tx.ExecContext(ctx, `UPDATE runs SET
		status=CASE WHEN NOT $2 AND (status='queued' OR EXISTS(SELECT FROM gateway_author_dispatches route WHERE route.run_id=runs.id AND route.capability='whippet.author.external')) THEN 'cancelled' ELSE 'cancelling' END,
		finished_at=CASE WHEN NOT $2 AND (status='queued' OR EXISTS(SELECT FROM gateway_author_dispatches route WHERE route.run_id=runs.id AND route.capability='whippet.author.external')) THEN now() ELSE finished_at END
        WHERE id=$1 AND status IN ('queued','dispatched','running','collecting')`, id, gateway)
	if err != nil {
		return Run{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE agent_browser_leases SET state='closing'
 WHERE author_run_id=$1 AND NOT reclaimed AND state IN ('opening','ready')`, id); err != nil {
		return Run{}, err
	}
	if count, err := changed.RowsAffected(); err != nil {
		return Run{}, err
	} else if count > 0 {
		entry := platformAudit(actorFromContext(ctx), "cancel_run", "run", id, &workspace)
		if err := p.accessAudits.Append(ctx, tx, entry, "succeeded", nil); err != nil {
			return Run{}, err
		}
	}
	run, err := scanRun(tx.QueryRowContext(ctx, `SELECT `+runColumns+` FROM runs r WHERE r.id=$1`, id))
	if err != nil {
		return run, err
	}
	return run, tx.Commit()
}

func (p *Postgres) AssignmentStates(ctx context.Context, managerID string) ([]assignmentState, error) {
	if err := p.rejectUnsafeWork(ctx); err != nil {
		return nil, err
	}
	checks, err := p.Nodes.AssignmentScopes(ctx, managerID)
	if err != nil {
		return nil, err
	}
	states := make([]assignmentState, 0, len(checks))
	for _, c := range checks {
		if !Terminal(c.State.Status) && c.State.Status != "cancelling" {
			a := Assignment{Run: Run{ID: c.State.RunID, Kind: c.Kind, WorkspaceID: c.WorkspaceID, ScriptOrigin: c.Origin, Status: c.State.Status, scopeProposalID: c.ProposalID},
				AttemptID: c.State.AttemptID, ManagerID: managerID, Acked: c.State.Acked}
			a.WorkspaceContext, err = workspacedomain.DecodeContext(c.WorkspaceContext)
			if err != nil {
				return nil, err
			}
			if len(c.Tools) != 0 {
				a.Author = &AuthorInput{}
				if err := json.Unmarshal(c.Tools, &a.Author.AllowedTools); err != nil {
					return nil, err
				}
			}
			if err := p.revalidateAssignment(ctx, &a); err != nil {
				return nil, err
			}
			c.State.Status = a.Status
		}
		states = append(states, c.State)
	}
	return states, nil
}

func (p *Postgres) DispatchAssignment(ctx context.Context, managerID string, state assignmentState) (*Assignment, error) {
	a, err := scanAssignmentPayload(p.Nodes.DispatchRow(ctx, managerID, state), managerID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := p.prepareAssignmentReplay(ctx, &a); err != nil {
		return nil, err
	}
	if a.Status != state.Status {
		return nil, nil
	}
	return &a, nil
}

func (p *Postgres) Assignments(ctx context.Context, managerID string) ([]Assignment, error) {
	if err := p.rejectUnsafeWork(ctx); err != nil {
		return nil, err
	}
	rows, err := p.Nodes.AssignmentRows(ctx, managerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Assignment{}
	for rows.Next() {
		a, err := scanAssignmentPayload(rows, managerID)
		if err != nil {
			return nil, err
		}
		items = append(items, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for i := range items {
		if err := p.prepareAssignmentReplay(ctx, &items[i]); err != nil {
			return nil, err
		}
	}
	return items, nil
}

func scanAssignmentPayload(row interface{ Scan(...any) error }, managerID string) (Assignment, error) {
	a := Assignment{ManagerID: managerID}
	var authorPayload string
	var settings, scope, files, metadata, gatewayAuthor, customReport []byte
	var bundleHash *string
	if err := row.Scan(&a.ID, &a.Status, &a.AttemptID, &a.Script, &a.TimeoutMS, &a.Acked, &a.Kind, &authorPayload, &settings, &a.WorkspaceID, &a.TestID, &scope, &a.ScriptOrigin, &a.authorizationRevision, &a.scopeProposalID, &files, &bundleHash, &metadata, &a.archiveStatus, &a.Gateway, &gatewayAuthor, &a.VersionID, &a.DraftRevision, &customReport); err != nil {
		return a, err
	}
	var err error
	a.CustomReport, err = decodeCustomReport(customReport)
	if err != nil {
		return a, err
	}
	a.CustomReportEnabled = a.CustomReport != nil
	a.WorkspaceSettings, err = workspacedomain.DecodeSettings(settings)
	if err != nil {
		return a, err
	}
	a.WorkspaceContext, err = workspacedomain.DecodeContext(scope)
	if err != nil {
		return a, err
	}
	bundle, err := decodeRunBundle(files, metadata, bundleHash, a.Script, a.ScriptOrigin)
	if err != nil {
		return a, err
	}
	if bundle != nil {
		a.Files = bundle.Files
		if bundle.Module != nil && (a.Kind == "run" || a.Kind == "validation") {
			a.ModuleABI = &ModuleABI{Slug: bundle.Module.Slug, ExportName: bundle.Module.ExportName}
		}
	}
	if err := decodeAssignmentAuthor(&a, authorPayload); err != nil {
		return a, err
	}
	return a, decodeGatewayAuthorSnapshot(a.Author, gatewayAuthor)
}

func (p *Postgres) prepareAssignmentReplay(ctx context.Context, a *Assignment) error {
	if a.Kind == "run" {
		var err error
		a.Retest, err = lookupRetestTarget(ctx, p.DB, a.ID)
		if err != nil {
			return err
		}
	}
	return p.revalidateAssignment(ctx, a)
}

func (p *Postgres) revalidateAssignment(ctx context.Context, a *Assignment) error {
	err := p.assignmentAllowed(ctx, p.DB, a)
	if err != ErrScopeConfirmation {
		return err
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE runs SET status='cancelling',error='scope_confirmation_required'
 WHERE id=$1 AND attempt_id=$2 AND status IN ('dispatched','running','collecting')`, a.ID, a.AttemptID); err != nil {
		return err
	}
	if !Terminal(a.Status) {
		a.Status = "cancelling"
	}
	return nil
}

func (p *Postgres) RegisterManager(ctx context.Context, id string, capacity int) error {
	return p.Nodes.RegisterManager(ctx, id, capacity)
}

func (p *Postgres) Claim(ctx context.Context, managerID string, capacity int) (*Assignment, error) {
	if err := p.rejectUnsafeWork(ctx); err != nil {
		return nil, err
	}
	return node.Claim(ctx, p.Nodes, managerID, capacity, p.claimManagedRun)
}

func (p *Postgres) claimManagedRun(ctx context.Context, tx *sql.Tx, managerID string, workspaces pq.StringArray, customReportAllowed bool) (*Assignment, bool, error) {
	a := Assignment{ManagerID: managerID, AttemptID: NewID()}
	var authorPayload string
	var settings, context, files, metadata, customReport []byte
	var bundleHash *string
	err := p.Nodes.QueuedLocalRun(ctx, tx, workspaces, p.ReadyForWorkspaceLogin(), customReportAllowed).Scan(
		&a.ID, &a.Script, &a.TimeoutMS, &a.Kind, &authorPayload, &settings, &a.WorkspaceID, &a.TestID,
		&context, &a.ScriptOrigin, &a.authorizationRevision, &a.scopeProposalID, &files, &bundleHash,
		&metadata, &a.VersionID, &a.DraftRevision, &customReport,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	a.CustomReport, err = decodeCustomReport(customReport)
	if err != nil {
		return nil, false, err
	}
	a.CustomReportEnabled = a.CustomReport != nil
	a.WorkspaceSettings, err = workspacedomain.DecodeSettings(settings)
	if err == nil {
		a.WorkspaceContext, err = workspacedomain.DecodeContext(context)
	}
	if err != nil {
		return nil, false, err
	}
	bundle, err := decodeRunBundle(files, metadata, bundleHash, a.Script, a.ScriptOrigin)
	if err != nil {
		return nil, false, err
	}
	if bundle != nil {
		a.Files = bundle.Files
		if bundle.Module != nil && (a.Kind == "run" || a.Kind == "validation") {
			a.ModuleABI = &ModuleABI{Slug: bundle.Module.Slug, ExportName: bundle.Module.ExportName}
		}
	}
	if err := decodeAssignmentAuthor(&a, authorPayload); err != nil {
		return nil, false, err
	}
	if permissionErr := p.assignmentAllowed(ctx, tx, &a); permissionErr != nil {
		if permissionErr != ErrScopeConfirmation {
			return nil, false, permissionErr
		}
		if _, err := tx.ExecContext(ctx, `UPDATE runs SET status='failed',error='scope_confirmation_required',finished_at=now() WHERE id=$1`, a.ID); err != nil {
			return nil, false, err
		}
		return nil, true, nil
	}
	if a.Kind == "run" {
		a.Retest, err = lookupRetestTarget(ctx, tx, a.ID)
		if err != nil {
			return nil, false, err
		}
	}
	if allowed, err := p.checkQueuedAuthorIntent(intentContext(ctx, tx, a.WorkspaceID), tx, a.ID, a.Author); err != nil {
		return nil, false, err
	} else if !allowed {
		return nil, true, nil
	}
	if err := p.Nodes.BindLocalAttempt(ctx, tx, a.ID, managerID, a.AttemptID); err != nil {
		return nil, false, err
	}
	a.Status = "dispatched"
	return &a, false, nil
}

func decodeAssignmentAuthor(a *Assignment, payload string) error {
	if a.Kind != "author" {
		return nil
	}
	var input AuthorInput
	if json.Unmarshal([]byte(payload), &input) != nil || !ValidID(input.ConversationID) || input.BaseRevision < 1 {
		return fmt.Errorf("invalid author input snapshot")
	}
	if !validSkillFiles(input) {
		return fmt.Errorf("invalid author skill files snapshot")
	}
	if input.Budget != nil && (!validPrimaryBudget(*input.Budget, input.SkillID) || (input.Budget.effectiveMaxOutputTokens() > 8192 && (len(input.Skills) == 0 || input.Skills[0].ID != "module-authoring"))) {
		return fmt.Errorf("invalid author budget snapshot")
	}
	a.Author = &input
	return nil
}

func (p *Postgres) Acknowledge(ctx context.Context, managerID, runID, attemptID string) error {
	res, err := p.DB.ExecContext(ctx, `UPDATE runs SET acknowledged_at=COALESCE(acknowledged_at,now())
        WHERE id=$1 AND manager_id=$2 AND attempt_id=$3`, runID, managerID, attemptID)
	return affected(res, err)
}

func lockAttempt(ctx context.Context, tx *sql.Tx, managerID, runID, attemptID string) (string, error) {
	var status string
	err := tx.QueryRowContext(ctx, `SELECT status FROM runs WHERE id=$1 AND manager_id=$2 AND attempt_id=$3 FOR UPDATE`, runID, managerID, attemptID).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrConflict
	}
	return status, err
}

func (p *Postgres) AddEvent(ctx context.Context, managerID, runID, attemptID string, event Event) error {
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	status, err := lockAttempt(ctx, tx, managerID, runID, attemptID)
	if err != nil {
		return err
	}
	if Terminal(status) {
		return nil
	}
	if event.Kind == "log" {
		var kind string
		if err := tx.QueryRowContext(ctx, `SELECT kind FROM runs WHERE id=$1`, runID).Scan(&kind); err != nil {
			return err
		}
		if kind == workspaceLoginVerificationKind {
			return nil
		}
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO run_events(run_id,event_id,attempt_id,kind,message)
        VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, runID, event.EventID, attemptID, event.Kind, event.Message)
	if err != nil {
		return err
	}
	inserted, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if inserted > 0 && event.Kind == "started" {
		if _, err := tx.ExecContext(ctx, `UPDATE runs SET
            status=CASE WHEN status='dispatched' THEN 'running' ELSE status END,
            started_at=COALESCE(started_at,now()),acknowledged_at=COALESCE(acknowledged_at,now()) WHERE id=$1`, runID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (p *Postgres) Complete(ctx context.Context, managerID, runID, attemptID string, result Result) error {
	if !result.Valid() {
		return ErrInvalid
	}
	if handled, err := p.stageGatewayWorkerResult(ctx, managerID, runID, attemptID, result); handled || err != nil {
		return err
	}
	var kind, workspaceID string
	var testID *string
	if err := p.DB.QueryRowContext(ctx, `SELECT kind,test_id,workspace_id FROM runs WHERE id=$1 AND manager_id=$2 AND attempt_id=$3`,
		runID, managerID, attemptID).Scan(&kind, &testID, &workspaceID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrConflict
		}
		return err
	}
	if kind == "author" {
		if testID == nil {
			return p.completeWorkspaceAuthor(ctx, workspaceID, managerID, runID, attemptID, result)
		}
		return p.completeAuthor(ctx, *testID, managerID, runID, attemptID, result)
	}
	if kind == workspaceLoginVerificationKind {
		return p.completeWorkspaceLogin(ctx, workspaceID, managerID, runID, attemptID, result)
	}
	if len(result.LoginVerification) > 0 {
		return ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	status, err := lockAttempt(ctx, tx, managerID, runID, attemptID)
	if err != nil {
		return err
	}
	if Terminal(status) {
		if status != result.Status {
			return fmt.Errorf("%w: terminal result is immutable", ErrConflict)
		}
		return nil
	}
	if err := saveExecutionResult(ctx, tx, runID, attemptID, result); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if testID != nil {
		return refreshPlanOutcomes(ctx, p.DB, *testID)
	}
	return nil
}

func saveExecutionResult(ctx context.Context, tx *sql.Tx, runID, attemptID string, result Result) error {
	if result.Status == "succeeded" {
		var count int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM artifacts WHERE run_id=$1 AND attempt_id=$2 AND name IN ('report.html','results.json')`, runID, attemptID).Scan(&count); err != nil {
			return err
		}
		if count != 2 {
			return fmt.Errorf("%w: successful result requires report.html and results.json", ErrConflict)
		}
	}
	if (result.Status == "failed" || result.Status == "succeeded") && result.TargetOrigin != "" {
		assertion := ""
		if result.Status == "failed" && inspectionDigest.MatchString(result.Assertion) {
			assertion = result.Assertion
		}
		if _, err := tx.ExecContext(ctx, `UPDATE inspection_runs SET observed_target=true,
			observed_assertion=CASE WHEN expected_assertion=$3 THEN $3 END
			WHERE run_id=$1 AND target_origin=$2`, runID, result.TargetOrigin, assertion); err != nil {
			return err
		}
	}
	if result.Retest != nil && result.Retest.valid() {
		if _, err := tx.ExecContext(ctx, `UPDATE deployment_retests SET observation=$2
			WHERE run_id=$1 AND deployment_id=$3 AND artifact_revision=$4`, runID, jsonText(result.Retest),
			result.Retest.DeploymentID, result.Retest.ArtifactRevision); err != nil {
			return err
		}
	}
	// Result finalizes the Run, but heartbeat must confirm slot reclamation separately.
	if _, err := tx.ExecContext(ctx, `UPDATE runs SET status=$2,error=$3,finished_at=now(),
        acknowledged_at=COALESCE(acknowledged_at,now()) WHERE id=$1`, runID, result.Status, result.Error); err != nil {
		return err
	}
	return nil
}

func (p *Postgres) completeGatewayValidation(ctx context.Context, d gatewayDispatch, status string, finish func(*sql.Tx) error) error {
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	current, err := lockAttempt(ctx, tx, stringValue(d.manager), d.run, *d.hostAttempt)
	if err != nil {
		return err
	}
	if Terminal(current) {
		// The Manager has already reclaimed this attempt. Keep the terminal
		// outcome and settle its Corgi receipt in the same transaction.
		if err := finish(tx); err != nil {
			return err
		}
		return tx.Commit()
	}
	var payload []byte
	if err := tx.QueryRowContext(ctx, `SELECT worker_result_payload FROM gateway_author_dispatches
		WHERE run_id=$1 AND settled_at IS NULL FOR UPDATE`, d.run).Scan(&payload); err != nil {
		return err
	}
	var result Result
	if err := json.Unmarshal(payload, &result); err != nil {
		return err
	}
	if len(result.LoginVerification) != 0 || !result.Valid() {
		return ErrInvalid
	}
	if status == "succeeded" {
		allowed, err := gatewayActorAllowed(ctx, tx, d)
		if err != nil {
			return err
		}
		if !allowed || current == "cancelling" {
			status = "cancelled"
		}
	}
	if status != result.Status {
		result = Result{Status: status}
	}
	if err := saveExecutionResult(ctx, tx, d.run, *d.hostAttempt, result); err != nil {
		return err
	}
	if err := finish(tx); err != nil {
		return err
	}
	if d.test != nil {
		if err := refreshPlanOutcomes(ctx, tx, *d.test); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (p *Postgres) ReleaseSlots(ctx context.Context, managerID string, active []ActiveAttempt) error {
	runs, err := p.Nodes.ReleaseSlots(ctx, managerID, active)
	if err != nil {
		return err
	}
	return p.progressPlanWork(ctx, runs, nil)
}

func (p *Postgres) UploadAllowed(ctx context.Context, runID, attemptID, name string) error {
	var status, kind string
	var customReportEnabled bool
	err := p.DB.QueryRowContext(ctx, `SELECT status,kind,custom_report IS NOT NULL FROM runs WHERE id=$1 AND attempt_id=$2`, runID, attemptID).Scan(&status, &kind, &customReportEnabled)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrConflict
		}
		return err
	}
	if Terminal(status) {
		return fmt.Errorf("%w: run is terminal", ErrConflict)
	}
	if !runArtifactAllowed(kind, name, customReportEnabled) {
		return fmt.Errorf("%w: artifact name does not match run kind", ErrInvalid)
	}
	return nil
}

func (p *Postgres) SaveArtifact(ctx context.Context, a Artifact) error {
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var status, kind, primary string
	var customReportEnabled bool
	if err := tx.QueryRowContext(ctx, `SELECT status,kind,COALESCE(author_payload->>'skillId',''),custom_report IS NOT NULL FROM runs WHERE id=$1 AND attempt_id=$2 FOR UPDATE`, a.RunID, a.AttemptID).Scan(&status, &kind, &primary, &customReportEnabled); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrConflict
		}
		return err
	}
	if Terminal(status) {
		return ErrConflict
	}
	if !runArtifactAllowed(kind, a.Name, customReportEnabled) || a.Size < 0 || a.Size > runArtifactLimit(a.Name, kind, primary) {
		return fmt.Errorf("%w: invalid artifact for run kind", ErrInvalid)
	}
	var complete, pngs any
	if a.Name == customReportIndex {
		if a.customReportIndex == nil {
			return fmt.Errorf("%w: custom report index requires validated metadata", ErrInvalid)
		}
		complete, pngs = a.customReportIndex.complete, pq.Array(a.customReportIndex.pngs)
	}
	if isScreenshotArtifact(a.Name) {
		// The Run row remains locked, serializing the quota check with all uploads.
		// Exclude this name so an identical upload retry does not consume another slot.
		var count, total int64
		if err := tx.QueryRowContext(ctx, `SELECT count(*),COALESCE(sum(size_bytes),0) FROM artifacts
            WHERE run_id=$1 AND name ~ '^data/[0-9a-f]{40}[.]png$' AND name<>$2`, a.RunID, a.Name).Scan(&count, &total); err != nil {
			return err
		}
		if err := checkScreenshotQuota(count, total, a.Size); err != nil {
			return err
		}
	}
	if isEvidenceArtifact(a.Name) {
		var count, total int64
		if err := tx.QueryRowContext(ctx, `SELECT count(*),COALESCE(sum(size_bytes),0) FROM artifacts
            WHERE run_id=$1 AND name ~ '^data/[0-9a-f]{40}[.](zip|md)$' AND name<>$2`, a.RunID, a.Name).Scan(&count, &total); err != nil {
			return err
		}
		if err := checkEvidenceQuota(count, total, a.Size); err != nil {
			return err
		}
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO artifacts(run_id,name,attempt_id,storage_key,size_bytes,sha256,custom_report_index_complete,custom_report_index_pngs)
        VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT (run_id,name) DO UPDATE SET uploaded_at=artifacts.uploaded_at
        WHERE artifacts.attempt_id=EXCLUDED.attempt_id AND artifacts.sha256=EXCLUDED.sha256`,
		a.RunID, a.Name, a.AttemptID, a.StorageKey, a.Size, a.SHA256, complete, pngs)
	if err := affected(res, err); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE runs SET status='collecting' WHERE id=$1 AND status IN ('dispatched','running')`, a.RunID); err != nil {
		return err
	}
	return tx.Commit()
}

func (p *Postgres) Artifact(ctx context.Context, runID, name string) (Artifact, error) {
	a := Artifact{RunID: runID, Name: name}
	var kind string
	var customReportEnabled bool
	if err := p.DB.QueryRowContext(ctx, `SELECT kind,custom_report IS NOT NULL FROM runs WHERE id=$1`, runID).Scan(&kind, &customReportEnabled); err != nil {
		return a, dbError(err)
	}
	if !runArtifactAllowed(kind, name, customReportEnabled) {
		if customReportArtifactKind(name) != "" {
			return a, ErrNotFound
		}
		return a, fmt.Errorf("%w: artifact name does not match run kind", ErrInvalid)
	}
	err := p.DB.QueryRowContext(ctx, `SELECT a.attempt_id,a.storage_key,a.size_bytes,a.sha256 FROM artifacts a
        JOIN runs r ON r.id=a.run_id AND r.attempt_id=a.attempt_id WHERE a.run_id=$1 AND a.name=$2`, runID, name).
		Scan(&a.AttemptID, &a.StorageKey, &a.Size, &a.SHA256)
	return a, dbError(err)
}

func (p *Postgres) ListArtifacts(ctx context.Context, runID string) ([]ArtifactInfo, error) {
	// LEFT JOIN distinguishes an unknown Run from a known Run with no saved
	// attachments, and never returns another attempt's metadata or storage paths.
	rows, err := p.DB.QueryContext(ctx, `SELECT r.kind,r.custom_report IS NOT NULL,a.name,a.size_bytes FROM runs r
        LEFT JOIN artifacts a ON a.run_id=r.id AND a.attempt_id=r.attempt_id
        WHERE r.id=$1 ORDER BY a.name`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []ArtifactInfo{}
	found := false
	for rows.Next() {
		found = true
		var kind string
		var customReportEnabled bool
		var name sql.NullString
		var size sql.NullInt64
		if err := rows.Scan(&kind, &customReportEnabled, &name, &size); err != nil {
			return nil, err
		}
		if name.Valid && runArtifactAllowed(kind, name.String, customReportEnabled) {
			items = append(items, ArtifactInfo{Name: name.String, Kind: customReportArtifactKind(name.String), Size: size.Int64, ContentType: artifactContentType(name.String),
				URL: "/api/runs/" + runID + "/artifacts/" + name.String})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrNotFound
	}
	return items, nil
}

func affected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrConflict
	}
	return nil
}
