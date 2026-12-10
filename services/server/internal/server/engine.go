package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/node"
)

type (
	Peer             = node.Peer
	Session          = node.Session
	NodeCapabilities = node.Capabilities
	assignmentState  = node.AssignmentState
	nodePrincipal    = node.Principal
)

func nodeFromContext(ctx context.Context) nodePrincipal { return node.PrincipalFromContext(ctx) }

// Engine wires the Manager transport to Run, Plan, browser and author operations.
type Engine struct {
	*node.Engine
	store   Store
	log     *slog.Logger
	intents managerIntentBroker
}

func NewNodeService(db *sql.DB) *node.Service { return node.NewService(db, nodeManagementPolicy{}) }

type nodeManagementPolicy struct{}

func (nodeManagementPolicy) LockSuperAdmin(ctx context.Context, tx *sql.Tx) error {
	return lockManagementSuperAdmin(ctx, tx, actorFromContext(ctx))
}

func (nodeManagementPolicy) LockActiveWorkspace(ctx context.Context, tx *sql.Tx, id string) error {
	return activeManagementWorkspace(ctx, tx, id)
}

func (nodeManagementPolicy) Audit(ctx context.Context, exec core.Execer, action, id, outcome string, code *string) error {
	return platformAudit(actorFromContext(ctx), action, "manager", id, nil).record(ctx, exec, outcome, code)
}

func NewEngine(store Store, log *slog.Logger) *Engine {
	return newEngine(store, log, nil)
}

func newEngine(store Store, log *slog.Logger, now func() time.Time) *Engine {
	e := &Engine{store: store, log: log}
	hooks := node.Hooks{Intent: &e.intents, Maintain: e.maintain, Now: now}
	var nodes *node.Service
	if store != nil {
		hooks.LiveTarget = store.LiveTarget
	}
	if p, ok := store.(*Postgres); ok {
		nodes = p.Nodes
		e.intents.capacity = nodes
		hooks.Browser = browserTransport{p}
		hooks.BrowserBinding = func(ctx context.Context, session, lease string, start bool) (BrowserSessionTarget, error) {
			if start {
				return p.BrowserSessionLiveTarget(ctx, session, lease)
			}
			current, err := p.BrowserLeaseBySession(ctx, session)
			return BrowserSessionTarget{LeaseID: current.LeaseID, ManagerID: current.ManagerID, ManagerEpoch: current.ManagerEpoch}, err
		}
		hooks.RecoverPlans = func(ctx context.Context) { e.runPlanRecovery(ctx, p) }
		hooks.ProgressPlans = func(ctx context.Context, runs []string) error { return p.progressPlanWork(ctx, runs, nil) }
	}
	e.Engine = node.NewEngine(nodes, dispatchWork{store}, hooks, log)
	return e
}

func (e *Engine) maintain(ctx context.Context) error {
	if p, ok := e.store.(*Postgres); ok {
		for _, step := range []func(context.Context) error{p.ExpireBrowserLeases, p.ExpireExternalClaims, p.Nodes.FinalizeManagers, p.finalizeWorkspaceArchives} {
			if err := step(ctx); err != nil {
				return err
			}
		}
	}
	if finisher, ok := e.store.(interface{ FinalizeDiscardingSessions(context.Context) error }); ok {
		return finisher.FinalizeDiscardingSessions(ctx)
	}
	return nil
}

// dispatchWork translates existing Run snapshots and results at the node boundary.
type dispatchWork struct{ Store }

func (w dispatchWork) DispatchAssignment(ctx context.Context, id string, state assignmentState) (*node.Dispatch, error) {
	a, err := w.Store.DispatchAssignment(ctx, id, state)
	if err != nil || a == nil {
		return nil, err
	}
	if state.Status == "cancelling" {
		if policy, ok := w.Store.(interface{ CanDispatch(Assignment) bool }); ok && !policy.CanDispatch(*a) {
			return nil, nil
		}
	}
	dispatch := dispatchFor(*a)
	return &dispatch, nil
}

func (w dispatchWork) Claim(ctx context.Context, id string, capacity int) (*node.Dispatch, error) {
	a, err := w.Store.Claim(ctx, id, capacity)
	if err != nil || a == nil {
		return nil, err
	}
	dispatch := dispatchFor(*a)
	return &dispatch, nil
}

func (w dispatchWork) Complete(ctx context.Context, id, run, attempt string, raw json.RawMessage) error {
	var result Result
	if json.Unmarshal(raw, &result) != nil || !result.Valid() || len(result.Error) > 64*1024 {
		return fmt.Errorf("%w: invalid result", ErrInvalid)
	}
	_, allowedLoginFields := workspaceJSONFields(raw, "status", "loginVerification")
	result.loginShapeInvalid = !allowedLoginFields || strictJSONNoDuplicates(raw) != nil
	return w.Store.Complete(ctx, id, run, attempt, result)
}

func dispatchFor(a Assignment) node.Dispatch {
	return node.Dispatch{RunID: a.ID, AttemptID: a.AttemptID, CustomReport: a.CustomReport != nil, Gateway: a.Gateway, Payload: dispatchPayload(a)}
}

func dispatchPayload(a Assignment) any {
	taskKind := "run"
	if a.Kind == "author" || a.Kind == workspaceLoginVerificationKind {
		taskKind = a.Kind
	}
	var versionID *string
	var revision *int
	if a.CustomReport != nil {
		versionID, revision = a.VersionID, a.DraftRevision
	}
	return struct {
		Gateway          bool              `json:"agentGateway,omitempty"`
		ScriptOrigin     string            `json:"scriptOrigin"`
		WorkspaceID      string            `json:"workspaceId"`
		TestID           *string           `json:"testId"`
		WorkspaceContext *WorkspaceContext `json:"workspaceContext,omitempty"`
		Kind             string            `json:"kind"`
		Script           string            `json:"script"`
		Files            []RunFile         `json:"files,omitempty"`
		ModuleABI        *ModuleABI        `json:"moduleAbi,omitempty"`
		Retest           *retestTarget     `json:"retest,omitempty"`
		TimeoutMS        int               `json:"timeoutMs"`
		Author           *AuthorInput      `json:"author,omitempty"`

		LoginVerification *LoginVerification    `json:"loginVerification,omitempty"`
		CustomReport      *customReportSettings `json:"customReport,omitempty"`
		VersionID         *string               `json:"versionId,omitempty"`
		Revision          *int                  `json:"revision,omitempty"`
	}{a.Gateway, a.ScriptOrigin, a.WorkspaceID, a.TestID, a.WorkspaceContext, taskKind, a.Script, a.Files, a.ModuleABI, a.Retest, a.TimeoutMS, a.Author, a.LoginVerification, a.CustomReport, versionID, revision}
}

// Refresh the live bindings after changes made by another domain.
func (e *Engine) refreshLive(ctx context.Context) {
	e.RefreshLive(ctx)
}
