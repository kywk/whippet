package node

import (
	"context"
	"encoding/json"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
)

// Work presents the Run operations required by the Manager protocol.
type Work interface {
	RegisterManager(context.Context, string, int) error
	AssignmentStates(context.Context, string) ([]AssignmentState, error)
	DispatchAssignment(context.Context, string, AssignmentState) (*Dispatch, error)
	Claim(context.Context, string, int) (*Dispatch, error)
	Acknowledge(context.Context, string, string, string) error
	AddEvent(context.Context, string, string, string, core.Event) error
	Complete(context.Context, string, string, string, json.RawMessage) error
	ReleaseSlots(context.Context, string, []core.ActiveAttempt) error
}

type Dispatch struct {
	RunID, AttemptID      string
	Gateway, CustomReport bool
	// Managed marks a direct-source author attempt whose model calls the
	// Server relays. It needs a Manager that advertises managedAuthor.
	Managed bool
	Payload any
}

func (d Dispatch) Frame(kind, managerID string) core.Envelope {
	payload := d.Payload
	if kind != "dispatch" {
		payload = struct{}{}
	}
	return core.NewEnvelope(kind, managerID, d.RunID, d.AttemptID, payload)
}

type reportedLease struct {
	SessionID string `json:"sessionId"`
	LeaseID   string `json:"leaseId"`
	State     string `json:"state"`
}

type BrowserStore interface {
	BrowserLeaseBinding(context.Context, string) (BrowserLease, error)
	BrowserCloseBindings(context.Context, string) ([]BrowserLease, error)
	MarkBrowserLeaseReclaimPending(context.Context, string) error
	MarkBrowserCloseSent(context.Context, string) error
	BrowserReady(context.Context, string, string, string, string) error
	BrowserOpenRejected(context.Context, string, string, string, string) error
	BrowserClosed(context.Context, string, string, string, bool) error
	CompleteBrowserCall(context.Context, string, string, string) error
}

type IntentPeer interface {
	ManagerID() string
	Send(core.Envelope) error
}

type IntentTransport interface {
	Activate(IntentPeer)
	Clear(IntentPeer)
	Result(IntentPeer, core.Envelope) error
}

type Hooks struct {
	LiveTarget     func(context.Context, string) (LiveTarget, error)
	BrowserBinding func(context.Context, string, string, bool) (BrowserSessionTarget, error)
	Browser        BrowserStore
	Intent         IntentTransport
	Maintain       func(context.Context) error
	RecoverPlans   func(context.Context)
	ProgressPlans  func(context.Context, []string) error
	Now            func() time.Time
}
