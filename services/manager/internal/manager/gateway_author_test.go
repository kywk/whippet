package manager

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The channel is the only way a Worker reaches a model, so the Worker must not
// be able to speak for another attempt, choose an endpoint, or queue requests.
func TestGatewayChannelForwardsOneRequestForItsOwnAttempt(t *testing.T) {
	type call struct{ path, auth, body string }
	calls := make(chan call, 4)
	release := make(chan string)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		calls <- call{r.URL.Path, r.Header.Get("Authorization"), string(body)}
		switch answer := <-release; answer {
		case "":
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"secret":"upstream detail"}`)
		default:
			_, _ = io.WriteString(w, answer)
		}
	}))
	defer server.Close()
	attempt, run, id := newID(), newID(), newID()
	out, in := io.Pipe()
	defer in.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := &gatewayWorkerChannel{ctx: ctx, cfg: Config{ServerURL: server.URL, Token: "synthetic"}, client: server.Client(), input: in,
		r: record{Kind: "author", Gateway: true, RunID: run, AttemptID: attempt}}
	replies := bufio.NewReader(out)
	reply := func() map[string]json.RawMessage {
		t.Helper()
		line, err := replies.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		var frame map[string]json.RawMessage
		if json.Unmarshal([]byte(line), &frame) != nil || string(frame["attemptId"]) != `"`+attempt+`"` || string(frame["requestId"]) != `"`+id+`"` {
			t.Fatalf("reply not bound to its request: %s", line)
		}
		return frame
	}
	received := func() call {
		t.Helper()
		select {
		case got := <-calls:
			return got
		case <-time.After(5 * time.Second):
			t.Fatal("request was not forwarded")
			return call{}
		}
	}
	model := `{"kind":"gateway_model_request","attemptId":"` + attempt + `","requestId":"` + id + `","request":{"input":[]}}`
	tool := `{"kind":"gateway_tool_request","attemptId":"` + attempt + `","requestId":"` + id + `","name":"read_draft","digest":"d"}`

	for name, line := range map[string]string{
		"another attempt": strings.Replace(model, attempt, newID(), 1),
		"extra field":     strings.Replace(model, `{`, `{"url":"https://elsewhere.invalid",`, 1),
		"malformed id":    strings.Replace(model, id, "x", 1),
		"oversized":       strings.Replace(model, `[]`, `["`+strings.Repeat("a", gatewayFrameLimit)+`"]`, 1),
	} {
		if !c.handle(line) {
			t.Errorf("%s fell through to the public log", name)
		}
	}
	if c.handle("ordinary output") || c.handle(`{"kind":"progress"}`) {
		t.Error("ordinary output was swallowed")
	}

	if !c.handle(model) || !c.handle(tool) {
		t.Fatal("frame not taken")
	}
	got := received()
	if got.path != "/api/manager/runs/"+run+"/attempts/"+attempt+"/agent-gateway/model" || got.auth != "Bearer synthetic" ||
		got.body != `{"requestId":"`+id+`","request":{"input":[]}}` {
		t.Fatalf("%+v", got)
	}
	release <- `{"output":[]}`
	if string(reply()["result"]) != `{"output":[]}` {
		t.Fatal("result lost")
	}
	if len(calls) != 0 {
		t.Fatal("a rejected or concurrent frame reached the Server")
	}

	next := func(answer string) map[string]json.RawMessage {
		t.Helper()
		eventually(t, func() bool { c.mu.Lock(); defer c.mu.Unlock(); return !c.pending })
		if !c.handle(tool) {
			t.Fatal("frame not taken")
		}
		if got := received(); !strings.HasSuffix(got.path, "/agent-gateway/tool-grant") {
			t.Fatalf("%+v", got)
		}
		release <- answer
		return reply()
	}
	if _, ok := next("")["result"]; ok {
		t.Fatal("a refusal exposed the upstream body")
	}
	if _, ok := next("not JSON")["result"]; ok {
		t.Fatal("an invalid body reached the Worker")
	}
}

func TestGatewayChannelNeedsHTTPSAndAManagedAuthor(t *testing.T) {
	c := &gatewayWorkerChannel{ctx: context.Background(), cfg: Config{ServerURL: "http://server.invalid"}, client: http.DefaultClient}
	if c.request(context.Background(), "model", gatewayWorkerRequest{}) != nil {
		t.Fatal("credentials sent without TLS")
	}
	for _, r := range []record{{Kind: "author"}, {Kind: "run", Gateway: true}} {
		c.r = r
		if c.handle(`{"kind":"gateway_model_request"}`) {
			t.Fatalf("%+v used the gateway", r)
		}
	}
}
