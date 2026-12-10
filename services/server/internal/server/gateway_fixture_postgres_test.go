//go:build integration

package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/whippet/whippet/services/server/internal/agentgateway"
)

const fixtureCorgiWorkspace = "whippet-corgi-fixture"

func gatewayFixtureVault(t *testing.T, p *Postgres) {
	t.Helper()
	if p.Secrets != nil {
		return
	}
	var err error
	p.Secrets, err = NewSecretVault("QkJCQkJCQkJCQkJCQkJCQkJCQkJCQkJCQkJCQkJCQkI=")
	if err != nil {
		t.Fatal(err)
	}
}

func gatewayFixtureRoute(project, key, author, external, browser string) gatewayRouteUpdate {
	target := func(id string) *GatewayWorkspaceTarget {
		if id == "" {
			return nil
		}
		return &GatewayWorkspaceTarget{Type: "agent", ID: id}
	}
	workspace := fixtureCorgiWorkspace
	return gatewayRouteUpdate{Mode: "gateway", CorgiWorkspaceID: &workspace, CorgiProjectID: &project, ProjectKey: &key,
		AuthorTarget: target(author), ExternalTarget: target(external), BrowserTarget: target(browser)}
}

func gatewayFixtureTargets(w http.ResponseWriter, ids ...string) {
	out := agentgateway.TargetsResponse{PublicationRevision: 1}
	for _, id := range ids {
		out.Targets = append(out.Targets, agentgateway.PublishedTarget{Target: agentgateway.Target{Type: "agent", ID: id}})
	}
	writeJSON(w, http.StatusOK, out)
}

func gatewayFixtureSession(t *testing.T, w http.ResponseWriter, r *http.Request, node, kind, route string,
	assignments []agentgateway.Assignment, onHeartbeat func([]agentgateway.Lease)) bool {
	t.Helper()
	path := "/v1/nodes/" + node
	beat := agentgateway.Heartbeat{Assignments: assignments, IntervalSeconds: 2, LeaseTTLSeconds: 10}
	beat.Agent.ID, beat.Agent.Kind, beat.Agent.Route, beat.Agent.Status = node, kind, route, "online"
	switch r.Method + " " + r.URL.Path {
	case "POST " + path + "/register":
		var in struct {
			Kind        string                             `json:"kind"`
			ModelRoute  string                             `json:"model_route"`
			Models      []string                           `json:"ready_model_ids"`
			Resources   *agentgateway.ResourceCapabilities `json:"agent_resource_capabilities"`
			WorkerPools []agentgateway.WorkerPool          `json:"worker_pools"`
		}
		if json.NewDecoder(r.Body).Decode(&in) != nil || in.Kind != kind || in.ModelRoute != route ||
			in.Models == nil || (len(in.Models) == 0) != (kind == "worker") || in.Resources == nil ||
			!slices.Equal(in.Resources.ManifestVersions, []int{2}) || !slices.Equal(in.Resources.RuntimeCapabilities, []string{"layered_load"}) {
			t.Error("incorrect single-track node registration")
			w.WriteHeader(http.StatusBadRequest)
			break
		}
		if kind == "worker" && (len(in.WorkerPools) != 1 || in.WorkerPools[0] != (agentgateway.WorkerPool{
			PoolID: "default", Capacity: 1, ProviderID: "fixture-provider", Model: "fixture-external-model",
		})) || kind == "manager" && len(in.WorkerPools) != 0 {
			t.Error("incorrect Worker pool registration")
		}
		writeJSON(w, http.StatusOK, beat)
	case "POST " + path + "/sessions":
		writeJSON(w, http.StatusCreated, map[string]any{
			"session_id": "fixture-session", "epoch": 1, "heartbeat_interval_seconds": 2, "lease_ttl_seconds": 10, "poll_wait_max_seconds": 1,
			"transports": map[string]string{"websocket": path + "/sessions/fixture-session/stream", "long_poll": path + "/sessions/fixture-session/poll"},
		})
	case "GET " + path + "/sessions/fixture-session/stream":
		w.WriteHeader(http.StatusUpgradeRequired)
	case "POST " + path + "/sessions/fixture-session/poll":
		var in struct {
			Leases []agentgateway.Lease `json:"leases"`
		}
		if json.NewDecoder(r.Body).Decode(&in) != nil {
			t.Error("invalid heartbeat")
			w.WriteHeader(http.StatusBadRequest)
			break
		}
		if onHeartbeat != nil {
			onHeartbeat(in.Leases)
		}
		writeJSON(w, http.StatusOK, agentgateway.SessionState{Heartbeat: beat, Type: "state", WorkAvailable: len(assignments) > 0})
	case "DELETE " + path + "/sessions/fixture-session":
		w.WriteHeader(http.StatusNoContent)
	default:
		return false
	}
	return true
}

func waitGatewayFixture(t *testing.T, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out waiting for Gateway fixture")
}

func startGatewayFixtureSession(t *testing.T, p *Postgres, ctx context.Context, external bool) {
	t.Helper()
	ctx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	go func() {
		done <- (&gatewayController{store: p, external: external}).runSession(ctx, log, nil)
	}()
	t.Cleanup(func() {
		stop()
		if err := <-done; err != nil && ctx.Err() == nil {
			t.Error(err)
		}
	})
	if external {
		waitGatewayFixture(t, func() bool {
			session := &p.gateway.externalSession
			session.mu.Lock()
			defer session.mu.Unlock()
			return session.ready
		})
	}
}
