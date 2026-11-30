package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

// The same Whippet model allowlist is used by both routes. A direct node may
// only advertise the subset for which it actually has a provider binding.
func TestGatewayDirectRegistration(t *testing.T) {
	t.Setenv("TEST_WHIPPET_DIRECT_CREDENTIAL", "fixture-provider-only")
	project := "test-project"
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/corgi/v1/nodes/author/register" || r.Header.Get("Authorization") != "Bearer node-token" {
			t.Errorf("unexpected registration target")
			http.NotFound(w, r)
			return
		}
		var body struct {
			Kind       string              `json:"kind"`
			ModelRoute string              `json:"model_route"`
			Ready      map[string][]string `json:"ready_models"`
			Legacy     []string            `json:"ready_model_ids"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Kind != "manager" || body.ModelRoute != "node_direct" ||
			len(body.Ready) != 1 || !slices.Equal(body.Ready[project], []string{"ready"}) || body.Legacy != nil {
			t.Errorf("invalid readiness: %+v, %v", body, err)
		}
		_, _ = w.Write([]byte(`{"agent":{"node_id":"author","kind":"worker","model_route":"node_direct"}}`))
	}))
	defer gateway.Close()
	config := AgentGatewayConfig{
		URL: gateway.URL + "/corgi", ProjectID: project, ProjectKey: "consumer-token",
		NodeID: "author", NodeToken: "node-token", ManagerID: "manager",
		ModelIDs: []string{"ready", "unbound"}, ModelRoute: "node_direct",
		DirectModelsJSON: `{"ready":{"endpoint":"https://provider.example.test/v1/chat/completions","model":"test","credential_env":"TEST_WHIPPET_DIRECT_CREDENTIAL"}}`,
	}
	store := &Postgres{}
	if err := store.ConfigureAgentGateway(config); err != nil {
		t.Fatal(err)
	}
	controller := gatewayController{store: store}
	if err := controller.heartbeat(context.Background(), false); err == nil || !controller.heartbeatDue.IsZero() {
		t.Fatal("accepted mismatched node identity")
	}
	config.ModelRoute = "gateway"
	if err := store.ConfigureAgentGateway(config); err == nil {
		t.Fatal("accepted direct bindings for gateway route")
	}
}
