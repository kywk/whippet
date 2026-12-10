package server

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"
)

// Keep the in-memory queues independent, like two disjoint node pools in PostgreSQL.
type isolationStore struct {
	Store
	nodes map[string]*flowStore
}

func (s isolationStore) RegisterManager(context.Context, string, int) error { return nil }

func (s isolationStore) AssignmentStates(ctx context.Context, node string) ([]assignmentState, error) {
	return s.nodes[node].AssignmentStates(ctx, node)
}

func (s isolationStore) Claim(ctx context.Context, node string, capacity int) (*Assignment, error) {
	return s.nodes[node].Claim(ctx, node, capacity)
}

func (s isolationStore) DispatchAssignment(ctx context.Context, node string, state assignmentState) (*Assignment, error) {
	return s.nodes[node].DispatchAssignment(ctx, node, state)
}

func (s isolationStore) ReleaseSlots(ctx context.Context, node string, active []ActiveAttempt) error {
	return s.nodes[node].ReleaseSlots(ctx, node, active)
}

func (s isolationStore) LiveTarget(ctx context.Context, run string) (LiveTarget, error) {
	return (&liveFlowStore{s.nodes["manager-a"]}).LiveTarget(ctx, run)
}

type isolationPeer func(Envelope) error

func (p isolationPeer) Send(frame Envelope) error { return p(frame) }
func (p isolationPeer) Close() error              { return nil }

func TestEngineIsolatesSlowManager(t *testing.T) {
	for _, mode := range []string{"tick", "run", "heartbeat_ack", "live"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			store := isolationStore{nodes: map[string]*flowStore{"manager-a": newFlowStore(), "manager-b": newFlowStore()}}
			runs := map[string]string{}
			for node, queue := range store.nodes {
				run, err := queue.CreateRun(ctx, queue.testID)
				if err != nil {
					t.Fatal(err)
				}
				runs[node] = run.ID
			}
			engine := NewEngine(store, slog.New(slog.NewTextHandler(io.Discard, nil)))
			defer engine.Close()
			blocked, release := make(chan struct{}, 1), make(chan struct{})
			stall := "dispatch"
			switch mode {
			case "heartbeat_ack":
				stall = "heartbeat_ack"
			case "live":
				stall = "live.start"
			}
			a, err := engine.Attach(ctx, "manager-a", 1, isolationPeer(func(frame Envelope) error {
				if frame.Type == stall {
					blocked <- struct{}{}
					<-release
				}
				return nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			frames := make(chan Envelope, 4)
			b, err := engine.Attach(ctx, "manager-b", 1, isolationPeer(func(frame Envelope) error {
				frames <- frame
				return nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			heartbeat := func(s *Session) error {
				return engine.Handle(ctx, s, NewEnvelope("heartbeat", s.ManagerID(), "", "", map[string][]ActiveAttempt{"active": {}}))
			}
			receive := func(kind string) Envelope {
				t.Helper()
				select {
				case frame := <-frames:
					if frame.Type != kind || frame.ManagerID != b.ManagerID() {
						t.Fatalf("Manager B expected %s, got %+v", kind, frame)
					}
					return frame
				case <-time.After(time.Second):
					t.Fatalf("Manager B could not receive %s while Manager A's %s was blocked", kind, stall)
					return Envelope{}
				}
			}
			if mode != "heartbeat_ack" {
				if err := heartbeat(a); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "tick" {
				if err := heartbeat(b); err != nil {
					t.Fatal(err)
				}
				receive("heartbeat_ack")
			}
			if mode == "live" {
				if err := engine.Tick(ctx); err != nil {
					t.Fatal(err)
				}
				target, err := store.LiveTarget(ctx, runs[a.ManagerID()])
				if err != nil {
					t.Fatal(err)
				}
				if err := engine.QueueLiveCommand(LiveCommand{Type: stall, Target: target, ViewerID: NewID(), ManagerEpoch: a.Epoch()}); err != nil {
					t.Fatal(err)
				}
			}
			finished := make(chan error, 1)
			go func() {
				switch mode {
				case "tick":
					finished <- engine.Tick(ctx)
				case "run", "live":
					engine.Run(ctx)
					finished <- nil
				case "heartbeat_ack":
					finished <- heartbeat(a)
				}
			}()
			defer func() {
				close(release)
				if mode == "run" || mode == "live" {
					cancel()
				}
				if err := <-finished; err != nil {
					t.Error(err)
				}
			}()
			select {
			case <-blocked:
			case <-time.After(3 * time.Second):
				t.Fatal("Manager A never reached the stalled writer")
			}
			if mode != "tick" {
				healthy := make(chan error, 1)
				go func() {
					err := heartbeat(b)
					if err == nil && mode == "heartbeat_ack" {
						err = engine.Tick(ctx)
					}
					healthy <- err
				}()
				receive("heartbeat_ack")
				select {
				case err := <-healthy:
					if err != nil {
						t.Fatal(err)
					}
				case <-time.After(time.Second):
					t.Fatal("Manager B handler did not finish")
				}
			}
			if dispatch := receive("dispatch"); dispatch.RunID != runs[b.ManagerID()] || !ValidID(dispatch.AttemptID) {
				t.Fatalf("wrong Manager B dispatch: %+v", dispatch)
			}
		})
	}
}
