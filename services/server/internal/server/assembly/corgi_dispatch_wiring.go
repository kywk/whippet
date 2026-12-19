package assembly

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/whippet/whippet/services/server/internal/bridge"
	"github.com/whippet/whippet/services/server/internal/corgi"
)

// AA-13: author Runs routed to the Corgi source are sent to the workspace's own
// subproject by corgi.Dispatcher. The task snapshot and the result applier are
// the ones the Bridge already uses, so every source hands out the same task and
// accepts the same candidate.

// corgiTasks adapts bridgeTasks. The intent policy runs first, as it does for
// every other source; a refusal it records commits with the Run.
type corgiTasks struct{ inner bridgeTasks }

func (c corgiTasks) Load(ctx context.Context, tx *sql.Tx, ref corgi.RunRef) (corgi.Task, error) {
	info := bridge.ClaimInfo{RunID: ref.RunID, AttemptID: ref.AttemptID, LeaseID: ref.LeaseID, WorkspaceID: ref.WorkspaceID,
		Role: ref.Role, Stage: ref.Stage, DeadlineAt: ref.DeadlineAt, ExpiresAt: ref.DeadlineAt}
	if err := c.inner.Admit(ctx, tx, info); errors.Is(err, bridge.ErrRejected) {
		return corgi.Task{}, corgi.ErrTaskRejected
	} else if err != nil {
		return corgi.Task{}, err
	}
	// Corgi draft mode offers no tool definitions or execution grants.
	t, err := c.inner.snapshot(ctx, tx, info, false)
	if err != nil {
		return corgi.Task{}, err
	}
	return corgi.Task{Payload: t.Payload, AllowedTools: t.AllowedTools, AccountRefs: t.AccountRefs, MaxDuration: t.MaxDuration}, nil
}

type corgiApplier struct{ inner bridgeApplier }

func (a corgiApplier) Apply(ctx context.Context, tx *sql.Tx, ref corgi.RunRef, output json.RawMessage) error {
	_, err := a.inner.Apply(ctx, tx, bridge.Lease{WorkspaceID: ref.WorkspaceID, RunID: ref.RunID, AttemptID: ref.AttemptID, LeaseID: ref.LeaseID,
		Role: ref.Role, Stage: ref.Stage, Execution: "managed"}, "", output)
	return err
}

// corgiDispatcher is nil until the Corgi v2 subproject manager exists.
func (s *services) corgiDispatcher() *corgi.Dispatcher {
	if s.DB == nil || s.Subprojects == nil {
		return nil
	}
	return &corgi.Dispatcher{DB: s.DB, Runtime: corgi.NewDispatchRuntime(s.Subprojects),
		Tasks: corgiTasks{bridgeTasks{&s.AuthorService}}, Applier: corgiApplier{bridgeApplier{&s.AuthorService}}}
}

// runCorgiDispatch sends and settles Corgi attempts until ctx ends. A slow or
// unreachable Gateway only delays Corgi Runs: it runs in its own loop and never
// blocks the other sources.
func (s *services) runCorgiDispatch(ctx context.Context, log *slog.Logger) {
	d := s.corgiDispatcher()
	if d == nil {
		return
	}
	for {
		if err := d.Tick(ctx); err != nil && ctx.Err() == nil && log != nil {
			log.Warn("corgi dispatch", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}
