package manager

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/websocket"
)

type teamProbeTestRuntime struct {
	docker  provisionRuntime
	holdID  string
	release <-chan struct{}
}

func (r teamProbeTestRuntime) Probe(ctx context.Context, record provisionRecord, dir string, resolve func(context.Context) (string, error)) probeOutcome {
	if r.docker != nil {
		return r.docker.Probe(ctx, record, dir, resolve)
	}
	key, err := resolve(ctx)
	if err != nil {
		return failedProbe("key_missing")
	}
	if key != "adm-synthetic-key-a" {
		return failedProbe("provider_auth_failed")
	}
	return probeOutcome{Status: "succeeded"}
}

func (r teamProbeTestRuntime) RemoveProbe(ctx context.Context, id string) error {
	if id == r.holdID {
		select {
		case <-r.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if r.docker != nil {
		return r.docker.RemoveProbe(ctx, id)
	}
	return nil
}

func TestTeam16SupervisorProbeThroughWSS(t *testing.T) {
	raw, err := os.ReadFile("../../../../contracts/testdata/agent-team.json")
	var fixtures struct {
		Cases []struct {
			ID         string
			Frame      Envelope
			ReplyFrame Envelope
		}
	}
	if err != nil || json.Unmarshal(raw, &fixtures) != nil {
		t.Fatal("missing v16 contract fixtures")
	}
	var wire struct {
		supervisorKeyRequest
		WorkspaceID string          `json:"workspaceId"`
		Runtime     runtimeSnapshot `json:"runtime"`
		DeadlineAt  time.Time       `json:"deadlineAt"`
	}
	var ack struct {
		Admin struct{ ConnectionNonce string }
		Team  struct{ ConnectionID string }
	}
	for _, fixture := range fixtures.Cases {
		switch fixture.ID {
		case "send_managed_probe":
			if json.Unmarshal(fixture.Frame.Payload, &wire) != nil {
				t.Fatal("invalid v16 probe fixture")
			}
		case "team_node_initial_inventory":
			if json.Unmarshal(fixture.ReplyFrame.Payload, &ack) != nil {
				t.Fatal("invalid v16 acknowledgement fixture")
			}
		}
	}
	if !wire.supervisorKeyRequest.valid() || !managerNonce.MatchString(ack.Admin.ConnectionNonce) {
		t.Fatal("incomplete v16 fixtures")
	}
	image := os.Getenv("WHIPPET_ADM14_SYNTHETIC_WORKER_IMAGE")
	if image != "" {
		// The Docker fixture implements the existing v12 provider profile.
		wire.Runtime = admFixture(t).Runtime
	}
	ctx, stop := context.WithTimeout(context.Background(), 35*time.Second)
	defer stop()
	peers, frames := make(chan *websocket.Conn, 2), make(chan Envelope, 32)
	mux := http.NewServeMux()
	mux.Handle("/team-fixture/api/manager/connect", websocket.Handler(func(conn *websocket.Conn) {
		defer conn.Close()
		peers <- conn
		for {
			var frame Envelope
			if websocket.JSON.Receive(conn, &frame) != nil {
				return
			}
			select {
			case frames <- frame:
			case <-ctx.Done():
				return
			}
		}
	}))
	var keyRequests atomic.Int32
	current := wire.supervisorKeyRequest
	workspaceID := wire.WorkspaceID
	staleID, wrongEchoID, cancelledID := newID(), newID(), newID()
	mux.HandleFunc("/team-fixture"+supervisorProbeKeyPath, func(w http.ResponseWriter, r *http.Request) {
		keyRequests.Add(1)
		raw, err := io.ReadAll(io.LimitReader(r.Body, 16<<10))
		var got supervisorKeyRequest
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer fixture-node" || r.Header.Get("X-Whippet-Manager-Session") != ack.Admin.ConnectionNonce ||
			err != nil || !exactAdminFields(raw, "probeId", "supervisorId", "configVersion", "secretVersion") || json.Unmarshal(raw, &got) != nil {
			t.Error("invalid supervisor Key request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if got.ProbeID == staleID && got.ConfigVersion == current.ConfigVersion-1 {
			w.WriteHeader(http.StatusConflict)
			return
		}
		if got.SupervisorID != current.SupervisorID || got.ConfigVersion != current.ConfigVersion || got.SecretVersion != current.SecretVersion ||
			(got.ProbeID != current.ProbeID && got.ProbeID != wrongEchoID) {
			t.Error("unexpected Key resolution identity")
			w.WriteHeader(http.StatusConflict)
			return
		}
		if got.ProbeID == wrongEchoID {
			got.ConfigVersion++
		}
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(struct {
			supervisorKeyRequest
			WorkspaceID string `json:"workspaceId"`
			APIKey      string `json:"apiKey"`
		}{got, workspaceID, "adm-synthetic-key-a"})
	})
	server := httptest.NewTLSServer(mux)
	defer server.Close()
	dir := t.TempDir()
	ca := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	m, err := New(Config{ManagerID: "node-a", ServerURL: server.URL + "/team-fixture", ServerCAFile: ca, Token: "fixture-node", WorkDir: dir, WorkerImage: image, MaxWorkers: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	var docker provisionRuntime
	if image != "" {
		m.configureWorkerCapabilities(ctx)
		if m.admin == nil {
			t.Fatal("unable to inspect the synthetic Worker image")
		}
		docker = m.provisionRuntime
	} else {
		m.admin = &adminCapabilities{workerCapabilities: workerCapabilities{Version: 1, Engines: []string{wire.Runtime.Engine}, Skills: []string{"test-author"}}, WorkerRevision: strings.Repeat("a", 64)}
	}
	release := make(chan struct{})
	reclaim := sync.OnceFunc(func() { close(release) })
	m.provisionRuntime = teamProbeTestRuntime{docker: docker, holdID: "supervisor-" + current.ProbeID, release: release}
	defer func() { stop(); reclaim(); m.wg.Wait() }()
	buffered := make(map[string][]Envelope)
	read := func(kind string) Envelope {
		t.Helper()
		if queued := buffered[kind]; len(queued) != 0 {
			buffered[kind] = queued[1:]
			return queued[0]
		}
		for {
			select {
			case frame := <-frames:
				if frame.ManagerID != m.cfg.ManagerID || frame.ProtocolVersion != 1 {
					t.Fatal("WSS envelope lost node identity")
				}
				if frame.Type == kind {
					return frame
				}
				buffered[frame.Type] = append(buffered[frame.Type], frame)
			case <-ctx.Done():
				t.Fatalf("missing %s", kind)
			}
		}
	}
	send := func(peer *websocket.Conn, kind string, value any) {
		t.Helper()
		if err := websocket.JSON.Send(peer, message(m.cfg.ManagerID, kind, "", "", value)); err != nil {
			t.Fatal(err)
		}
	}
	connect := func() (*websocket.Conn, <-chan error) {
		t.Helper()
		done := make(chan error, 1)
		go func() { done <- m.session(ctx) }()
		var peer *websocket.Conn
		select {
		case peer = <-peers:
		case <-ctx.Done():
			t.Fatal("missing node connection")
		}
		var hello struct {
			Team  *teamNodeCapabilities
			Admin *adminCapabilities
		}
		if json.Unmarshal(read("hello").Payload, &hello) != nil || hello.Admin == nil || hello.Team == nil ||
			hello.Team.Version != 1 || !slices.Equal(hello.Team.Operations, []string{"supervisor_probe"}) {
			t.Fatal("missing v16 supervisor-probe capability")
		}
		return peer, done
	}
	assertInventory := func(probes []string, free int) {
		t.Helper()
		for {
			var heartbeat struct {
				Admin struct {
					FreeSlots          int
					ActiveProvisionIDs []string
				}
				Team struct {
					Workers        []json.RawMessage
					ActiveProbeIDs []string
				}
			}
			if json.Unmarshal(read("heartbeat").Payload, &heartbeat) != nil || heartbeat.Team.Workers == nil || len(heartbeat.Team.Workers) != 0 ||
				heartbeat.Team.ActiveProbeIDs == nil || heartbeat.Admin.ActiveProvisionIDs == nil || len(heartbeat.Admin.ActiveProvisionIDs) != 0 {
				t.Fatal("invalid v16 inventory")
			}
			if slices.Equal(heartbeat.Team.ActiveProbeIDs, probes) {
				if heartbeat.Admin.FreeSlots != free {
					t.Fatal("supervisor probe not counted in shared capacity")
				}
				return
			}
		}
	}
	acknowledge := func(peer *websocket.Conn, id string, reconciled bool) {
		send(peer, "heartbeat_ack", map[string]any{
			"admin": map[string]string{"connectionNonce": ack.Admin.ConnectionNonce},
			"team":  map[string]any{"version": 1, "connectionId": id, "reconciled": reconciled},
		})
	}
	assertResult := func(id, status, code string, reclaimed bool) {
		t.Helper()
		for {
			frame := read(supervisorResultFrame)
			var got supervisorProbeResult
			if !exactAdminFields(frame.Payload, "probeId", "status", "code", "reclaimed") || json.Unmarshal(frame.Payload, &got) != nil ||
				!got.valid() || frame.RunID != "" || frame.AttemptID != "" {
				t.Fatal("invalid v16 probe result")
			}
			if got.ProbeID == id && got.Reclaimed == reclaimed {
				if got.Status != status || (code == "" && got.Code != nil) || (code != "" && (got.Code == nil || *got.Code != code)) {
					t.Fatalf("unexpected probe outcome for %s: %s", id, got.Status)
				}
				return
			}
		}
	}
	peer, done := connect()
	assertInventory(nil, 1)
	acknowledge(peer, ack.Team.ConnectionID, false)
	wire.DeadlineAt = time.Now().Add(30 * time.Second).UTC()
	send(peer, supervisorProbeFrame, wire)
	send(peer, supervisorCancelFrame, map[string]string{"probeId": cancelledID})
	assertResult(cancelledID, "cancelled", "", true)
	m.mu.Lock()
	_, prematurelyAdmitted := m.provisions["supervisor-"+current.ProbeID]
	m.mu.Unlock()
	if prematurelyAdmitted || keyRequests.Load() != 0 {
		t.Fatal("probe started before WSS reconciliation")
	}
	acknowledge(peer, ack.Team.ConnectionID, true)
	wire.DeadlineAt = time.Now().Add(30 * time.Second).UTC()
	send(peer, supervisorProbeFrame, wire)
	assertInventory([]string{current.ProbeID}, 0)
	assertResult(current.ProbeID, "succeeded", "", false)
	reclaim()
	assertResult(current.ProbeID, "succeeded", "", true)
	assertInventory(nil, 1)
	send(peer, supervisorProbeFrame, wire)
	assertResult(current.ProbeID, "succeeded", "", true)

	wire.ProbeID = cancelledID
	send(peer, supervisorProbeFrame, wire)
	assertResult(cancelledID, "cancelled", "", true)
	wire.ProbeID, wire.ConfigVersion = staleID, current.ConfigVersion-1
	send(peer, supervisorProbeFrame, wire)
	assertResult(staleID, "failed", "key_missing", true)
	wire.ProbeID, wire.ConfigVersion = wrongEchoID, current.ConfigVersion
	send(peer, supervisorProbeFrame, wire)
	assertResult(wrongEchoID, "failed", "key_missing", true)
	_ = peer.Close()
	<-done
	m.wg.Wait()
	config, admin := m.cfg, m.admin
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	restarted.admin = admin
	m = restarted
	peer, done = connect()
	assertInventory(nil, 1)
	acknowledge(peer, newID(), false)
	assertResult(current.ProbeID, "succeeded", "", true)
	_ = peer.Close()
	<-done
	if got := keyRequests.Load(); got != 3 {
		t.Fatalf("expected three Key requests after replay and refusal, got %d", got)
	}
}

func admFixture(t *testing.T) provisionRequest {
	t.Helper()
	raw, err := os.ReadFile("../../../../contracts/testdata/agent-runtime.json")
	var runtime runtimeSnapshot
	if err != nil || !validRuntimeSnapshot(raw) || json.Unmarshal(raw, &runtime) != nil {
		t.Fatal("invalid runtime fixture")
	}
	return provisionRequest{OperationID: newID(), AgentID: newID(), WorkspaceID: newID(), SecretVersion: 1, Runtime: runtime, DeadlineAt: time.Now().Add(20 * time.Second).UTC()}
}
