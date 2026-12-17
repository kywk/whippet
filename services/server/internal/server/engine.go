package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/node"
	"github.com/whippet/whippet/services/server/internal/run"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

// ManagerWork contains the Run and queue operations needed by the WSS scheduler.
type ManagerWork interface {
	RegisterManager(context.Context, string, int) error
	AssignmentStates(context.Context, string) ([]node.AssignmentState, error)
	DispatchAssignment(context.Context, string, node.AssignmentState) (*run.Assignment, error)
	Claim(context.Context, string, int) (*run.Assignment, error)
	Acknowledge(context.Context, string, string, string) error
	AddEvent(context.Context, string, string, string, core.Event) error
	Complete(context.Context, string, string, string, run.Result) error
	ReleaseSlots(context.Context, string, []core.ActiveAttempt) error
}

type Engine struct {
	*node.Engine
	browser BrowserTransport
	intents *author.ManagerIntentBroker
}

func NewEngine(nodes *node.Service, work ManagerWork, browser BrowserTransport, hooks node.Hooks, log *slog.Logger) *Engine {
	e := &Engine{browser: browser, intents: author.NewManagerIntentBroker(nodes)}
	hooks.Intent = e.intents
	if browser != nil {
		hooks.Browser = browserTransport{browser}
		hooks.BrowserBinding = e.browserBinding
	}
	e.Engine = node.NewEngine(nodes, dispatchWork{work}, hooks, log)
	return e
}

// dispatchWork translates existing Run snapshots and results at the node boundary.
type dispatchWork struct{ ManagerWork }

func (w dispatchWork) DispatchAssignment(ctx context.Context, id string, state node.AssignmentState) (*node.Dispatch, error) {
	a, err := w.ManagerWork.DispatchAssignment(ctx, id, state)
	if err != nil || a == nil {
		return nil, err
	}
	if state.Status == "cancelling" {
		if policy, ok := w.ManagerWork.(interface{ CanDispatch(run.Assignment) bool }); ok && !policy.CanDispatch(*a) {
			return nil, nil
		}
	}
	dispatch := DispatchFor(*a)
	return &dispatch, nil
}

func (w dispatchWork) Claim(ctx context.Context, id string, capacity int) (*node.Dispatch, error) {
	a, err := w.ManagerWork.Claim(ctx, id, capacity)
	if err != nil || a == nil {
		return nil, err
	}
	dispatch := DispatchFor(*a)
	return &dispatch, nil
}

func (w dispatchWork) Complete(ctx context.Context, id, runID, attempt string, raw json.RawMessage) error {
	var result run.Result
	if json.Unmarshal(raw, &result) != nil || !result.Valid() || len(result.Error) > 64*1024 {
		return fmt.Errorf("%w: invalid result", core.ErrInvalid)
	}
	_, allowedLoginFields := workspacedomain.JSONFields(raw, "status", "loginVerification")
	result.LoginShapeInvalid = !allowedLoginFields || core.StrictJSONNoDuplicates(raw) != nil
	return w.ManagerWork.Complete(ctx, id, runID, attempt, result)
}

// DispatchFor binds a Run assignment to its Manager wire payload.
func DispatchFor(a run.Assignment) node.Dispatch {
	return node.Dispatch{RunID: a.ID, AttemptID: a.AttemptID, CustomReport: a.CustomReport != nil, Gateway: a.Gateway, Managed: a.Managed, Payload: dispatchPayload(a)}
}

func dispatchPayload(a run.Assignment) any {
	taskKind := "run"
	if a.Kind == "author" || a.Kind == workspacedomain.WorkspaceLoginVerificationKind {
		taskKind = a.Kind
	}
	var versionID *string
	var revision *int
	if a.CustomReport != nil {
		versionID, revision = a.VersionID, a.DraftRevision
	}
	return struct {
		Gateway          bool                              `json:"agentGateway,omitempty"`
		Managed          bool                              `json:"managedModel,omitempty"`
		ScriptOrigin     string                            `json:"scriptOrigin"`
		WorkspaceID      string                            `json:"workspaceId"`
		TestID           *string                           `json:"testId"`
		WorkspaceContext *workspacedomain.WorkspaceContext `json:"workspaceContext,omitempty"`
		Kind             string                            `json:"kind"`
		Script           string                            `json:"script"`
		Files            []run.RunFile                     `json:"files,omitempty"`
		ModuleABI        *core.ModuleABI                   `json:"moduleAbi,omitempty"`
		Retest           *run.RetestTarget                 `json:"retest,omitempty"`
		TimeoutMS        int                               `json:"timeoutMs"`
		Author           *author.AuthorInput               `json:"author,omitempty"`

		LoginVerification *workspacedomain.LoginVerification `json:"loginVerification,omitempty"`
		CustomReport      *run.CustomReportSettings          `json:"customReport,omitempty"`
		VersionID         *string                            `json:"versionId,omitempty"`
		Revision          *int                               `json:"revision,omitempty"`
	}{a.Gateway || a.Managed, a.Managed, a.ScriptOrigin, a.WorkspaceID, a.TestID, a.WorkspaceContext, taskKind, a.Script, a.Files, a.ModuleABI, a.Retest, a.TimeoutMS, a.Author, a.LoginVerification, a.CustomReport, versionID, revision}
}

func (e *Engine) ManagerAuthorIntentGates() (author.AuthorIntentGate, author.NewTestReviewGate) {
	return e.intents.Gates()
}
