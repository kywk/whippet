package corgi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestDiscoveryAndSend(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer token" {
			t.Error("missing token")
		}
		switch r.URL.Path {
		case "/gw/v1/projects/slug/agents":
			w.Header().Set("ETag", `"v1"`)
			if r.Header.Get("If-None-Match") == `"v1"` {
				w.WriteHeader(304)
				return
			}
			json.NewEncoder(w).Encode(AgentPage{Items: []Agent{{"bot", "http://" + r.Host + "/gw/v1/projects/id/agents/bot/.well-known/agent-card.json"}}})
		case "/gw/v1/projects/id/agents/bot/http/v1/message:send":
			var body Object
			if r.Method != "POST" || r.Header.Get("Content-Type") != "application/a2a+json" || r.Header.Get("A2A-Version") != "1.0" || r.Header.Get("A2A-Extensions") != ReceiptURI || json.NewDecoder(r.Body).Decode(&body) != nil || body["message"] == nil {
				t.Error("invalid send")
			}
			ioBody := `{"task":{"id":"t"}}`
			w.Write([]byte(ioBody))
		default:
			w.WriteHeader(403)
			w.Write([]byte(`{"title":"Denied","detail":"scope","status":403}`))
		}
	}))
	defer s.Close()
	c := NewClient(s.URL+"/gw", "token")
	ctx := context.Background()
	page, err := c.ListAgents(ctx, "slug", "")
	if err != nil || page.ETag != `"v1"` || page.Data == nil || len(page.Data.Items) != 1 {
		t.Fatal(page, err)
	}
	cached, err := c.ListAgents(ctx, "slug", page.ETag)
	if err != nil || !cached.NotModified || cached.Data != nil || cached.ETag != page.ETag {
		t.Fatal(cached, err)
	}
	a := page.Data.Items[0]
	if result, err := c.SendMessage(ctx, a, Object{"message": Object{"messageId": "m"}}); err != nil || result["task"] == nil {
		t.Fatal(result, err)
	}
	_, err = c.GetAgent(ctx, "slug", "other")
	var p *ProblemDetail
	if !errors.As(err, &p) || p.Status != 403 || p.Title != "Denied" || p.Detail != "scope" || p.Type != "about:blank" {
		t.Fatal(err)
	}
}
func TestReceipt(t *testing.T) {
	var data struct {
		Receipt  Object
		JWKS     JWKS
		JWSParts []string `json:"jwsParts"`
	}
	b, err := os.ReadFile("testdata/receipt.json")
	if err != nil || json.Unmarshal(b, &data) != nil {
		t.Fatal(err)
	}
	data.Receipt["jws"] = strings.Join(data.JWSParts, ".")
	verify := func(task, output string) bool { return VerifyReceipt(data.Receipt, data.JWKS, task, []byte(output)) }
	if !verify("t", "[]") || verify("other", "[]") || verify("t", "[ ]") {
		t.Fatal("invalid task or digest check")
	}
	data.Receipt["nodeId"] = "other"
	if verify("t", "[]") {
		t.Fatal("tampered claim")
	}
	data.Receipt["nodeId"] = "n"
	token := data.Receipt["jws"].(string)
	data.Receipt["jws"] = token[:len(token)-8] + "AAAAAAAA"
	if verify("t", "[]") {
		t.Fatal("tampered signature")
	}
}

func TestStreamMessage(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/gw/v1/projects/id/agents/bot/http/v1/message:stream" ||
			r.Header.Get("Authorization") != "Bearer token" || r.Header.Get("A2A-Extensions") != ReceiptURI ||
			r.Header.Get("A2A-Version") != "1.0" || r.Header.Get("Accept") != "text/event-stream" || r.Header.Get("Content-Type") != "application/a2a+json" {
			t.Error("invalid stream request")
		}
		var body Object
		if json.NewDecoder(r.Body).Decode(&body) != nil || body["message"] == nil {
			w.WriteHeader(403)
			io.WriteString(w, `{"title":"Denied"}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, ": ping\r\n\r\nevent: task\r\ndata: {\r\ndata:\"task\":{\"id\":\"a\"}}\r\n\r\ndata: {\"task\":{\"id\":\"b\"}}\n\n")
	}))
	defer s.Close()
	c := NewClient(s.URL+"/gw", "token")
	c.HTTPClient = s.Client()
	c.Timeout = 5 * time.Second
	agent := Agent{"bot", s.URL + "/gw/v1/projects/id/agents/bot/.well-known/agent-card.json"}
	ctx := context.Background()
	stream, err := c.StreamMessage(ctx, agent, Object{"message": Object{}})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	for _, id := range []string{"a", "b"} {
		event, err := stream.Next()
		task, _ := event["task"].(map[string]any)
		if err != nil || task["id"] != id {
			t.Fatalf("event %v: %v", event, err)
		}
	}
	if _, err := stream.Next(); err != io.EOF {
		t.Fatalf("expected EOF, got %v", err)
	}
	_, err = c.StreamMessage(ctx, agent, Object{})
	var problem *ProblemDetail
	if !errors.As(err, &problem) || problem.Status != 403 || problem.Title != "Denied" {
		t.Fatalf("unexpected error %v", err)
	}
}
