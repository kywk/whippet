package corgi

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	sdk "github.com/kywk/corgi/sdks/go"
	"github.com/kywk/rudy"
)

func TestGatewayDiscovery(t *testing.T) {
	var paused atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" || r.Method != "GET" {
			t.Error("invalid request")
		}
		switch r.URL.Path {
		case "/gw/v1/projects/parent/agents":
			if r.URL.Query().Get("cursor") == "" {
				fmt.Fprint(w, `{"items":[{"alias":"workspace-setup","status":"available","cardUrl":"https://example.invalid/setup"}],"nextCursor":"p2"}`)
			} else if paused.Load() {
				fmt.Fprint(w, `{"items":[{"alias":"qa-author","status":"paused","cardUrl":"https://example.invalid/qa"}]}`)
			} else {
				fmt.Fprint(w, `{"items":[{"alias":"qa-author","status":"available","cardUrl":"https://example.invalid/qa"}]}`)
			}
		case "/gw/v1/projects/child/agents":
			fmt.Fprint(w, `{"items":[{"alias":"qa-author","status":"available","cardUrl":"https://example.invalid/child"}]}`)
		case "/gw/v1/.well-known/jwks.json":
			fmt.Fprintf(w, `{"keys":[{"kid":"k","kty":"OKP","crv":"Ed25519","x":"%s"}]}`, base64.RawURLEncoding.EncodeToString(make([]byte, 32)))
		case "/gw/v1/projects/parent/subprojects":
			if r.URL.Query().Get("externalProjectId") != "whippet-w" {
				t.Error("missing filter")
			}
			fmt.Fprint(w, `{"subprojects":[{"id":"child","parentProjectId":"parent","externalProjectId":"whippet-w"}]}`)
		default:
			t.Error(r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	s := ParentSettings{Endpoint: srv.URL + "/gw", APIKey: "secret", Project: "parent"}
	if report := DiagnoseParent(ctx, s); !report.OK || len(report.Checks) != 4 {
		t.Fatal(report)
	}
	paused.Store(true)
	if report := DiagnoseParent(ctx, s); report.OK || report.Checks[1].Status != "ok" || report.Checks[2].Reason != "alias_paused" {
		t.Fatal(report)
	}
	paused.Store(false)
	if report := DiagnoseParent(ctx, s); !report.OK {
		t.Fatal(report)
	}
	client, err := s.managedClient(rudy.CorgiConfig{ParentProjectID: s.Project, ExternalProjectID: "whippet-w", Alias: "qa-author"})
	if err != nil {
		t.Fatal(err)
	}
	child, found, err := client.FindSubproject(ctx)
	if err != nil || !found || child.ID != "child" {
		t.Fatal(child, err)
	}
	s.Project = "child"
	if report := DiagnoseParent(ctx, s); report.OK || report.Checks[1].Reason != "alias_not_published" {
		t.Fatal(report)
	}
}

func TestDiscoveryBlocksNewSendsWithoutAvailableStatus(t *testing.T) {
	for _, status := range []string{"paused", "unknown", ""} {
		t.Run("status="+status, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				agent := sdk.Object{"alias": "qa-author", "cardUrl": "http://" + r.Host + "/v1/projects/child/agents/qa-author/.well-known/agent-card.json"}
				if status != "" {
					agent["status"] = status
				}
				if r.URL.Path == "/v1/projects/child/agents" {
					json.NewEncoder(w).Encode(sdk.Object{"items": []sdk.Object{agent}})
					return
				}
				json.NewEncoder(w).Encode(agent)
			}))
			defer srv.Close()
			ctx := context.Background()
			c := sdk.NewClient(srv.URL, "")
			found, err := listAliases(ctx, ParentSettings{Endpoint: srv.URL, APIKey: "synthetic"}, "child")
			if err != nil {
				t.Fatal(err)
			}
			if ok, _ := found["qa-author"].availability(); ok {
				t.Fatal("unavailable alias listed as ready")
			}
			if lease, err := resolveAgent(ctx, c, "child", "qa-author", true); lease != nil || !errors.Is(err, ErrSubprojectUnavailable) {
				t.Fatal("new dispatch allowed", err)
			}
		})
	}
}

func TestA2ATaskAndSignedArtifact(t *testing.T) {
	ctx := context.Background()
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	encode := base64.RawURLEncoding.EncodeToString
	const output = `{"candidate":{ "z":1,"a":2 }}`
	sign := func(raw string) (sdk.Object, []byte) {
		receipt := sdk.Object{"receiptId": "r", "agentId": "n", "attemptId": "a", "issuedAt": "2026-12-01T00:00:00Z", "taskId": "t", "outputSha256": fmt.Sprintf("%x", sha256.Sum256([]byte(raw)))}
		payload, _ := json.Marshal(receipt)
		signed := encode([]byte(`{"kid":"k","alg":"EdDSA"}`)) + "." + encode(payload)
		receipt["jws"] = signed + "." + encode(ed25519.Sign(key, []byte(signed)))
		meta, _ := json.Marshal(sdk.Object{sdk.ReceiptURI: receipt})
		return receipt, meta
	}
	receipt, meta := sign(output)
	const agent = "/v1/projects/child/agents/qa-author"
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	mux.HandleFunc("GET "+agent, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"alias":"qa-author","status":"available","cardUrl":"%s%s/.well-known/agent-card.json"}`, srv.URL, agent)
	})
	mux.HandleFunc("GET /v1/.well-known/jwks.json", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"keys":[{"kid":"k","kty":"OKP","crv":"Ed25519","x":"%s"}]}`, encode(pub))
	})
	const recoveryURI = "https://corgi.internal/ext/recovery/v1"
	var lost atomic.Int32
	mux.HandleFunc("GET "+agent+"/.well-known/agent-card.json", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"capabilities":{"extensions":[{"uri":"%s","params":{"lookupByMessageId":true,"retention":"taskLifetime"}}]}}`, recoveryURI)
	})
	mux.HandleFunc("GET "+agent+"/http/v1/tasks", func(w http.ResponseWriter, r *http.Request) {
		mid := r.Header.Get("Corgi-Message-Id")
		if mid != encode([]byte("no-echo")) {
			w.Header().Set("A2A-Extensions", recoveryURI)
		}
		if mid != encode([]byte("no-lookup")) {
			w.Header().Set("Corgi-Lookup", "found")
		}
		if mid == encode([]byte("unknown")) {
			w.Header().Set("Corgi-Lookup", "unknown")
			fmt.Fprint(w, `{"tasks":[]}`)
			return
		}
		fmt.Fprint(w, `{"tasks":[{"id":"t","contextId":"c","status":{"state":"TASK_STATE_COMPLETED"}}]}`)
	})
	mux.HandleFunc("POST "+agent+"/http/v1/message:send", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("A2A-Version") != "1.0" || r.Header.Get("A2A-Extensions") != sdk.ReceiptURI+", "+sdk.ResourcesURI+", "+sdk.UsageURI {
			t.Error("missing extensions")
		}
		var body map[string]map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["configuration"]["returnImmediately"] != true {
			t.Error("expected configuration.returnImmediately=true")
		}
		if body["message"]["messageId"] == "lost" {
			lost.Add(1)
			panic(http.ErrAbortHandler)
		}
		fmt.Fprint(w, `{"task":{"id":"t","contextId":"c","status":{"state":"TASK_STATE_WORKING"}}}`)
	})
	mux.HandleFunc("GET "+agent+"/http/v1/tasks/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if id == "failed" {
			fmt.Fprint(w, `{"id":"failed","status":{"state":"TASK_STATE_FAILED"}}`)
			return
		}
		fmt.Fprintf(w, `{"id":"%s","contextId":"c","status":{"state":"TASK_STATE_COMPLETED"},"metadata":%s,"artifacts":[{"parts":[{"data":%s}]}]}`, id, meta, output)
	})
	mux.HandleFunc("POST "+agent+"/http/v1/tasks/t:cancel", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"id":"t","status":{"state":"TASK_STATE_CANCELED"}}`)
	})
	l, err := resolveAgent(ctx, sdk.NewClient(srv.URL, ""), "child", "qa-author", true)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("only task receipt over single JSON data", func(t *testing.T) {
		parts := `[{"data":` + output + `}]`
		_, outer := sign(parts)
		text, _ := json.Marshal(output)
		for _, tc := range []struct{ name, taskMeta, artifactMeta, parts string }{
			{"missing", "{}", "{}", parts},
			{"artifact only", "{}", string(meta), parts},
			{"outer signature", string(outer), "{}", parts},
			{"text", string(meta), "{}", `[{"text":` + string(text) + `}]`},
			{"mixed", string(meta), "{}", `[{"data":` + output + `,"text":""}]`},
			{"extra part", string(meta), "{}", `[{"data":` + output + `},{"text":"more"}]`},
			{"changed data", string(meta), "{}", strings.Replace(parts, "1", "3", 1)},
		} {
			t.Run(tc.name, func(t *testing.T) {
				wire := []byte(fmt.Sprintf(`{"id":"t","status":{"state":"TASK_STATE_COMPLETED"},"metadata":%s,"artifacts":[{"metadata":%s,"parts":%s}]}`, tc.taskMeta, tc.artifactMeta, tc.parts))
				var obj sdk.Object
				if err := json.Unmarshal(wire, &obj); err != nil {
					t.Fatal(err)
				}
				got, err := l.(sdkLease).decode(ctx, obj, wire)
				if err != nil || got.Output != nil || got.Executor.Verified {
					t.Fatalf("invalid evidence adopted: %+v %v", got, err)
				}
			})
		}
	})
	task, err := l.SendMessage(ctx, "qa-author", dispatchMessage("m", map[string]any{"prompt": "test"}))
	if err != nil || task.ID != "t" || task.ContextID != "c" || task.State != "TASK_STATE_WORKING" {
		t.Fatal(task, err)
	}
	t.Run("recover lost response", func(t *testing.T) {
		if _, err := l.SendMessage(ctx, "qa-author", dispatchMessage("lost", nil)); err == nil {
			t.Fatal("expected disconnect")
		}
		recovery := l.(RecoveryLease)
		if ok, err := recovery.SupportsRecovery(ctx); err != nil || !ok {
			t.Fatal(ok, err)
		}
		for _, mid := range []string{"no-echo", "no-lookup"} {
			if got, err := recovery.GetTaskByMessageID(ctx, mid); err == nil || got != nil {
				t.Fatal(mid, got, err)
			}
		}
		if got, err := recovery.GetTaskByMessageID(ctx, "unknown"); err != nil || got != nil {
			t.Fatal(got, err)
		}
		got, err := recovery.GetTaskByMessageID(ctx, "lost")
		if err != nil || got == nil || got.ID != "t" || got.ContextID != "c" || !got.Executor.Verified || got.Output == nil || lost.Load() != 1 {
			t.Fatal(got, err, lost.Load())
		}
	})
	for _, id := range []string{task.ID, "other"} {
		task, err = l.Snapshot(ctx, Progress{TaskID: id}, false)
		if err != nil || task.State != "TASK_STATE_COMPLETED" || task.Executor.Verified != (id == "t") || (task.Output != nil) != (id == "t") {
			t.Fatal(task, err)
		}
		if id == "t" && (task.Executor.NodeID != "n" || task.Executor.AttemptID != "a" ||
			task.Executor.ResultDigest != receipt["outputSha256"]) {
			t.Fatal("incomplete signed task result")
		}
	}
	task, err = l.Snapshot(ctx, Progress{TaskID: "failed"}, false)
	if err != nil || task.State != "TASK_STATE_FAILED" || task.Output != nil {
		t.Fatal(task, err)
	}
	task, err = l.Snapshot(ctx, Progress{TaskID: "t"}, true)
	if err != nil || task.State != "TASK_STATE_CANCELED" {
		t.Fatal(task, err)
	}
}
