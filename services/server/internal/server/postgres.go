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
	"github.com/whippet/whippet/services/server/internal/node"
	"github.com/whippet/whippet/services/server/internal/run"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

type Postgres struct {
	*access.Service
	*WorkspaceService
	*TestcaseService
	accessRoles   workspaceRoleStore
	accessTokens  tokenStateStore
	accessAudits  transactionAuditAppender
	AuthorIntent  AuthorIntentGate
	NewTestReview NewTestReviewGate
	DB            *sql.DB
	*RunService
	Artifacts ArtifactStorage
	Nodes     *node.Service
	gateway   *gatewayIntegration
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

func (p *Postgres) AssignmentStates(ctx context.Context, managerID string) ([]assignmentState, error) {
	if err := p.rejectUnsafeWork(ctx); err != nil {
		return nil, err
	}
	checks, err := p.RunService.AssignmentScopes(ctx, managerID)
	if err != nil {
		return nil, err
	}
	states := make([]assignmentState, 0, len(checks))
	for _, c := range checks {
		if !Terminal(c.State.Status) && c.State.Status != "cancelling" {
			a := Assignment{Run: Run{ID: c.State.RunID, Kind: c.Kind, WorkspaceID: c.WorkspaceID, ScriptOrigin: c.Origin, Status: c.State.Status, ScopeProposalID: c.ProposalID},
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
	a, err := scanAssignmentPayload(p.RunService.DispatchRow(ctx, managerID, state), managerID)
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
	rows, err := p.RunService.AssignmentRows(ctx, managerID)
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
	if err := row.Scan(&a.ID, &a.Status, &a.AttemptID, &a.Script, &a.TimeoutMS, &a.Acked, &a.Kind, &authorPayload, &settings, &a.WorkspaceID, &a.TestID, &scope, &a.ScriptOrigin, &a.AuthorizationRevision, &a.ScopeProposalID, &files, &bundleHash, &metadata, &a.archiveStatus, &a.Gateway, &gatewayAuthor, &a.VersionID, &a.DraftRevision, &customReport); err != nil {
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
	if err := p.RunService.CancelUnsafeAttempt(ctx, a.ID, a.AttemptID); err != nil {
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
	err := p.RunService.QueuedLocalRun(ctx, tx, workspaces, p.ReadyForWorkspaceLogin(), customReportAllowed).Scan(
		&a.ID, &a.Script, &a.TimeoutMS, &a.Kind, &authorPayload, &settings, &a.WorkspaceID, &a.TestID,
		&context, &a.ScriptOrigin, &a.AuthorizationRevision, &a.ScopeProposalID, &files, &bundleHash,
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
		if err := run.FailUnsafeQueuedRun(ctx, tx, a.ID); err != nil {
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
	if err := p.RunService.BindLocalAttempt(ctx, tx, a.ID, managerID, a.AttemptID); err != nil {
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

func (p *Postgres) completeGatewayValidation(ctx context.Context, d gatewayDispatch, status string, finish func(*sql.Tx) error) error {
	return p.RunService.CompleteGatewayValidation(ctx, stringValue(d.manager), d.run, *d.hostAttempt, d.test, status, run.GatewayValidationHooks{
		LoadResult: func(tx *sql.Tx) ([]byte, error) {
			var payload []byte
			err := tx.QueryRowContext(ctx, `SELECT worker_result_payload FROM gateway_author_dispatches
        WHERE run_id=$1 AND settled_at IS NULL FOR UPDATE`, d.run).Scan(&payload)
			return payload, err
		},
		ActorAllowed: func(tx *sql.Tx) (bool, error) { return gatewayActorAllowed(ctx, tx, d) },
		Finish:       finish,
		RefreshPlan:  func(tx *sql.Tx, testID string) error { return refreshPlanOutcomes(ctx, tx, testID) },
	})
}

func (p *Postgres) ReleaseSlots(ctx context.Context, managerID string, active []ActiveAttempt) error {
	runs, err := p.Nodes.ReleaseSlots(ctx, managerID, active)
	if err != nil {
		return err
	}
	return p.progressPlanWork(ctx, runs, nil)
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
