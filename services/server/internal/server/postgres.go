package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/lib/pq"
	"github.com/whippet/whippet/services/server/migrations"
)

type Postgres struct {
	AuthorIntent          AuthorIntentGate
	NewTestReview         NewTestReviewGate
	DB                    *sql.DB
	Artifacts             ArtifactStorage
	Secrets               *SecretVault
	CredentialTLS         bool
	WorkspaceLoginEnabled bool
	nodeConnections       sync.Map
	gateway               *gatewayIntegration
}

// Migrate serializes startup migrations and records each file in the same transaction.
func (p *Postgres) Migrate(ctx context.Context) error {
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(81742601)`); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return err
	}
	entries, err := migrations.Files.ReadDir(".")
	if err != nil {
		return err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		var applied bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE name=$1)`, entry.Name()).Scan(&applied); err != nil {
			return err
		}
		if applied {
			continue
		}
		body, readErr := migrations.Files.ReadFile(entry.Name())
		if readErr != nil {
			return readErr
		}
		if _, err = tx.ExecContext(ctx, string(body)); err != nil {
			return fmt.Errorf("migration %s: %w", entry.Name(), err)
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO schema_migrations(name) VALUES ($1)`, entry.Name()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (p *Postgres) Ping(ctx context.Context) error { return p.DB.PingContext(ctx) }

const testColumns = `id,workspace_id,name,
 COALESCE((SELECT n.description_override FROM test_version_notes n WHERE n.version_id=tests.published_version_id),description),
 published_version_id,kind,slug,deleted_at IS NOT NULL AND archived_at IS NULL,archived_at IS NOT NULL,
 COALESCE(tags,'null'::jsonb),metadata_revision,
 (SELECT json_build_object('id',e.id,'status',e.status,'draftRevision',d.current_revision,'updatedAt',d.updated_at)
  FROM editing_sessions e JOIN drafts d ON d.editing_session_id=e.id
  WHERE e.test_id=tests.id AND e.status IN ('active','discarding'))`

type scanner interface{ Scan(...any) error }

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

const archiveProgressEventID = "server:workspace_archiving"

const runProgressEvents = `COALESCE((SELECT jsonb_agg(e.message ORDER BY e.created_at) FROM run_events e
 WHERE e.run_id=r.id AND e.attempt_id=r.attempt_id AND e.kind='log' AND (r.kind='author' OR e.event_id='` + archiveProgressEventID + `')),'[]'::jsonb)`

const runAuthorRepliedOnly = `CASE WHEN r.kind='author' AND r.status='succeeded' AND r.author_partial IS NULL AND COALESCE(r.author_payload->>'skillId','test-author')='test-author'
    THEN EXISTS(SELECT 1 FROM editing_sessions s JOIN messages m ON m.conversation_id=s.conversation_id
        WHERE s.id=r.editing_session_id AND m.run_id=r.id AND m.role='assistant'
          AND m.applied_revision IS NULL AND m.proposed_script IS NULL AND m.validation_run_id IS NULL)
    ELSE false END`

const runSummaryColumns = `r.id,r.test_id,r.status,r.created_at,r.started_at,r.finished_at,r.error,` + runReportURL + `,
    r.kind,r.draft_revision,r.version_id,r.editing_session_id,r.workspace_id,` + runAuthorMode + `,
    r.script_origin,r.author_engine,` + runAuthorRepliedOnly + `,COALESCE((SELECT l.report_url FROM inspection_report_links l WHERE l.run_id=r.id AND l.attempt_id=r.attempt_id),''),
    (SELECT b.agent_id FROM site_ai_run_bindings b WHERE b.run_id=r.id),whippet_team_run_view(r.id,r.team_mode),
    r.custom_report IS NOT NULL,
    r.custom_report IS NOT NULL AND EXISTS(SELECT FROM artifacts a WHERE a.run_id=r.id AND a.attempt_id=r.attempt_id AND a.name='` + customReportHTML + `'),
	` + runCustomReportIndexStatus + `,
	CASE WHEN r.status='queued' THEN COALESCE((SELECT g.last_reason_code FROM gateway_author_dispatches g WHERE g.run_id=r.id),'') ELSE '' END`

const runColumns = runSummaryColumns + `,r.workspace_settings,r.workspace_context,r.authorization_revision,r.scope_proposal_id,
    CASE WHEN r.attempt_id IS NOT NULL THEN ` + runProgressEvents + ` ELSE '[]'::jsonb END,
    COALESCE(r.author_partial,'null'::jsonb)`

func scanRunFields(row scanner, r *Run, extra ...any) error {
	var team []byte
	var reportHTML bool
	var reportIndex string
	fields := []any{&r.ID, &r.TestID, &r.Status, &r.CreatedAt, &r.StartedAt, &r.FinishedAt, &r.Error, &r.ReportURL,
		&r.Kind, &r.DraftRevision, &r.VersionID, &r.EditingSessionID, &r.WorkspaceID, &r.AuthorMode,
		&r.ScriptOrigin, &r.AuthorEngine, &r.AuthorRepliedOnly, &r.FeedbackReportURL, &r.AgentID, &team,
		&r.CustomReportEnabled, &reportHTML, &reportIndex, &r.GatewayReasonCode}
	if err := row.Scan(append(fields, extra...)...); err != nil {
		return dbError(err)
	}
	r.CreatedAt = r.CreatedAt.UTC()
	r.setCustomReportStatus(reportHTML, reportIndex)
	if team != nil {
		return json.Unmarshal(team, &r.Team)
	}
	return nil
}

func scanRun(row scanner) (Run, error) {
	var r Run
	var settings, workspaceContext, progressEvents, partial []byte
	if err := scanRunFields(row, &r, &settings, &workspaceContext, &r.authorizationRevision, &r.scopeProposalID, &progressEvents, &partial); err != nil {
		return r, err
	}
	var err error
	r.WorkspaceSettings, err = decodeSettings(settings)
	if err == nil {
		r.WorkspaceContext, err = decodeWorkspaceContext(workspaceContext)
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
	w, err := workspaceForTest(ctx, tx, testID)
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
	if v.ScriptOrigin == "legacy" && (snapshot == nil || snapshot.Config == nil) {
		snapshot, _ = selectedContext(w, false)
	}
	if extension != nil && (!confirmedCanonical(w) || !extension.matches(w.ID, v.ID, v.WorkspaceContext)) {
		return Run{}, ErrConflict
	}
	auth, proposal, err := executionBinding(w, origin, snapshot)
	if err != nil {
		return Run{}, err
	}
	id := NewID()
	if _, err = tx.ExecContext(ctx, `INSERT INTO runs(id,test_id,workspace_id,version_id,script_snapshot,script_hash,timeout_ms,workspace_settings,workspace_context,script_origin,authorization_revision,scope_proposal_id,files_snapshot,bundle_hash,bundle_metadata,team_mode,custom_report)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,CASE WHEN $16 THEN whippet_team_route($3,'run','builtin') END,$17)`, id, testID, w.ID, v.ID, script, scriptHash(script), v.WorkspaceSettings.TimeoutMS, settingsJSON(v.WorkspaceSettings), jsonText(snapshot), origin, auth, proposal, files, bundleHash, metadata, extension == nil, customReport); err != nil {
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
	var teamMode *string
	var gateway bool
	if err := tx.QueryRowContext(ctx, `SELECT workspace_id,kind,team_mode,EXISTS(SELECT FROM gateway_author_dispatches WHERE run_id=runs.id) FROM runs WHERE id=$1`, id).Scan(&workspace, &kind, &teamMode, &gateway); err != nil {
		return Run{}, dbError(err)
	}
	if err := authorizeWorkspace(ctx, workspace); err != nil {
		return Run{}, err
	}
	if kind == workspaceLoginVerificationKind {
		if _, _, err := lockWorkspaceSettings(ctx, tx, workspace); err != nil {
			return Run{}, err
		}
	} else if _, err := lockWorkspaceWorkStatus(ctx, tx, workspace); err != nil {
		return Run{}, err
	}
	if teamMode != nil {
		run, err := p.cancelTeamRunInTx(ctx, tx, id, workspace)
		if err != nil {
			return run, err
		}
		return run, tx.Commit()
	}
	if _, err := tx.ExecContext(ctx, `UPDATE external_author_claims SET state='cancelled' WHERE run_id=$1 AND state='active'`, id); err != nil {
		return Run{}, err
	}
	changed, err := tx.ExecContext(ctx, `UPDATE runs SET
		status=CASE WHEN NOT $2 AND (status='queued' OR author_engine='external') THEN 'cancelled' ELSE 'cancelling' END,
		finished_at=CASE WHEN NOT $2 AND (status='queued' OR author_engine='external') THEN now() ELSE finished_at END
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
		if err := entry.record(ctx, tx, "succeeded", nil); err != nil {
			return Run{}, err
		}
	}
	run, err := scanRun(tx.QueryRowContext(ctx, `SELECT `+runColumns+` FROM runs r WHERE r.id=$1`, id))
	if err != nil {
		return run, err
	}
	return run, tx.Commit()
}

func (p *Postgres) RegisterManager(ctx context.Context, id string, capacity int) error {
	res, err := p.DB.ExecContext(ctx, `INSERT INTO managers(id,capacity,legacy_node,legacy_allowed)
 VALUES($1,$2,true,true) ON CONFLICT (legacy_node) WHERE legacy_node DO UPDATE
 SET capacity=EXCLUDED.capacity,last_seen_at=now() WHERE managers.id=EXCLUDED.id AND managers.legacy_allowed`, id, capacity)
	var pg *pq.Error
	if errors.As(err, &pg) && pg.Code == "23505" {
		return ErrConflict
	}
	return affected(res, err)
}

func (p *Postgres) AssignmentStates(ctx context.Context, managerID string) ([]assignmentState, error) {
	if err := p.rejectUnsafeWork(ctx); err != nil {
		return nil, err
	}
	// Read only the frozen scope and tool names needed to reauthorize in-flight work.
	rows, err := p.DB.QueryContext(ctx, `SELECT r.id,r.attempt_id,r.status,r.acknowledged_at IS NOT NULL,
 EXISTS(SELECT FROM team_dispatches d WHERE d.run_id=r.id AND d.attempt_id=r.attempt_id),
 r.kind,r.workspace_id,r.script_origin,r.scope_proposal_id,
 CASE WHEN r.status IN ('dispatched','running','collecting') THEN r.workspace_context END,
 CASE WHEN r.kind='author' AND r.status IN ('dispatched','running','collecting') THEN r.author_payload->'allowedTools' END
 FROM runs r WHERE r.manager_id=$1 AND NOT r.slot_released ORDER BY r.queue_seq`, managerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type scopeCheck struct {
		state                     assignmentState
		kind, workspaceID, origin string
		proposalID                *string
		workspaceContext, tools   []byte
	}
	var checks []scopeCheck
	for rows.Next() {
		var c scopeCheck
		if err := rows.Scan(&c.state.RunID, &c.state.AttemptID, &c.state.Status, &c.state.Acked, &c.state.Managed,
			&c.kind, &c.workspaceID, &c.origin, &c.proposalID, &c.workspaceContext, &c.tools); err != nil {
			return nil, err
		}
		checks = append(checks, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	states := make([]assignmentState, 0, len(checks))
	for _, c := range checks {
		if !Terminal(c.state.Status) && c.state.Status != "cancelling" {
			a := Assignment{Run: Run{ID: c.state.RunID, Kind: c.kind, WorkspaceID: c.workspaceID, ScriptOrigin: c.origin, Status: c.state.Status, scopeProposalID: c.proposalID},
				AttemptID: c.state.AttemptID, ManagerID: managerID, Acked: c.state.Acked}
			a.WorkspaceContext, err = decodeWorkspaceContext(c.workspaceContext)
			if err != nil {
				return nil, err
			}
			if len(c.tools) != 0 {
				a.Author = &AuthorInput{}
				if err := json.Unmarshal(c.tools, &a.Author.AllowedTools); err != nil {
					return nil, err
				}
			}
			if err := p.revalidateAssignment(ctx, &a); err != nil {
				return nil, err
			}
			c.state.Status = a.Status
		}
		states = append(states, c.state)
	}
	return states, nil
}

const assignmentPayloadSelect = `SELECT r.id,r.status,r.attempt_id,r.script_snapshot,r.timeout_ms,r.acknowledged_at IS NOT NULL,r.kind,COALESCE(r.author_payload::text,''),r.workspace_settings,r.workspace_id,r.test_id,r.workspace_context,r.script_origin,r.authorization_revision,r.scope_proposal_id,r.files_snapshot,r.bundle_hash,r.bundle_metadata,w.archive_status,b.agent_id,b.secret_version,g.run_id IS NOT NULL,g.author_snapshot,
 CASE WHEN td.id IS NOT NULL THEN jsonb_build_object('supervisorId',td.supervisor_id,'workerId',td.worker_id,'workspaceId',td.workspace_id,'assignmentVersion',td.assignment_version) END,
 r.version_id,r.draft_revision,r.custom_report
        FROM runs r JOIN workspaces w ON w.id=r.workspace_id LEFT JOIN site_ai_run_bindings b ON b.run_id=r.id
        LEFT JOIN gateway_author_dispatches g ON g.run_id=r.id AND g.workspace_id=r.workspace_id
        LEFT JOIN team_dispatches td ON td.run_id=r.id AND td.attempt_id=r.attempt_id
        WHERE r.manager_id=$1 AND NOT r.slot_released`

func (p *Postgres) DispatchAssignment(ctx context.Context, managerID string, state assignmentState) (*Assignment, error) {
	a, err := scanAssignmentPayload(p.DB.QueryRowContext(ctx, assignmentPayloadSelect+`
 AND r.id=$2 AND r.attempt_id=$3 AND r.status=$4 AND r.acknowledged_at IS NULL`, managerID, state.RunID, state.AttemptID, state.Status), managerID)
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
	rows, err := p.DB.QueryContext(ctx, assignmentPayloadSelect+` ORDER BY r.queue_seq`, managerID)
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
	var settings, scope, files, metadata, gatewayAuthor, team, customReport []byte
	var bundleHash *string
	var secretVersion *int
	if err := row.Scan(&a.ID, &a.Status, &a.AttemptID, &a.Script, &a.TimeoutMS, &a.Acked, &a.Kind, &authorPayload, &settings, &a.WorkspaceID, &a.TestID, &scope, &a.ScriptOrigin, &a.authorizationRevision, &a.scopeProposalID, &files, &bundleHash, &metadata, &a.archiveStatus, &a.AgentID, &secretVersion, &a.Gateway, &gatewayAuthor, &team, &a.VersionID, &a.DraftRevision, &customReport); err != nil {
		return a, err
	}
	if team != nil {
		if err := json.Unmarshal(team, &a.Team); err != nil {
			return a, err
		}
	}
	siteAIAssignmentCredential(&a, secretVersion)
	var err error
	a.CustomReport, err = decodeCustomReport(customReport)
	if err != nil {
		return a, err
	}
	a.CustomReportEnabled = a.CustomReport != nil
	a.WorkspaceSettings, err = decodeSettings(settings)
	if err != nil {
		return a, err
	}
	a.WorkspaceContext, err = decodeWorkspaceContext(scope)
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

func (p *Postgres) Claim(ctx context.Context, managerID string, capacity int) (*Assignment, error) {
	if err := p.rejectUnsafeWork(ctx); err != nil {
		return nil, err
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// Lock candidate workspaces before the Manager and Run. A workspace
	// already being archived can be skipped without blocking other work.
	var workspaces pq.StringArray
	if err := tx.QueryRowContext(ctx, `SELECT ARRAY(
 SELECT w.id::text FROM workspaces w WHERE w.archive_status='active'
 AND EXISTS (SELECT FROM runs r WHERE r.workspace_id=w.id AND r.status='queued' AND r.author_engine='builtin' AND r.team_mode IS NULL
 AND NOT EXISTS(SELECT FROM gateway_author_dispatches g WHERE g.run_id=r.id))
 ORDER BY w.id FOR SHARE OF w SKIP LOCKED
)`).Scan(&workspaces); err != nil {
		return nil, err
	}
	manager, err := readSiteAIManager(ctx, tx, managerID, true)
	if err != nil {
		return nil, err
	}
	if manager.Control != "enabled" {
		return nil, nil
	}
	assigned := make(pq.StringArray, 0, len(workspaces))
	for _, workspace := range workspaces {
		if manager.allows(workspace) {
			assigned = append(assigned, workspace)
		}
	}
	conn := p.nodeConnection(managerID)
	occupied, err := siteAIManagerOccupancy(ctx, tx, managerID)
	if err != nil {
		return nil, err
	}
	if conn.available(min(manager.Capacity, capacity), occupied) == 0 || len(assigned) == 0 {
		return nil, nil
	}
	for {
		assignment, retry, err := p.claimManagedRun(ctx, tx, managerID, assigned, conn, nil)
		if err != nil {
			return nil, err
		}
		if !retry {
			return assignment, tx.Commit()
		}
	}
}

func (p *Postgres) claimManagedRun(ctx context.Context, tx *sql.Tx, managerID string, workspaces pq.StringArray, conn siteAIConnectionView, runID *string) (*Assignment, bool, error) {
	a := Assignment{ManagerID: managerID, AttemptID: NewID()}
	var authorPayload string
	var settings, context, files, metadata, customReport []byte
	var bundleHash *string
	var secretVersion *int
	var advertised SiteAIManagerCapabilities
	if conn.Capabilities != nil {
		advertised = *conn.Capabilities
	}
	err := tx.QueryRowContext(ctx, `SELECT r.id,r.script_snapshot,r.timeout_ms,r.kind,COALESCE(r.author_payload::text,''),r.workspace_settings,r.workspace_id,r.test_id,r.workspace_context,r.script_origin,r.authorization_revision,r.scope_proposal_id,r.files_snapshot,r.bundle_hash,r.bundle_metadata,b.agent_id,b.secret_version,r.version_id,r.draft_revision,r.custom_report
        FROM runs r LEFT JOIN site_ai_run_bindings b ON b.run_id=r.id LEFT JOIN site_ai_agents ag ON ag.id=b.agent_id
        WHERE r.status='queued' AND r.author_engine='builtin' AND r.workspace_id=ANY($1::uuid[])
        AND NOT EXISTS(SELECT FROM gateway_author_dispatches g WHERE g.run_id=r.id)
        AND (CASE WHEN $8::uuid IS NULL THEN r.team_mode IS NULL ELSE r.id=$8 AND r.team_mode='managed' END)
        AND (r.kind<>'workspace_login_verification' OR $7)
		AND (r.custom_report IS NULL OR $9)
        AND (b.run_id IS NULL OR ($2 AND ag.status='ready' AND ag.key_configured AND ag.key_version=b.secret_version
          AND ag.verified_manager_id=$3 AND ag.verified_worker_revision=$4 AND ag.engine=ANY($5::text[])
          AND r.author_payload->>'skillId'=ANY(ag.verified_skills) AND r.author_payload->>'skillId'=ANY($6::text[])))
        ORDER BY r.queue_seq FOR UPDATE OF r SKIP LOCKED LIMIT 1`, workspaces, conn.online(time.Now()) && conn.Nonce != "", managerID, advertised.WorkerRevision,
		pq.Array(advertised.Engines), pq.Array(advertised.Skills), p.readyForWorkspaceLogin(), runID, conn.supportsCustomReport()).Scan(&a.ID, &a.Script, &a.TimeoutMS, &a.Kind, &authorPayload, &settings, &a.WorkspaceID, &a.TestID, &context, &a.ScriptOrigin, &a.authorizationRevision, &a.scopeProposalID, &files, &bundleHash, &metadata, &a.AgentID, &secretVersion, &a.VersionID, &a.DraftRevision, &customReport)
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
	siteAIAssignmentCredential(&a, secretVersion)
	a.WorkspaceSettings, err = decodeSettings(settings)
	if err == nil {
		a.WorkspaceContext, err = decodeWorkspaceContext(context)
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
	if _, err := tx.ExecContext(ctx, `UPDATE runs SET status='dispatched',manager_id=$2,attempt_id=$3,slot_released=false,
 login_attempt_deadline=CASE WHEN kind='workspace_login_verification' THEN now()+timeout_ms * interval '1 millisecond' END WHERE id=$1`, a.ID, managerID, a.AttemptID); err != nil {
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
	if handled, err := finishManagedTeamCancellation(ctx, tx, runID, attemptID, status, result); err != nil {
		return err
	} else if handled {
		return tx.Commit()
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
	runs, err := p.releaseSlots(ctx, managerID, active)
	if err != nil {
		return err
	}
	return p.progressPlanWork(ctx, runs, nil)
}

func (p *Postgres) releaseSlots(ctx context.Context, managerID string, active []ActiveAttempt) ([]string, error) {
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE managers SET last_seen_at=now() WHERE id=$1`, managerID); err != nil {
		return nil, err
	}
	// Only terminal runs absent from the authoritative active list can free a slot.
	query := `WITH reclaimed AS (UPDATE runs SET slot_released=true WHERE manager_id=$1 AND NOT slot_released
        AND status IN ('succeeded','failed','cancelled','timed_out','interrupted')
		AND NOT EXISTS(SELECT FROM gateway_author_dispatches g WHERE g.run_id=runs.id AND g.settled_at IS NULL)
        AND NOT EXISTS(SELECT FROM team_dispatches d WHERE d.attempt_id=runs.attempt_id AND d.reason='outcome_unknown')`
	args := []any{managerID}
	for _, a := range active {
		args = append(args, a.RunID, a.AttemptID)
		query += fmt.Sprintf(" AND NOT (id=$%d AND attempt_id=$%d)", len(args)-1, len(args))
	}
	var runs pq.StringArray
	if err := tx.QueryRowContext(ctx, query+` RETURNING id) SELECT ARRAY(SELECT id::text FROM reclaimed)`, args...).Scan(&runs); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return runs, nil
}

func (p *Postgres) UploadAllowed(ctx context.Context, runID, attemptID, name string) error {
	var status, kind string
	var mode *string
	var customReportEnabled bool
	err := p.DB.QueryRowContext(ctx, `SELECT status,kind,team_mode,custom_report IS NOT NULL FROM runs WHERE id=$1 AND attempt_id=$2`, runID, attemptID).Scan(&status, &kind, &mode, &customReportEnabled)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrConflict
		}
		return err
	}
	if Terminal(status) || mode != nil && status == "cancelling" {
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
	var mode *string
	var customReportEnabled bool
	if err := tx.QueryRowContext(ctx, `SELECT status,kind,COALESCE(author_payload->>'skillId',''),team_mode,custom_report IS NOT NULL FROM runs WHERE id=$1 AND attempt_id=$2 FOR UPDATE`, a.RunID, a.AttemptID).Scan(&status, &kind, &primary, &mode, &customReportEnabled); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrConflict
		}
		return err
	}
	if Terminal(status) || mode != nil && status == "cancelling" {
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

func dbError(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}
