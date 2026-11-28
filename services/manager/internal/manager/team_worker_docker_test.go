package manager

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/websocket"
)

func TestTeamWorkerDockerLaunchAndDispatchThroughWSS(t *testing.T) {
	image := os.Getenv("WHIPPET_TEAM_TEST_WORKER_IMAGE")
	if image == "" {
		t.Skip("set WHIPPET_TEAM_TEST_WORKER_IMAGE to a local Worker image")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	nodeID := "team-docker-" + newID()
	workspace, supervisor := newID(), newID()
	broken := teamWorkerLaunch{teamWorkerIdentity{newID(), newID()}, workspace, supervisor, "builtin", time.Time{}}
	ready := teamWorkerLaunch{teamWorkerIdentity{newID(), newID()}, workspace, supervisor, "builtin", time.Time{}}
	neverStarted := teamWorkerLaunch{teamWorkerIdentity{newID(), newID()}, workspace, supervisor, "builtin", time.Now().Add(time.Minute).UTC()}
	nameLookup := dockerCLI{cfg: Config{ManagerID: nodeID}}
	shim := t.TempDir()
	marker := filepath.Join(shim, "injected")
	docker, err := exec.LookPath("docker")
	if err != nil {
		t.Fatal(err)
	}
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'" }
	// The shim fails only after the test node has created this launch's real container.
	shimSource := fmt.Sprintf(`#!/bin/sh
if [ "$1" = start ] && [ "$2" = %s ] && [ ! -f %s ]; then
    %s container inspect "$2" > /dev/null || exit 1
    touch %s
    exit 41
fi
exec %s "$@"
`, quote(nameLookup.teamWorkerName(broken.teamWorkerIdentity)), quote(marker), quote(docker), quote(marker), quote(docker))
	if err := os.WriteFile(filepath.Join(shim, "docker"), []byte(shimSource), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", shim+string(os.PathListSeparator)+os.Getenv("PATH"))
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 15*time.Second)
		defer stop()
		for _, worker := range []teamWorkerLaunch{broken, ready, neverStarted} {
			if err := nameLookup.RemoveTeamWorker(cleanup, worker); err != nil {
				t.Error(err)
			}
		}
	}()
	peers, frames := make(chan *websocket.Conn, 1), make(chan Envelope, 128)
	mux := http.NewServeMux()
	mux.Handle("/api/manager/connect", websocket.Handler(func(peer *websocket.Conn) {
		defer peer.Close()
		if peer.Request().Header.Get("Authorization") != "Bearer dedicated-test-node" {
			t.Error("wrong Node Bearer")
			return
		}
		peers <- peer
		for {
			var env Envelope
			if websocket.JSON.Receive(peer, &env) != nil {
				return
			}
			select {
			case frames <- env:
			case <-ctx.Done():
				return
			}
		}
	}))
	artifacts := make(chan string, 8)
	mux.HandleFunc("POST /api/manager/runs/{id}/artifacts/{name...}", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer dedicated-test-node" || !uuidPattern.MatchString(r.Header.Get("X-Attempt-Id")) {
			t.Error("artifact did not use the Node Bearer and attempt")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		artifacts <- r.PathValue("name")
		w.WriteHeader(http.StatusCreated)
	})
	server := httptest.NewTLSServer(mux)
	defer server.Close()
	dir := t.TempDir()
	ca := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	config := Config{ServerURL: server.URL, ServerCAFile: ca, Token: "dedicated-test-node", ManagerID: nodeID, WorkerImage: image, WorkDir: dir, MaxWorkers: 1, TeamNode: true}
	startNode := func() (*Manager, func()) {
		t.Helper()
		m, err := New(config)
		if err != nil {
			t.Fatal(err)
		}
		nodeCtx, stopNode := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() { done <- m.Run(nodeCtx) }()
		return m, sync.OnceFunc(func() {
			stopNode()
			if err := <-done; err != nil {
				t.Error(err)
			}
			if err := m.Close(); err != nil {
				t.Error(err)
			}
		})
	}
	m, stop := startNode()
	defer stop()
	var peer *websocket.Conn
	connect := func() {
		t.Helper()
		select {
		case peer = <-peers:
		case <-ctx.Done():
			t.Fatal("Node did not connect")
		}
	}
	read := func(kind string, accept func(Envelope) bool) Envelope {
		t.Helper()
		for {
			select {
			case env := <-frames:
				if env.ManagerID != nodeID {
					t.Fatal("invalid WSS node ID")
				}
				if env.Type == kind && (accept == nil || accept(env)) {
					return env
				}
			case <-ctx.Done():
				t.Fatalf("missing %s", kind)
			}
		}
	}
	receiveHello := func() {
		t.Helper()
		var hello struct{ Team teamNodeCapabilities }
		if json.Unmarshal(read("hello", nil).Payload, &hello) != nil || !slices.Equal(hello.Team.Operations, []string{"supervisor_probe", "launch", "stop"}) {
			t.Fatal("missing dedicated Node capabilities")
		}
	}
	connect()
	receiveHello()
	read("heartbeat", nil)
	send := func(env Envelope) {
		t.Helper()
		if err := websocket.JSON.Send(peer, env); err != nil {
			t.Fatal(err)
		}
	}
	ack := func(connectionID string, nonce string, reconciled bool) {
		send(message(nodeID, "heartbeat_ack", "", "", map[string]any{
			"admin": map[string]string{"connectionNonce": strings.Repeat(nonce, 32)},
			"team":  map[string]any{"version": 1, "connectionId": connectionID, "reconciled": reconciled},
		}))
	}
	ack(newID(), "a", true)
	assertWorkerState := func(worker teamWorkerLaunch, state, code string, reclaimed bool) {
		t.Helper()
		env := read(teamWorkerStateFrame, func(env Envelope) bool {
			var id teamWorkerIdentity
			return json.Unmarshal(env.Payload, &id) == nil && id == worker.teamWorkerIdentity
		})
		var got struct {
			teamWorkerIdentity
			State     string
			Code      *string
			Reclaimed bool
		}
		if !exactAdminFields(env.Payload, "workerId", "launchId", "state", "code", "reclaimed") || json.Unmarshal(env.Payload, &got) != nil ||
			got.teamWorkerIdentity != worker.teamWorkerIdentity || got.State != state || got.Reclaimed != reclaimed ||
			code == "" && got.Code != nil || code != "" && (got.Code == nil || *got.Code != code) {
			t.Fatalf("unexpected Worker state for %s: %s", worker.WorkerID, env.Payload)
		}
	}
	broken.DeadlineAt = time.Now().Add(time.Minute).UTC()
	send(message(nodeID, teamWorkerStartFrame, "", "", broken))
	assertWorkerState(broken, "failed", "launch_failed", false)
	assertWorkerState(broken, "failed", "launch_failed", true)
	failed, err := nameLookup.inspectTeamWorker(ctx, broken.teamWorkerIdentity, workspace)
	if _, injectErr := os.Stat(marker); injectErr != nil || err != nil || failed != nil {
		t.Fatal("failed Docker launch was not injected and reclaimed")
	}
	ready.DeadlineAt = time.Now().Add(time.Minute).UTC()
	send(message(nodeID, teamWorkerStartFrame, "", "", ready))
	assertWorkerState(ready, "ready", "", false)
	worker, err := nameLookup.inspectTeamWorker(ctx, ready.teamWorkerIdentity, workspace)
	if err != nil || worker == nil || !worker.running {
		t.Fatal("ready Worker does not represent a running Docker process")
	}
	send(message(nodeID, teamWorkerStartFrame, "", "", ready))
	assertWorkerState(ready, "ready", "", false)
	read("heartbeat", func(env Envelope) bool {
		var heartbeat struct {
			Admin struct{ FreeSlots int }
			Team  struct{ Workers []teamWorkerInventory }
		}
		return json.Unmarshal(env.Payload, &heartbeat) == nil && heartbeat.Admin.FreeSlots == 0 &&
			slices.Equal(heartbeat.Team.Workers, []teamWorkerInventory{{ready.teamWorkerIdentity, "ready"}})
	})
	const script = `import { test, expect } from '@playwright/test';
test('team reservation', () => { expect('managed').toBe('managed'); });`
	runID, attemptID := newID(), newID()
	dispatch := message(nodeID, "dispatch", runID, attemptID, Dispatch{Kind: "run", Script: script, TimeoutMS: 10000, ScriptOrigin: "manual",
		Team: &teamAssignment{SupervisorID: supervisor, WorkerID: ready.WorkerID, WorkspaceID: workspace, AssignmentVersion: 1}})
	send(dispatch)
	assertAttempt := func(env Envelope) bool { return env.RunID == runID && env.AttemptID == attemptID }
	read("ack", assertAttempt)
	result := read("result", assertAttempt)
	var outcome Result
	if json.Unmarshal(result.Payload, &outcome) != nil || outcome.Status != "succeeded" {
		t.Fatalf("normal Run did not succeed within the reserved Worker slot: %s", result.Payload)
	}
	child := journalRecord(m, attemptID)
	if !child.Reclaimed || child.Team == nil || child.Team.LaunchID != ready.LaunchID || len(artifacts) < 2 {
		t.Fatal("normal Run did not finish collection and child reclamation")
	}
	send(dispatch)
	read("ack", assertAttempt)
	if replay := read("result", assertAttempt); replay.MessageID != result.MessageID {
		t.Fatal("replayed dispatch changed the terminal receipt")
	}
	current, err := nameLookup.inspectTeamWorker(ctx, ready.teamWorkerIdentity, workspace)
	if err != nil || current == nil || !current.running || current.id != worker.id {
		t.Fatal("child reclamation or launch retry changed the parent Worker")
	}

	const sleepingScript = `import { test } from '@playwright/test';
test('cancel from reconnected Node', async () => { await new Promise(resolve => setTimeout(resolve, 25000)); });`
	cancelRun, cancelAttempt := newID(), newID()
	longDispatch := message(nodeID, "dispatch", cancelRun, cancelAttempt, Dispatch{Kind: "run", Script: sleepingScript, TimeoutMS: 30000, ScriptOrigin: "manual",
		Team: &teamAssignment{SupervisorID: supervisor, WorkerID: ready.WorkerID, WorkspaceID: workspace, AssignmentVersion: 2}})
	send(longDispatch)
	isCancelAttempt := func(env Envelope) bool { return env.RunID == cancelRun && env.AttemptID == cancelAttempt }
	read("ack", isCancelAttempt)
	read("event", func(env Envelope) bool {
		var event struct{ Kind string }
		return isCancelAttempt(env) && json.Unmarshal(env.Payload, &event) == nil && event.Kind == "started"
	})
	if err := peer.Close(); err != nil {
		t.Fatal(err)
	}
	connect()
	receiveHello()
	first := read("heartbeat", nil)
	var reconnect struct {
		Active []struct{ RunID, AttemptID string }
		Team   struct{ Workers []teamWorkerInventory }
	}
	if json.Unmarshal(first.Payload, &reconnect) != nil || len(reconnect.Active) != 1 ||
		reconnect.Active[0].RunID != cancelRun || reconnect.Active[0].AttemptID != cancelAttempt ||
		!slices.Equal(reconnect.Team.Workers, []teamWorkerInventory{{ready.teamWorkerIdentity, "ready"}}) {
		t.Fatalf("first reconnect heartbeat lost an active identity: %s", first.Payload)
	}
	connection := newID()
	ack(connection, "b", false)
	assertWorkerState(ready, "ready", "", false)
	if replay := read("result", assertAttempt); replay.MessageID != result.MessageID {
		t.Fatal("reconnect changed the first result receipt")
	}
	artifactCount := len(artifacts)
	send(message(nodeID, "cancel", newID(), cancelAttempt, struct{}{}))
	send(message(nodeID, "cancel", cancelRun, cancelAttempt, struct{}{}))
	cancelled := read("result", isCancelAttempt)
	if json.Unmarshal(cancelled.Payload, &outcome) != nil || outcome.Status != "cancelled" ||
		!journalRecord(m, cancelAttempt).Reclaimed || len(artifacts) != artifactCount {
		t.Fatalf("specified cancellation did not reclaim only that attempt: %s", cancelled.Payload)
	}
	send(message(nodeID, "cancel", cancelRun, cancelAttempt, struct{}{}))
	if replay := read("result", isCancelAttempt); replay.MessageID != cancelled.MessageID {
		t.Fatal("replayed cancellation changed its receipt")
	}
	if current, err := nameLookup.inspectTeamWorker(ctx, ready.teamWorkerIdentity, workspace); err != nil || current == nil || current.id != worker.id {
		t.Fatal("cancelling an attempt removed its parent")
	}

	// Simulate the next process finding a journaled attempt with no result and
	// a real Docker child still alive from before the restart.
	stop()
	lost := record{RunID: newID(), AttemptID: newID(), Kind: "run", Phase: "running",
		TimeoutMS: 10000, ScriptOrigin: "manual", ResultMessageID: newID(),
		Team: &teamAttemptBinding{teamAssignment{supervisor, ready.WorkerID, workspace, 3}, ready.LaunchID}}
	childName := nameLookup.name(lost)
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		if err := nameLookup.Remove(cleanup, lost); err != nil {
			t.Error(err)
		}
	}()
	if out, err := dockerCommand(ctx, "run", "--detach", "--pull=never", "--name", childName, "--network", "none",
		"--label", "whippet.manager.id="+nodeID, "--label", "whippet.team.worker.id="+ready.WorkerID, "--label", "whippet.team.launch.id="+ready.LaunchID,
		"--label", "whippet.team.worker.role=attempt", image, "node", "-e", "setInterval(() => {}, 3600000)").CombinedOutput(); err != nil {
		t.Fatalf("start Docker recovery fixture: %v %s", err, out)
	}
	if err := atomicJSON(m.journalPath(lost), lost); err != nil {
		t.Fatal(err)
	}
	restarted, stopRestarted := startNode()
	defer stopRestarted()
	connect()
	receiveHello()
	read("heartbeat", nil)
	connection = newID()
	ack(connection, "c", false)
	assertWorkerState(ready, "ready", "", false)
	isLostAttempt := func(env Envelope) bool { return env.RunID == lost.RunID && env.AttemptID == lost.AttemptID }
	reconciled := read("team.attempt_reconciled", isLostAttempt)
	if reconciled.MessageID != lost.ResultMessageID || string(reconciled.Payload) != `{"state":"outcome_unknown","reclaimed":true}` ||
		!journalRecord(restarted, lost.AttemptID).OutcomeUnknown {
		t.Fatalf("reconciliation did not preserve the original lost attempt: %s", reconciled.Payload)
	}
	if out, err := dockerCommand(ctx, "container", "ls", "--all", "--quiet", "--filter", "name=^/"+childName+"$").Output(); err != nil || len(out) != 0 {
		t.Fatalf("reconciliation preceded Docker child reclamation: %v %s", err, out)
	}
	send(message(nodeID, teamWorkerStopFrame, "", "", ready.teamWorkerIdentity))
	assertWorkerState(ready, "stopped", "cleanup_pending", false)
	assertWorkerState(ready, "stopped", "", true)
	if current, err := nameLookup.inspectTeamWorker(ctx, ready.teamWorkerIdentity, workspace); err != nil || current != nil {
		t.Fatal("stopped receipt preceded parent container reclamation")
	}
	read("heartbeat", func(env Envelope) bool {
		var heartbeat struct {
			Admin struct{ FreeSlots int }
			Team  struct{ Workers []teamWorkerInventory }
		}
		return json.Unmarshal(env.Payload, &heartbeat) == nil && heartbeat.Admin.FreeSlots == 1 && len(heartbeat.Team.Workers) == 0
	})
	send(message(nodeID, teamWorkerStopFrame, "", "", ready.teamWorkerIdentity))
	assertWorkerState(ready, "stopped", "", true)
	send(message(nodeID, teamWorkerStopFrame, "", "", neverStarted.teamWorkerIdentity))
	assertWorkerState(neverStarted, "stopped", "cleanup_pending", false)
	assertWorkerState(neverStarted, "stopped", "", true)
	ack(connection, "c", true)
	send(message(nodeID, teamWorkerStartFrame, "", "", neverStarted))
	assertWorkerState(neverStarted, "stopped", "", true)
}
