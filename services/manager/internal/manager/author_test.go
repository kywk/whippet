package manager

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func authorDispatch(t *testing.T) Dispatch {
	skill, version, session, revision := "test-author", "1", newID(), int64(1)
	tools := []string{"read_draft", "read_validation_report", "update_draft", "request_validation"}
	d := Dispatch{Kind: "author", ScriptOrigin: "ai", TimeoutMS: 180000, Author: &AuthorTask{
		ConversationID: newID(), BaseRevision: 1, Messages: []AuthorMessage{{Role: "user", Content: "synthetic test goal"}},
		SkillID: &skill, SkillVersion: &version, EditingSessionID: &session, ContextRevision: &revision, AllowedTools: &tools,
		SourceVersion: json.RawMessage("null"), ConversationSummary: json.RawMessage("null"),
	}}
	pinAuthorFixture(t, d.Author)
	return d
}

func TestAuthorWorkerUsesGatewayWithoutDeploymentCredentials(t *testing.T) {
	d := dockerCLI{cfg: Config{WorkerImage: "fixture", ManagerID: "synthetic"}}
	r := record{Kind: "author", Gateway: true}
	args := strings.Join(d.createArgs(r, t.TempDir()), " ")
	if !strings.HasSuffix(args, "fixture node dist/author/main.js --agent-gateway") || strings.Contains(args, "API_KEY") {
		t.Fatal("invalid author command", args)
	}
	env := workerCLIEnvironment([]string{"PATH=/bin", "WHIPPET_AI_API_KEY=synthetic", "OPENCODE_API_KEY=synthetic"})
	if strings.Join(env, " ") != "PATH=/bin" {
		t.Fatal("Docker inherited deployment credentials")
	}
}

func TestM12ContextProgressContainsOnlyBoundedCounts(t *testing.T) {
	for _, value := range []string{"1", "6", "12"} {
		if !authorContextPattern.MatchString("author:context:compacted:" + value) {
			t.Fatal("valid compaction count rejected")
		}
	}
	for _, value := range []string{"0", "13", "9999", "1 SECRET", "1\n", "https://example.invalid", "../secret"} {
		if authorContextPattern.MatchString("author:context:compacted:" + value) {
			t.Fatal("invalid progress value accepted")
		}
	}
}

func TestM3AuthorInputJournalAndArtifactIsolation(t *testing.T) {
	m, _, ctx := lifecycleManager(t, 1)
	d := authorDispatch(t)
	if err := validDispatch(d); err != nil {
		t.Fatal(err)
	}
	r := record{ScriptOrigin: d.ScriptOrigin, RunID: newID(), AttemptID: newID(), Kind: "author", Author: d.Author, Phase: "accepted", TimeoutMS: d.TimeoutMS, ResultMessageID: newID()}
	if err := m.store(r); err != nil {
		t.Fatal(err)
	}
	if err := m.prepare(r, d); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{m.journalPath(r), filepath.Join(m.taskDir(r), "input.json")} {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(body), "OPENCODE_API_KEY") || strings.Contains(string(body), "WHIPPET_AI_") {
			t.Fatal("AI environment leaked into task files")
		}
	}
	if err := os.Mkdir(filepath.Join(m.taskDir(r), "output"), 0700); err != nil {
		t.Fatal(err)
	}
	atomicJSON(filepath.Join(m.taskDir(r), "output", "result.json"), Result{Status: "succeeded"})
	atomicJSON(filepath.Join(m.taskDir(r), "output", "author.json"), map[string]any{"message": "合成草稿", "script": "candidate only", "requestValidation": true})
	result, artifacts := collectAttemptResult(r, m.taskDir(r), execution{ExitCode: 0})
	if result.Status != "succeeded" || len(artifacts) != 1 || artifacts[0] != "author.json" {
		t.Fatalf("unexpected author result: %+v %v", result, artifacts)
	}
	if artifactAllowed(record{Kind: "run"}, "author.json") || artifactAllowed(r, "report.html") {
		t.Fatal("artifact allowlist did not follow kind")
	}
	if err := m.upload(ctx, record{Kind: "run"}, "author.json"); err == nil {
		t.Fatal("ordinary run could upload author artifact")
	}
	atomicJSON(filepath.Join(m.taskDir(r), "output", "result.json"), Result{Status: "failed", Error: "synthetic-key-provider-error"})
	result, artifacts = collectAttemptResult(r, m.taskDir(r), execution{ExitCode: 1, Error: "synthetic-key-container-error"})
	if strings.Contains(result.Error, "synthetic-key") || len(artifacts) != 0 {
		t.Fatal("author failure leaked raw error or candidate")
	}
	loaded, err := loadRecords(m.cfg.WorkDir)
	if err != nil || loaded[r.AttemptID].Kind != "author" {
		t.Fatal("author kind did not survive journal reload")
	}
}

func TestM3AuthorSharesCapacityCancelAndDedup(t *testing.T) {
	m, d, ctx := lifecycleManager(t, 1)
	author := authorDispatch(t)
	dispatch := message("manager-test", "dispatch", newID(), newID(), author)
	task := d.add(dispatch)
	_ = m.accept(ctx, dispatch)
	awaitAttempt(t, d.started, dispatch.AttemptID)
	_ = m.accept(ctx, dispatch)
	if err := m.accept(ctx, dispatchForTest()); err == nil || !strings.Contains(err.Error(), "MAX_WORKERS") {
		t.Fatal("author did not share the run Worker slot")
	}
	if err := m.cancelAttempt(ctx, message("manager-test", "cancel", dispatch.RunID, dispatch.AttemptID, struct{}{})); err != nil {
		t.Fatal(err)
	}
	awaitAttempt(t, d.removing, dispatch.AttemptID)
	if activeCount(t, m) != 1 {
		t.Fatal("author cancellation released before cleanup")
	}
	close(task.reclaim)
	m.wg.Wait()
	r := journalRecord(m, dispatch.AttemptID)
	if r.Result.Status != "cancelled" || !r.Reclaimed || r.Kind != "author" {
		t.Fatalf("invalid author cancellation state: %+v", r)
	}
	_ = m.accept(context.Background(), dispatch)
	d.mu.Lock()
	defer d.mu.Unlock()
	if task.starts != 1 {
		t.Fatal("author attempt reran")
	}
}

func TestM3AuthorProgressOnlyAllowsFixedMetadata(t *testing.T) {
	m, _, _ := lifecycleManager(t, 1)
	r := record{Kind: "author", RunID: newID(), AttemptID: newID()}
	m.emit(r, "log", "raw provider body synthetic-key")
	m.emit(r, "log", "author:tool:1:browser_fill:succeeded secret arguments")
	if len(m.events) != 0 {
		t.Fatal("unsafe author log was forwarded")
	}
	m.emit(r, "log", "author:tool:1:browser_fill:succeeded")
	var payload struct{ Message string }
	json.Unmarshal((<-m.events).Payload, &payload)
	if payload.Message != "author:tool:1:browser_fill:succeeded" {
		t.Fatal("fixed author progress was not forwarded")
	}
}

func TestM3AuthorOptionalValidationSnapshot(t *testing.T) {
	d := authorDispatch(t)
	if err := validDispatch(d); err != nil {
		t.Fatal(err)
	}
	d.Author.Validation = &AuthorValidation{RunID: newID(), Status: "failed", Error: "synthetic assertion summary"}
	if err := validDispatch(d); err != nil {
		t.Fatal(err)
	}
	m, _, _ := lifecycleManager(t, 1)
	r := record{ScriptOrigin: "manual", RunID: newID(), AttemptID: newID(), Kind: "author"}
	if err := m.prepare(r, d); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(m.taskDir(r), "input.json"))
	if err != nil {
		t.Fatal(err)
	}
	var parsed WorkerInput
	if err := json.Unmarshal(data, &parsed); err != nil || parsed.Author.Validation.Error != d.Author.Validation.Error {
		t.Fatal("validation snapshot was not forwarded")
	}
	d.Author.Validation.Error = strings.Repeat("字", 4001)
	if err := validDispatch(d); err == nil {
		t.Fatal("oversized validation error was accepted")
	}
	if !authorProgressPattern.MatchString("author:tool:1:read_validation_report:succeeded") {
		t.Fatal("validation progress was not allowed")
	}
}
