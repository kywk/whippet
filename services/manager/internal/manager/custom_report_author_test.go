package manager

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestCustomReportAuthorSnapshotAndPreviewRevision(t *testing.T) {
	m, _, _ := lifecycleManager(t, 1)
	a := v10Author(t)
	requestID := newID()
	a.CustomReport = &authorCustomReport{DraftRevision: a.BaseRevision, StateRevision: 2, ValidationReady: true, BehaviorConfirmed: true, Decision: "configure", PreviewRequestID: &requestID}
	if err := validAuthorMetadata(a, nil); err != nil {
		t.Fatal(err)
	}
	d := m7Dispatch(t, false)
	d.Author = a
	for _, dispatch := range []Dispatch{d, {Kind: "run", ScriptOrigin: "manual", Script: d.Script, TimeoutMS: 1000, CustomReport: json.RawMessage(`{"schemaVersion":1,"items":[]}`), Revision: &a.BaseRevision}} {
		raw, err := json.Marshal(dispatch)
		var decoded Dispatch
		if err != nil || json.Unmarshal(raw, &decoded) != nil || validDispatch(decoded) != nil {
			t.Fatalf("valid CR2 dispatch rejected for %s", dispatch.Kind)
		}
		r := record{ScriptOrigin: "manual", RunID: newID(), AttemptID: newID(), Kind: dispatch.Kind}
		if err := m.prepare(r, decoded); err != nil {
			t.Fatal(err)
		}
		body, err := os.ReadFile(filepath.Join(m.taskDir(r), "input.json"))
		var input WorkerInput
		if err != nil || json.Unmarshal(body, &input) != nil {
			t.Fatal("invalid Worker input")
		}
		if dispatch.Kind == "author" && (input.Author == nil || input.Author.CustomReport == nil || input.Author.CustomReport.PreviewRequestID == nil ||
			*input.Author.CustomReport.PreviewRequestID != requestID || input.Author.CustomReport.DraftRevision != a.BaseRevision) {
			t.Fatal("author report snapshot did not reach Worker input")
		}
		if dispatch.Kind == "run" && (input.Revision == nil || *input.Revision != a.BaseRevision || input.VersionID != "" || string(input.CustomReport) != string(dispatch.CustomReport)) {
			t.Fatal("preview revision did not reach Worker input")
		}
	}
	raw, _ := json.Marshal(a)
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields)
	for _, bad := range []string{
		`null`,
		`{"draftRevision":4,"stateRevision":2,"validationReady":true,"behaviorConfirmed":true,"decision":"configure"}`,
		`{"draftRevision":3,"stateRevision":null,"validationReady":true,"behaviorConfirmed":true,"decision":"configure"}`,
		`{"draftRevision":3,"stateRevision":2,"validationReady":true,"decision":"configure"}`,
		`{"draftRevision":3,"stateRevision":2,"validationReady":true,"behaviorConfirmed":true,"decision":"configure","latestPreviewId":null}`,
		`{"draftRevision":3,"stateRevision":2,"validationReady":true,"behaviorConfirmed":true,"decision":"configure","anotherField":false}`,
	} {
		fields["customReport"] = json.RawMessage(bad)
		payload, _ := json.Marshal(fields)
		var decoded AuthorTask
		if json.Unmarshal(payload, &decoded) == nil {
			t.Fatalf("accepted invalid report snapshot %s", bad)
		}
	}
	for _, bad := range []string{
		`{"kind":"run","script":"fixture","timeoutMs":1000,"revision":3}`,
		`{"kind":"run","script":"fixture","timeoutMs":1000,"revision":null,"customReport":{"schemaVersion":1,"items":[]}}`,
		`{"kind":"run","script":"fixture","timeoutMs":1000,"revision":0,"customReport":{"schemaVersion":1,"items":[]}}`,
	} {
		var decoded Dispatch
		if json.Unmarshal([]byte(bad), &decoded) == nil && validDispatch(decoded) == nil {
			t.Fatalf("accepted invalid preview dispatch %s", bad)
		}
	}
}

func TestCustomReportHarnessRoutesOnlyPinnedQATools(t *testing.T) {
	registry, err := loadToolRegistry()
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range registry.Tools {
		if customReportTool(tool.Name) && tool.Side == "server" {
			names = append(names, tool.Name)
		}
	}
	if len(names) == 0 {
		t.Skip("requires the CR2 shared tool registry")
	}
	if len(names) != 3 {
		t.Fatal("incomplete custom report tool registry")
	}
	_, _, ctx := lifecycleManager(t, 1)
	a := v10Author(t)
	a.AllowedTools = &names
	previewRequest, previewID := newID(), newID()
	a.CustomReport = &authorCustomReport{DraftRevision: a.BaseRevision, StateRevision: 1, ValidationReady: true, BehaviorConfirmed: true, Decision: "configure",
		Candidate: json.RawMessage(`{"schemaVersion":1,"items":[]}`), PreviewRequestID: &previewRequest}
	if err := validAuthorMetadata(a, nil); err != nil {
		t.Fatal(err)
	}
	r := record{ScriptOrigin: "manual", RunID: newID(), AttemptID: newID(), Kind: "author", TimeoutMS: 180000, Author: a}
	args := map[string]string{
		"propose_custom_report":         `{"stateRevision":1,"settings":{"schemaVersion":1,"items":[]}}`,
		"request_custom_report_preview": `{"stateRevision":2,"requestId":"` + previewRequest + `"}`,
		"read_custom_report_preview":    `{"previewId":"` + previewID + `"}`,
	}
	var requests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		requests.Add(1)
		var body struct {
			CallID    string          `json:"callId"`
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if json.NewDecoder(req.Body).Decode(&body) != nil || req.Header.Get("Authorization") != "Bearer synthetic" ||
			req.URL.Path != "/api/manager/runs/"+r.RunID+"/attempts/"+r.AttemptID+"/tools" || args[body.Name] != string(body.Arguments) {
			t.Error("CR2 tool call changed its binding or arguments")
		}
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]any{"runId": r.RunID, "attemptId": r.AttemptID, "callId": body.CallID, "result": map[string]string{"status": "fixture"}})
	}))
	defer server.Close()
	sink := &frameSink{frames: make(chan []byte, 4)}
	channel := &toolChannel{ctx: ctx, cfg: Config{ServerURL: server.URL, Token: "synthetic"}, r: r, input: sink, client: server.Client()}
	call := func(name, parameters string, allowed bool) {
		t.Helper()
		q := toolRequest{Kind: "tool_request", RequestID: newID(), AttemptID: r.AttemptID, Name: name, Arguments: json.RawMessage(parameters)}
		if !channel.handle(encodeTool(t, q)) {
			t.Fatal("tool frame escaped the Manager Harness")
		}
		reply := nextToolReply(t, sink)
		if reply.RequestID != q.RequestID || reply.AttemptID != r.AttemptID || (reply.Error == "") != allowed {
			t.Fatalf("unexpected reply for %s: %+v", name, reply)
		}
	}
	for _, name := range names {
		if !authorProgressPattern.MatchString("author:tool:1:"+name+":succeeded") || authorProgressPattern.MatchString("author:tool:1:"+name+":succeeded extra") {
			t.Fatal("invalid progress frame policy")
		}
		call(name, args[name], true)
	}
	call("request_custom_report_preview", strings.Replace(args["request_custom_report_preview"], previewRequest, newID(), 1), false)
	call("propose_custom_report", `{"stateRevision":1,"stateRevision":2,"settings":{"schemaVersion":1,"items":[]}}`, false)
	a.CustomReport.BehaviorConfirmed = false
	call("read_custom_report_preview", args["read_custom_report_preview"], false)
	a.CustomReport = nil
	if validAuthorMetadata(a, nil) == nil {
		t.Fatal("report tools allowed without their frozen context")
	}
	if requests.Load() != 3 {
		t.Fatalf("unexpected count of Server tool calls: %d", requests.Load())
	}
}
