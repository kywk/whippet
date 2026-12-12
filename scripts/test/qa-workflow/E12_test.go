package agentgateway

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestW106E12(t *testing.T) {
	for _, point := range []string{"before-submit", "accepted", "before-settlement", "lease-expired", "cancel"} {
		t.Run(point, func(t *testing.T) {
			const key = "run-w106"
			const taskID = "task-w106"
			const ref = "whippet:run-w106:success"
			var mu sync.Mutex
			var submits, finishes, cancels int
			task := Task{ID: taskID, Status: "running", Attempt: &Attempt{ID: "attempt-w106", Version: 1}}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				switch r.Method + " " + r.URL.Path {
				case "POST /v1/tasks":
					submits++
					var body Submission
					if json.NewDecoder(r.Body).Decode(&body) != nil || body.IdempotencyKey != key {
						t.Error("changed submission key")
					}
					if point == "accepted" && submits == 1 {
						panic(http.ErrAbortHandler)
					}
					w.WriteHeader(http.StatusAccepted)
					json.NewEncoder(w).Encode(map[string]string{"task_id": taskID})
				case "POST /v1/nodes/test-node/attempts/attempt-w106/finish":
					finishes++
					var body struct {
						Status    string
						Ref       string `json:"result_ref"`
						Version   int    `json:"lease_version"`
						Reclaimed bool
					}
					if json.NewDecoder(r.Body).Decode(&body) != nil || body.Status != "succeeded" || body.Ref != ref || body.Version != 1 || !body.Reclaimed {
						t.Error("wrong finish receipt")
					}
					if point == "before-settlement" {
						panic(http.ErrAbortHandler)
					}
					task.Status = "cancelled"
					task.Reason = "lease_expired"
					w.WriteHeader(http.StatusConflict)
					w.Write([]byte(`{"error":{"code":"lease_expired"}}`))
				case "POST /v1/tasks/" + taskID + "/cancel":
					cancels++
					task.Status = "cancelled"
					json.NewEncoder(w).Encode(task)
				case "GET /v1/tasks/" + taskID:
					json.NewEncoder(w).Encode(TaskLookup{Task: task})
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
					w.WriteHeader(404)
				}
			}))
			defer server.Close()
			c, err := New(server.URL, "synthetic")
			if err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			input := Submission{Target: Target{Type: "agent", ID: "fixture"}, IdempotencyKey: key, Input: json.RawMessage(`{"run_id":"run-w106"}`)}
			if point == "before-submit" {
				c.http.Transport = &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) { return nil, net.ErrClosed }}
				if _, err := c.Submit(ctx, "dev-qa", input); !errors.Is(err, net.ErrClosed) {
					t.Fatalf("expected dial failure: %v", err)
				}
				c.http.Transport = nil
			}
			id, err := c.Submit(ctx, "dev-qa", input)
			wantSubmits := 1
			if point == "accepted" {
				if err == nil || id != "" {
					t.Fatal("received lost acknowledgement")
				}
				// Replay only the same key against the fixture's single logical task.
				id, err = c.Submit(ctx, "dev-qa", input)
				wantSubmits = 2
			}
			if err != nil || id != taskID {
				t.Fatalf("submit: %q %v", id, err)
			}
			wantStatus := "running"
			wantFinishes, wantCancels := 0, 0
			switch point {
			case "before-settlement", "lease-expired":
				node, err := NewNode(server.URL, "test-node", "synthetic")
				if err != nil {
					t.Fatal(err)
				}
				_, err = node.Finish(ctx, Lease{AttemptID: "attempt-w106", Version: 1}, "succeeded", ref)
				if err == nil {
					t.Fatal("unconfirmed success")
				}
				wantFinishes = 1
				if point == "lease-expired" {
					var api *APIError
					if !errors.As(err, &api) || api.Code != "lease_expired" {
						t.Fatal(err)
					}
					wantStatus = "cancelled"
				}
			case "cancel":
				cancelled, err := c.Cancel(ctx, "dev-qa", id)
				if err != nil || cancelled.ID != id || cancelled.Status != "cancelled" {
					t.Fatal("cancel not confirmed")
				}
				wantStatus = "cancelled"
				wantCancels = 1
			}
			got, err := c.Lookup(ctx, "dev-qa", id)
			if err != nil || got.Task.ID != id || got.Task.Status != wantStatus || got.Task.Attempt == nil || got.Task.Attempt.ID != "attempt-w106" {
				t.Fatalf("lookup: %+v %v", got, err)
			}
			mu.Lock()
			defer mu.Unlock()
			t.Logf("key=%s task=%s attempt=%s submits=%d finishes=%d cancels=%d status=%s", key, id, got.Task.Attempt.ID, submits, finishes, cancels, got.Task.Status)
			if submits != wantSubmits || finishes != wantFinishes || cancels != wantCancels {
				t.Fatal("unexpected request count")
			}
		})
	}
}
