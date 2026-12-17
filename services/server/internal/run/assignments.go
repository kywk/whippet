package run

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/lib/pq"
	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/node"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

type Assignment struct {
	Gateway bool
	// Managed is a direct-source author attempt claimed by a local Manager.
	Managed           bool
	LoginVerification *workspace.LoginVerification
	archiveStatus     workspace.ArchiveStatus
	Retest            *RetestTarget
	Files             []RunFile
	ModuleABI         *core.ModuleABI
	CustomReport      *CustomReportSettings
	Run
	ManagerID string
	AttemptID string
	Script    string
	TimeoutMS int
	Acked     bool
	Author    *author.AuthorInput
}

type assignmentWorkspaces interface {
	CheckAssignment(context.Context, core.QueryDB, workspace.AssignmentScope) (*workspace.LoginVerification, error)
	ReadyForWorkspaceLogin() bool
}

type queuedAuthor interface {
	CheckQueuedAuthorIntent(context.Context, *sql.Tx, string, *author.AuthorInput) (bool, error)
}

// AssignmentService reads and reauthorizes the snapshots sent to Managers.
type AssignmentService struct {
	store
	workspaces assignmentWorkspaces
	authoring  queuedAuthor
}

func NewAssignmentService(db *sql.DB, workspaces assignmentWorkspaces, authoring queuedAuthor) *AssignmentService {
	return &AssignmentService{store: store{db: db}, workspaces: workspaces, authoring: authoring}
}

func (p *AssignmentService) AssignmentStates(ctx context.Context, managerID string) ([]node.AssignmentState, error) {
	checks, err := p.store.AssignmentScopes(ctx, managerID)
	if err != nil {
		return nil, err
	}
	states := make([]node.AssignmentState, 0, len(checks))
	for _, c := range checks {
		if !core.Terminal(c.State.Status) && c.State.Status != "cancelling" {
			a := Assignment{Run: Run{ID: c.State.RunID, Kind: c.Kind, WorkspaceID: c.WorkspaceID, ScriptOrigin: c.Origin, Status: c.State.Status, ScopeProposalID: c.ProposalID},
				AttemptID: c.State.AttemptID, ManagerID: managerID, Acked: c.State.Acked}
			a.WorkspaceContext, err = workspace.DecodeContext(c.WorkspaceContext)
			if err != nil {
				return nil, err
			}
			if len(c.Tools) != 0 {
				a.Author = &author.AuthorInput{}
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

func (p *AssignmentService) DispatchAssignment(ctx context.Context, managerID string, state node.AssignmentState) (*Assignment, error) {
	a, err := scanAssignmentPayload(p.store.DispatchRow(ctx, managerID, state), managerID)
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

func (p *AssignmentService) Assignments(ctx context.Context, managerID string) ([]Assignment, error) {
	rows, err := p.store.AssignmentRows(ctx, managerID)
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
	if err := row.Scan(&a.ID, &a.Status, &a.AttemptID, &a.Script, &a.TimeoutMS, &a.Acked, &a.Kind, &authorPayload, &settings, &a.WorkspaceID, &a.TestID, &scope, &a.ScriptOrigin, &a.AuthorizationRevision, &a.ScopeProposalID, &files, &bundleHash, &metadata, &a.archiveStatus, &a.Gateway, &gatewayAuthor, &a.VersionID, &a.DraftRevision, &customReport, &a.Managed); err != nil {
		return a, err
	}
	var err error
	a.CustomReport, err = DecodeCustomReport(customReport)
	if err != nil {
		return a, err
	}
	a.CustomReportEnabled = a.CustomReport != nil
	a.WorkspaceSettings, err = workspace.DecodeSettings(settings)
	if err != nil {
		return a, err
	}
	a.WorkspaceContext, err = workspace.DecodeContext(scope)
	if err != nil {
		return a, err
	}
	bundle, err := DecodeBundle(files, metadata, bundleHash, a.Script, a.ScriptOrigin, author.ValidateModuleArguments)
	if err != nil {
		return a, err
	}
	if bundle != nil {
		a.Files = bundle.Files
		if bundle.Module != nil && (a.Kind == "run" || a.Kind == "validation") {
			a.ModuleABI = &core.ModuleABI{Slug: bundle.Module.Slug, ExportName: bundle.Module.ExportName}
		}
	}
	if err := DecodeAssignmentAuthor(&a, authorPayload); err != nil {
		return a, err
	}
	return a, author.DecodeGatewayAuthorSnapshot(a.Author, gatewayAuthor)
}

func (p *AssignmentService) prepareAssignmentReplay(ctx context.Context, a *Assignment) error {
	if a.Kind == "run" {
		var err error
		a.Retest, err = LookupRetestTarget(ctx, p.db, a.ID)
		if err != nil {
			return err
		}
	}
	return p.revalidateAssignment(ctx, a)
}

func (p *AssignmentService) revalidateAssignment(ctx context.Context, a *Assignment) error {
	err := p.CheckAssignment(ctx, p.db, a)
	if err != workspace.ErrScopeConfirmation {
		return err
	}
	if err := p.store.CancelUnsafeAttempt(ctx, a.ID, a.AttemptID); err != nil {
		return err
	}
	if !core.Terminal(a.Status) {
		a.Status = "cancelling"
	}
	return nil
}

func (p *AssignmentService) ClaimManagedRun(ctx context.Context, tx *sql.Tx, managerID string, workspaces pq.StringArray, caps node.ClaimCaps) (*Assignment, bool, error) {
	a := Assignment{ManagerID: managerID, AttemptID: core.NewID()}
	var authorPayload string
	var settings, context, files, metadata, customReport, overlay []byte
	var bundleHash *string
	err := p.store.QueuedLocalRun(ctx, tx, workspaces, p.workspaces.ReadyForWorkspaceLogin(), caps.CustomReport, caps.ManagedAuthor).Scan(
		&a.ID, &a.Script, &a.TimeoutMS, &a.Kind, &authorPayload, &settings, &a.WorkspaceID, &a.TestID,
		&context, &a.ScriptOrigin, &a.AuthorizationRevision, &a.ScopeProposalID, &files, &bundleHash,
		&metadata, &a.VersionID, &a.DraftRevision, &customReport, &a.Managed, &overlay,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	a.CustomReport, err = DecodeCustomReport(customReport)
	if err != nil {
		return nil, false, err
	}
	a.CustomReportEnabled = a.CustomReport != nil
	a.WorkspaceSettings, err = workspace.DecodeSettings(settings)
	if err == nil {
		a.WorkspaceContext, err = workspace.DecodeContext(context)
	}
	if err != nil {
		return nil, false, err
	}
	bundle, err := DecodeBundle(files, metadata, bundleHash, a.Script, a.ScriptOrigin, author.ValidateModuleArguments)
	if err != nil {
		return nil, false, err
	}
	if bundle != nil {
		a.Files = bundle.Files
		if bundle.Module != nil && (a.Kind == "run" || a.Kind == "validation") {
			a.ModuleABI = &core.ModuleABI{Slug: bundle.Module.Slug, ExportName: bundle.Module.ExportName}
		}
	}
	if err := DecodeAssignmentAuthor(&a, authorPayload); err != nil {
		return nil, false, err
	}
	if a.Managed {
		if err := author.DecodeGatewayAuthorSnapshot(a.Author, overlay); err != nil {
			return nil, false, err
		}
	}
	if permissionErr := p.CheckAssignment(ctx, tx, &a); permissionErr != nil {
		if permissionErr != workspace.ErrScopeConfirmation {
			return nil, false, permissionErr
		}
		if err := FailUnsafeQueuedRun(ctx, tx, a.ID); err != nil {
			return nil, false, err
		}
		return nil, true, nil
	}
	if a.Kind == "run" {
		a.Retest, err = LookupRetestTarget(ctx, tx, a.ID)
		if err != nil {
			return nil, false, err
		}
	}
	if allowed, err := p.authoring.CheckQueuedAuthorIntent(author.IntentContext(ctx, tx, a.WorkspaceID), tx, a.ID, a.Author); err != nil {
		return nil, false, err
	} else if !allowed {
		return nil, true, nil
	}
	if err := p.store.BindLocalAttempt(ctx, tx, a.ID, managerID, a.AttemptID); err != nil {
		return nil, false, err
	}
	a.Status = "dispatched"
	return &a, false, nil
}

func DecodeAssignmentAuthor(a *Assignment, payload string) error {
	if a.Kind != "author" {
		return nil
	}

	input, err := author.DecodeAssignment(payload)
	if err != nil {
		return err
	}
	a.Author = input
	return nil
}

func (p *AssignmentService) CheckAssignment(ctx context.Context, q core.QueryDB, a *Assignment) error {
	login, err := p.workspaces.CheckAssignment(ctx, q, workspace.AssignmentScope{
		ID: a.ID, Kind: a.Kind, Status: a.Status, WorkspaceID: a.WorkspaceID,
		Acked: a.Acked, UsesBrowserTools: author.HasBrowserTools(a.Author), ScriptOrigin: a.ScriptOrigin,
		WorkspaceContext: a.WorkspaceContext, ScopeProposalID: a.ScopeProposalID,
	})
	if login != nil {
		a.LoginVerification = login
	}
	return err
}

func CanDispatch(a Assignment) bool {
	return workspace.CanDispatch(a.Gateway, a.archiveStatus, a.Kind, a.ScriptOrigin, a.WorkspaceContext, author.HasBrowserTools(a.Author))
}
