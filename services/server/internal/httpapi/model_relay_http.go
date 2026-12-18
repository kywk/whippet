package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"unicode/utf8"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/modelchannel"
	nodedomain "github.com/whippet/whippet/services/server/internal/node"
)

const modelFrameLimit = 1 << 20

// workerRequest is the Manager's model-relay frame (the agent-gateway callback path name is protocol).
type workerRequest struct {
	RequestID string          `json:"requestId"`
	Request   json.RawMessage `json:"request,omitempty"`
	Name      string          `json:"name,omitempty"`
	Digest    string          `json:"digest,omitempty"`
}

func (a *API) gatewayWorkerCall(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	managed := a.services.ManagedWorker
	if managed == nil || r.TLS == nil || a.engine == nil {
		a.fail(w, core.ErrNotFound)
		return
	}
	run, attempt := r.PathValue("id"), r.PathValue("attemptId")
	operation := r.PathValue("operation")
	if !core.ValidID(run) || !core.ValidID(attempt) || operation != "model" && operation != "tool-grant" {
		a.fail(w, core.ErrNotFound)
		return
	}
	node := nodedomain.PrincipalFromContext(r.Context())
	manager, epoch, ready := a.engine.ReadyManager(node.ID)
	if !ready || node.ID != manager {
		a.fail(w, core.ErrNotFound)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, modelFrameLimit))
	if err != nil || !utf8.Valid(raw) || core.StrictJSONNoDuplicates(raw) != nil {
		a.fail(w, core.ErrInvalid)
		return
	}
	var body workerRequest
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF || !core.ValidID(body.RequestID) {
		a.fail(w, core.ErrInvalid)
		return
	}
	ctx := r.Context()
	// Direct sources are served here; any other attempt is not ours.
	result, err := callManagedWorker(ctx, managed, manager, run, attempt, operation, body)
	if err != nil {
		if errors.Is(err, modelchannel.ErrNoAttempt) {
			a.fail(w, core.ErrNotFound)
			return
		}
		a.log.Warn("managed model call failed", "run", run, "reason", managedFailureReason(err))
		a.fail(w, core.ErrHistoryUnavailable)
		return
	}
	if current, currentEpoch, ready := a.engine.ReadyManager(node.ID); !ready || current != manager || currentEpoch != epoch || managed.Check(ctx, manager, run, attempt) != nil {
		a.fail(w, core.ErrNotFound)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// managedWorker serves model and tool-grant calls of direct-source attempts.
type managedWorker interface {
	Model(ctx context.Context, manager, run, attempt, requestID string, request json.RawMessage) (json.RawMessage, error)
	ToolGrant(ctx context.Context, manager, run, attempt, requestID, name, digest string) (json.RawMessage, error)
	Check(ctx context.Context, manager, run, attempt string) error
}

func callManagedWorker(ctx context.Context, m managedWorker, manager, run, attempt, operation string, body workerRequest) (json.RawMessage, error) {
	if operation == "model" {
		if body.Name != "" || body.Digest != "" || len(body.Request) == 0 {
			return nil, &modelchannel.Error{Kind: modelchannel.KindInvalidRequest}
		}
		return m.Model(ctx, manager, run, attempt, body.RequestID, body.Request)
	}
	if len(body.Request) != 0 {
		return nil, &modelchannel.Error{Kind: modelchannel.KindInvalidRequest}
	}
	return m.ToolGrant(ctx, manager, run, attempt, body.RequestID, body.Name, body.Digest)
}

// managedFailureReason is a log-safe classification; it never includes upstream data.
func managedFailureReason(err error) string {
	switch {
	case errors.Is(err, modelchannel.ErrBudget):
		return "budget"
	default:
		return string(modelchannel.KindOf(err))
	}
}
