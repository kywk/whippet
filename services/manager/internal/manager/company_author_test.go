package manager

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompanyAuthorDispatchSnapshot(t *testing.T) {
	m, docker, ctx := lifecycleManager(t, 1)
	m.cfg.ManagedAuthor = true
	d := m7Dispatch(t, false)
	d.Gateway, d.Managed = true, true
	d.WorkspaceID, d.TestID = newID(), json.RawMessage(`"`+newID()+`"`)
	d.Author = v10Author(t)
	d.Author.CompanyAgent = &companyAuthorSettings{"company-fixture", "Follow the QA checklist.", "Use fixture terminology."}
	var err error
	d.Author.Runtime, err = os.ReadFile(filepath.Join("../../../../contracts/testdata/agent-runtime.json"))
	if err != nil {
		t.Fatal(err)
	}
	env := message("manager-test", "dispatch", newID(), newID(), d)
	docker.add(env)
	accept := func(env Envelope) {
		t.Helper()
		if err := m.accept(ctx, env); err != nil && err.Error() != "Manager is offline" {
			t.Fatal(err)
		}
	}
	accept(env)
	awaitAttempt(t, docker.started, env.AttemptID)
	loaded, err := loadRecords(m.cfg.WorkDir)
	if err != nil {
		t.Fatal(err)
	}
	record := loaded[env.AttemptID]
	data, err := os.ReadFile(filepath.Join(m.taskDir(record), "input.json"))
	var input WorkerInput
	if err != nil || json.Unmarshal(data, &input) != nil || !input.Gateway ||
		!sameCompanyAuthor(d.Author, input.Author) || !sameCompanyAuthor(d.Author, record.Author) {
		t.Fatal("company snapshot was lost between dispatch, journal and Worker input", err)
	}
	accept(env)
	for _, mutate := range []func(*AuthorTask){
		func(a *AuthorTask) { a.CompanyAgent = nil },
		func(a *AuthorTask) { a.CompanyAgent.Harness = "Changed checklist." },
		func(a *AuthorTask) {
			a.Skills = json.RawMessage(strings.ReplaceAll(string(a.Skills), strings.Repeat("a", 64), strings.Repeat("c", 64)))
		},
	} {
		var altered Dispatch
		if err := json.Unmarshal(env.Payload, &altered); err != nil {
			t.Fatal(err)
		}
		mutate(altered.Author)
		conflict := message("manager-test", "dispatch", env.RunID, env.AttemptID, altered)
		if err := m.accept(ctx, conflict); err == nil || !strings.Contains(err.Error(), "different dispatch") {
			t.Fatalf("attempt accepted a changed company snapshot: %v", err)
		}
	}
	d.Gateway = false
	if err := validDispatch(d); err == nil {
		t.Fatal("legacy dispatch accepted company settings")
	}
}
