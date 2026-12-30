package manager

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWarmCancelDestroysBeforeRefill(t *testing.T) {
	m, d, ctx := lifecycleManager(t, 1)
	m.cfg.ManagedAuthor = true
	b := &blankWorker{id: newID(), retired: make(chan struct{})}
	m.blanks = make(chan *blankWorker, 1)
	m.blanks <- b
	dir := m.taskDir(record{BlankID: b.id})
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	env := message("manager-test", "dispatch", newID(), newID(), managedDispatch(t))
	task := d.add(env)
	_ = m.accept(ctx, env)
	awaitAttempt(t, d.started, env.AttemptID)
	loaded, err := loadRecords(m.cfg.WorkDir)
	if err != nil || loaded[env.AttemptID].BlankID != b.id {
		t.Fatal("missing recovery binding", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "marker"), []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.cancelAttempt(ctx, message("manager-test", "cancel", env.RunID, env.AttemptID, struct{}{})); err != nil {
		t.Fatal(err)
	}
	awaitAttempt(t, d.removing, env.AttemptID)
	select {
	case <-b.retired:
		t.Fatal("premature refill")
	default:
	}
	close(task.reclaim)
	m.wg.Wait()
	select {
	case <-b.retired:
	default:
		t.Fatal("missing retirement")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("task files retained")
	}
	next := record{Kind: "author", Gateway: true, AttemptID: newID()}
	if m.claimBlank(&next) != nil || m.taskDir(next) == dir {
		t.Fatal("reused worker")
	}
}

func TestWarmIsolation(t *testing.T) {
	m, _, _ := lifecycleManager(t, 1)
	r := record{Kind: "author", Gateway: true, AttemptID: newID()}
	if m.claimBlank(&r) != nil {
		t.Fatal("default must be cold")
	}
	b := &blankWorker{id: newID()}
	m.blanks = make(chan *blankWorker, 1)
	m.blanks <- b
	if m.claimBlank(&record{Kind: "author"}) != nil || m.claimBlank(&record{Kind: "run"}) != nil || m.claimBlank(&r) != b {
		t.Fatal("incorrect admission")
	}
	args := strings.Join((dockerCLI{}).createArgs(record{Kind: "author", BlankID: b.id}, m.taskDir(r)), " ")
	if !strings.HasSuffix(args, "--agent-gateway --blank") || strings.Contains(args, r.AttemptID) {
		t.Fatal("invalid blank launch")
	}
	if err := os.Mkdir(m.taskDir(r), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.taskDir(r), "marker"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.prepare(r, managedDispatch(t)); err == nil || !strings.Contains(err.Error(), "contaminated") {
		t.Fatal("dirty directory accepted", err)
	}
}

// fakeDocker puts a scripted docker first on PATH; $1 is the subcommand.
func fakeDocker(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\n"+script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestPreheatAcceptsOnlyTheReadyMarker(t *testing.T) {
	r := record{Kind: "author", BlankID: newID()}
	for name, c := range map[string]struct {
		start string
		ok    bool
	}{
		"ready":           {`: > "$WORK/.blank-ready"`, true},
		"unexpected file": {`: > "$WORK/script.ts"`, false},
		"extra file":      {`: > "$WORK/script.ts"; : > "$WORK/.blank-ready"`, false},
		"marker is a dir": {`mkdir "$WORK/.blank-ready"`, false},
		"start failed":    {`exit 1`, false},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("WORK", dir)
			fakeDocker(t, `[ "$1" = start ] || exit 0`+"\n"+c.start+"\n")
			err := (dockerCLI{}).preheat(t.Context(), r, dir)
			if (err == nil) != c.ok {
				t.Fatal(err)
			}
			if entries, _ := os.ReadDir(dir); c.ok && len(entries) != 0 {
				t.Fatal("the attempt would start in a dirty directory")
			}
		})
	}
}

func TestSweepRemovesOnlyUnownedBlanks(t *testing.T) {
	m, d, _ := lifecycleManager(t, 1)
	orphan, owned, finished := newID(), newID(), newID()
	m.mu.Lock()
	m.records["owned"] = record{AttemptID: "owned", BlankID: owned, Phase: "running"}
	m.records["finished"] = record{AttemptID: "finished", BlankID: finished, Phase: "complete"}
	m.mu.Unlock()
	runs := filepath.Join(m.cfg.WorkDir, "runs")
	keep := []string{blankPrefix + owned, blankPrefix + "not-an-id", newID()}
	gone := []string{blankPrefix + orphan, blankPrefix + finished}
	for _, name := range append(append([]string{}, keep...), gone...) {
		if err := os.Mkdir(filepath.Join(runs, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.sweepBlanks(); err != nil {
		t.Fatal(err)
	}
	for _, name := range keep {
		if _, err := os.Stat(filepath.Join(runs, name)); err != nil {
			t.Errorf("%s was removed", name)
		}
	}
	for _, name := range gone {
		if _, err := os.Stat(filepath.Join(runs, name)); !os.IsNotExist(err) {
			t.Errorf("%s was kept", name)
		}
	}
	if len(d.removing) != len(gone) {
		t.Fatalf("removed %d containers, want %d", len(d.removing), len(gone))
	}
}
