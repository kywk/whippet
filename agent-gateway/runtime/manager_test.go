package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type testTransport func(*http.Request) (*http.Response, error)

func (transport testTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	defer req.Body.Close()
	return transport(req)
}

func respond(status int, data any) (*http.Response, error) {
	body, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(body))}, nil
}

func testNode(t *testing.T, fn testTransport) *NodeClient {
	t.Helper()
	client, err := NewNodeClient("http://gateway.test", "node-1", "node-test-token", &http.Client{Transport: fn})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func awaitSignal(t *testing.T, signal <-chan struct{}, message string) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(4 * time.Second):
		t.Fatal(message)
	}
}

func TestManagerReconcilesLostClaimAndCancelsAfterCleanup(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started, renewed, cancelled := make(chan struct{}), make(chan struct{}), make(chan struct{})
	cleanup, finished := make(chan struct{}), make(chan struct{})
	defer func() {
		select {
		case <-cleanup:
		default:
			close(cleanup)
		}
	}()
	orphan := leaseStatus{Lease: Lease{AttemptID: "orphan", LeaseVersion: 3}, ExpiresAt: time.Now().Add(5 * time.Second)}
	a := Assignment{Lease: Lease{AttemptID: "attempt-1", LeaseVersion: 1}, TaskID: "task-1", ExpiresAt: time.Now().Add(10 * time.Second)}
	var shouldCancel atomic.Bool
	var runs atomic.Int32
	var claimID string
	var orphanReclaimed, active bool
	var finishCount int
	node := testNode(t, func(req *http.Request) (*http.Response, error) {
		path := strings.TrimPrefix(req.URL.Path, "/v1/nodes/node-1")
		switch path {
		case "/register":
			return respond(200, heartbeat{Assignments: []leaseStatus{orphan}, HeartbeatIntervalSeconds: 1})
		case "/claim":
			if !orphanReclaimed {
				t.Error("node tried to claim with an unreclaimed orphan")
			}
			if finishCount == 2 {
				return respond(204, nil)
			}
			var body struct {
				RequestID string `json:"request_id"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.RequestID == "" {
				t.Errorf("invalid claim: %v", err)
			}
			if !active {
				active, claimID = true, body.RequestID
				// The heartbeat sees the lease before the claim is retried.
				time.Sleep(1050 * time.Millisecond)
				return nil, io.ErrUnexpectedEOF
			}
			if claimID != body.RequestID {
				t.Error("node changed the request ID after losing the claim response")
			}
			return respond(200, map[string]Assignment{"assignment": a})
		case "/heartbeat":
			h := heartbeat{HeartbeatIntervalSeconds: 1}
			if active {
				var body struct {
					Leases []Lease `json:"leases"`
				}
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
					t.Errorf("invalid heartbeat: %v", err)
				}
				if runs.Load() > 0 && !shouldCancel.Load() {
					if len(body.Leases) != 1 || body.Leases[0] != a.Lease {
						t.Error("active attempt lease was not renewed")
					}
					a.ExpiresAt = a.ExpiresAt.Add(time.Second)
					select {
					case <-renewed:
					default:
						close(renewed)
					}
				}
				h.Assignments = []leaseStatus{{Lease: a.Lease, ExpiresAt: a.ExpiresAt, CancelRequested: shouldCancel.Load()}}
			}
			return respond(200, h)
		case "/attempts/orphan/finish", "/attempts/attempt-1/finish":
			var body struct {
				Version   int64  `json:"lease_version"`
				Status    Status `json:"status"`
				Reclaimed bool   `json:"reclaimed"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.Status != Cancelled || !body.Reclaimed {
				t.Errorf("invalid reclamation: %+v (%v)", body, err)
			}
			if path == "/attempts/orphan/finish" {
				orphanReclaimed = body.Version == orphan.LeaseVersion
				return respond(200, nil)
			}
			if body.Version != a.LeaseVersion {
				t.Error("reclamation used a different lease version")
			}
			select {
			case <-cleanup:
			default:
				t.Error("node confirmed reclamation before worker cleanup")
			}
			finishCount++
			if finishCount == 1 {
				return nil, io.ErrUnexpectedEOF
			}
			active = false
			close(finished)
			return respond(200, nil)
		default:
			return nil, fmt.Errorf("unexpected endpoint %s", path)
		}
	})
	manager, err := NewManager(node, func(ctx context.Context, got Assignment) (Outcome, error) {
		if got.Lease != a.Lease || runs.Add(1) != 1 {
			t.Error("worker executed an orphan or a duplicate assignment")
			return Outcome{}, fmt.Errorf("unexpected assignment")
		}
		close(started)
		<-ctx.Done()
		close(cancelled)
		<-cleanup
		return Outcome{Status: Succeeded, ResultRef: "result/1"}, nil
	}, ManagerConfig{Capacity: 1, Capabilities: []string{"summarize"}, PollInterval: 10 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- manager.Run(ctx) }()
	awaitSignal(t, started, "worker did not start after replaying the claim")
	awaitSignal(t, renewed, "worker lease was not renewed")
	shouldCancel.Store(true)
	awaitSignal(t, cancelled, "worker never received cancellation")
	select {
	case <-finished:
		t.Fatal("node released the slot while worker cleanup was blocked")
	case <-time.After(40 * time.Millisecond):
	}
	close(cleanup)
	awaitSignal(t, finished, "node did not retry its reclamation confirmation")
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("node did not drain")
	}
}

func TestManagerExpiresWorkerWhileHeartbeatIsBlocked(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	blocked, cancelled := make(chan struct{}), make(chan struct{})
	a := Assignment{Lease: Lease{AttemptID: "attempt-1", LeaseVersion: 1}, TaskID: "task-1"}
	var claimed, reclaimed bool
	node := testNode(t, func(req *http.Request) (*http.Response, error) {
		path := strings.TrimPrefix(req.URL.Path, "/v1/nodes/node-1")
		switch path {
		case "/register":
			return respond(200, heartbeat{HeartbeatIntervalSeconds: 1})
		case "/claim":
			if claimed {
				return respond(204, nil)
			}
			claimed = true
			a.ExpiresAt = time.Now().Add(1250 * time.Millisecond)
			return respond(200, map[string]Assignment{"assignment": a})
		case "/heartbeat":
			var body struct {
				Draining bool `json:"draining"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				return nil, err
			}
			if !body.Draining {
				close(blocked)
				<-req.Context().Done()
				return nil, req.Context().Err()
			}
			h := heartbeat{HeartbeatIntervalSeconds: 1}
			if !reclaimed {
				h.Assignments = []leaseStatus{{Lease: a.Lease, ExpiresAt: a.ExpiresAt, CancelRequested: true}}
			}
			return respond(200, h)
		case "/attempts/attempt-1/finish":
			reclaimed = true
			return respond(200, nil)
		default:
			return nil, fmt.Errorf("unexpected endpoint %s", path)
		}
	})
	manager, err := NewManager(node, func(ctx context.Context, _ Assignment) (Outcome, error) {
		<-ctx.Done()
		close(cancelled)
		return Outcome{}, ctx.Err()
	}, ManagerConfig{Capacity: 1, PollInterval: 10 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- manager.Run(ctx) }()
	awaitSignal(t, blocked, "heartbeat did not start")
	awaitSignal(t, cancelled, "lease expiry did not cancel the worker independently of heartbeat")
	cancel()
	select {
	case err := <-done:
		if err != nil || !reclaimed {
			t.Fatalf("node did not reclaim expired worker: %v", err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("node did not drain")
	}
}
