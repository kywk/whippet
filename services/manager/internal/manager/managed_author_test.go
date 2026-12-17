package manager

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func managedDispatch(t *testing.T) Dispatch {
	t.Helper()
	d := m7Dispatch(t, false)
	d.Gateway, d.Managed = true, true
	d.WorkspaceID, d.TestID = newID(), json.RawMessage(`"`+newID()+`"`)
	d.Author = v10Author(t)
	d.Author.CompanyAgent = &companyAuthorSettings{ID: "direct-source", Harness: "builtin"}
	var err error
	d.Author.Runtime, err = os.ReadFile(filepath.Join("../../../../contracts/testdata/agent-runtime.json"))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// Managed authoring needs neither Corgi nor the legacy gateway switch.
func TestManagedAuthorRunsWithoutCorgi(t *testing.T) {
	m, docker, ctx := lifecycleManager(t, 1)
	m.cfg.ManagedAuthor, m.cfg.GatewayAuthor = true, false
	d := managedDispatch(t)
	env := message("manager-test", "dispatch", newID(), newID(), d)
	docker.add(env)
	if err := m.accept(ctx, env); err != nil && err.Error() != "Manager is offline" {
		t.Fatal(err)
	}
	awaitAttempt(t, docker.started, env.AttemptID)
	loaded, err := loadRecords(m.cfg.WorkDir)
	if err != nil {
		t.Fatal(err)
	}
	r := loaded[env.AttemptID]
	data, err := os.ReadFile(filepath.Join(m.taskDir(r), "input.json"))
	var input WorkerInput
	if err != nil || json.Unmarshal(data, &input) != nil || !input.Gateway {
		t.Fatalf("Worker input must use the relay: %v", err)
	}
	if strings.Contains(string(data), "apiKey") || strings.Contains(string(data), "Bearer") {
		t.Fatal("Worker input carries a key")
	}
}

func TestManagedAuthorRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		managed bool
		mutate  func(*Dispatch)
	}{
		"manager lacks managedAuthor": {false, func(*Dispatch) {}},
		"managed without relay flag":  {true, func(d *Dispatch) { d.Gateway = false }},
		"managed non-author kind":     {true, func(d *Dispatch) { d.Kind, d.Author = "run", nil }},
	} {
		t.Run(name, func(t *testing.T) {
			m, docker, ctx := lifecycleManager(t, 1)
			m.cfg.ManagedAuthor = tc.managed
			d := managedDispatch(t)
			tc.mutate(&d)
			env := message("manager-test", "dispatch", newID(), newID(), d)
			docker.add(env)
			err := m.accept(ctx, env)
			if err == nil || err.Error() == "Manager is offline" {
				t.Fatalf("dispatch was accepted: %v", err)
			}
			select {
			case id := <-docker.started:
				t.Fatalf("Worker started for refused attempt %s", id)
			default:
			}
		})
	}
}

// A managed attempt occupies the only seat; a second dispatch is refused until reclaim.
func TestManagedAuthorKeepsCapacity(t *testing.T) {
	m, docker, ctx := lifecycleManager(t, 1)
	m.cfg.ManagedAuthor = true
	first := message("manager-test", "dispatch", newID(), newID(), managedDispatch(t))
	docker.add(first)
	if err := m.accept(ctx, first); err != nil && err.Error() != "Manager is offline" {
		t.Fatal(err)
	}
	awaitAttempt(t, docker.started, first.AttemptID)
	second := message("manager-test", "dispatch", newID(), newID(), managedDispatch(t))
	docker.add(second)
	if err := m.accept(ctx, second); err == nil || !strings.Contains(err.Error(), "slot is occupied") {
		t.Fatalf("second managed attempt: %v", err)
	}
}

func TestManagedAuthorConfigEnv(t *testing.T) {
	t.Setenv("SERVER_URL", "https://server.test")
	t.Setenv("MANAGER_TOKEN", "t")
	t.Setenv("MANAGER_ID", "m")
	t.Setenv("WORKER_IMAGE", "img")
	t.Setenv("WHIPPET_MANAGED_AUTHOR", "true")
	cfg, err := LoadConfig()
	if err != nil || !cfg.ManagedAuthor || cfg.GatewayAuthor {
		t.Fatalf("%+v %v", cfg, err)
	}
	t.Setenv("WHIPPET_MANAGED_AUTHOR", "yes")
	if _, err := LoadConfig(); err == nil {
		t.Fatal("invalid value accepted")
	}
}
