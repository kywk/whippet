package agentgateway

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestDirectModelReceipts(t *testing.T) {
	for _, tc := range []struct {
		name, terminal string
		calls          int
	}{
		{"normal", "succeeded", 1},
		{"lost-reserve", "unknown", 0},
		{"lost-settle", "succeeded", 1},
		{"provider-disconnect", "unknown", 1},
		{"expired-grant", "failed", 0},
		{"invalid-completion", "failed", 1},
		{"echoed-credential", "failed", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var digest, settled string
			var calls, reserves, settlements int
			const credential = "direct-secret-synthetic"
			t.Setenv("DIRECT_PROVIDER_TEST_KEY", credential)
			const completion = `{"id":"ok","model":"local","choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"done"}}]}`
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				calls++
				body, err := io.ReadAll(r.Body)
				sum := sha256.Sum256(body)
				if err != nil || hex.EncodeToString(sum[:]) != digest || !strings.Contains(string(body), `"model":"local"`) ||
					r.Header.Get("Authorization") != "Bearer "+credential {
					t.Error("provider received unreserved payload or wrong credential")
				}
				switch tc.name {
				case "provider-disconnect":
					conn, _, err := w.(http.Hijacker).Hijack()
					if err != nil {
						t.Error(err)
						return
					}
					conn.Close()
				case "invalid-completion":
					io.WriteString(w, `{}`)
				case "echoed-credential":
					io.WriteString(w, strings.Replace(completion, "done", credential, 1))
				default:
					io.WriteString(w, completion)
				}
			}))
			defer provider.Close()
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				var data struct {
					Version int    `json:"lease_version"`
					ID      string `json:"request_id"`
					Hash    string `json:"request_sha256"`
					Status  string `json:"status"`
				}
				if err := json.NewDecoder(r.Body).Decode(&data); err != nil || data.ID != "r1" || data.Version != 2 || r.Header.Get("Authorization") != "Bearer node-fixture" {
					t.Error("invalid request identity")
				}
				switch r.URL.Path {
				case "/corgi/v1/nodes/w/attempts/a/model/reserve":
					reserves++
					if reserves == 1 {
						digest = data.Hash
					}
					if digest != data.Hash {
						t.Error("reservation digest changed on replay")
					}
					if tc.name == "lost-reserve" && reserves == 1 {
						http.Error(w, "", 500)
						return
					}
					status := "reserved"
					if settled != "" {
						status = settled
					}
					before := time.Now().Add(time.Minute)
					if tc.name == "expired-grant" {
						before = time.Now().Add(-time.Second)
					}
					json.NewEncoder(w).Encode(map[string]any{"request_id": data.ID, "dispatch": reserves == 1, "dispatch_before": before, "status": status})
				case "/corgi/v1/nodes/w/attempts/a/model/settle":
					settlements++
					if settled != "" && settled != data.Status {
						t.Error("settlement changed")
					}
					settled = data.Status
					if tc.name == "lost-settle" && settlements == 1 {
						http.Error(w, "", 500)
						return
					}
					json.NewEncoder(w).Encode(map[string]any{"request_id": data.ID, "status": settled})
				default:
					http.NotFound(w, r)
				}
			}))
			defer gateway.Close()
			m, err := NewDirectModels(map[string]DirectBinding{"author": {Endpoint: provider.URL, Model: "local", CredentialEnv: "DIRECT_PROVIDER_TEST_KEY"}})
			if err != nil {
				t.Fatal(err)
			}
			node, err := NewNode(gateway.URL+"/corgi", "w", "node-fixture")
			if err != nil {
				t.Fatal(err)
			}
			lease := Lease{AttemptID: "a", Version: 2}
			req := json.RawMessage(`{"messages":[{"role":"user","content":"synthetic"}]}`)
			ctx := context.Background()
			result, err := m.Model(ctx, node, lease, "author", "r1", req)
			if tc.name == "normal" {
				if err != nil || string(result) != completion {
					t.Fatalf("missing completion: %v", err)
				}
				_, err = m.Model(ctx, node, lease, "author", "r1", req)
				if err == nil {
					t.Fatal("replay completed a second time")
				}
			} else {
				if err == nil || result != nil {
					t.Fatal("unexpected completion")
				}
				_, err = m.Model(ctx, node, lease, "author", "new-id", req)
				if err == nil {
					t.Fatal("accepted a new request after a failed operation")
				}
			}
			if err := m.Reconcile(ctx, node, lease); err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			defer mu.Unlock()
			if settled != tc.terminal || calls != tc.calls || digest == "" {
				t.Fatalf("settled=%s calls=%d", settled, calls)
			}
			if tc.name == "lost-reserve" && reserves != 2 || tc.name == "lost-settle" && settlements != 2 {
				t.Fatalf("reconciliation requests: reserve=%d settle=%d", reserves, settlements)
			}
		})
	}
}
