//go:build integration

package server_test

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	_ "github.com/lib/pq"
	"github.com/whippet/whippet/services/server/internal/gateway"
	"github.com/whippet/whippet/services/server/internal/server"
)

const teamFixtureWorkspace = "00000000-0000-4000-8000-000000000001"
const teamFixtureOrigin = "https://whippet.example"
const teamFixtureAdmin = "team-test-admin-token"
const teamFixtureNode = "team-test-node-token"
const teamRoster = "/api/admin/ai/team/supervisors"

type teamWireFixture struct {
	ctx    context.Context
	store  *server.Postgres
	engine *server.Engine
	web    *httptest.Server
	cases  map[string]teamContractCase
}

type teamContractCase struct {
	ID      string `json:"id"`
	Request struct {
		Body   map[string]any `json:"body"`
		Params struct {
			Arguments map[string]any `json:"arguments"`
		} `json:"params"`
	} `json:"request"`
	Frame server.Envelope `json:"frame"`
}

type fixtureHTTPReply struct {
	body    []byte
	headers http.Header
	cookies []*http.Cookie
}

func newTeamWireFixture(t *testing.T) teamWireFixture {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_URL to an isolated PostgreSQL test database")
	}
	base, err := url.Parse(dsn)
	if err != nil || (base.Scheme != "postgres" && base.Scheme != "postgresql") {
		t.Fatal("invalid dedicated PostgreSQL URL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	root, err := sql.Open("postgres", dsn)
	teamMust(t, err)
	t.Cleanup(func() { root.Close() })
	schema := "whippet_team1_" + strings.ReplaceAll(server.NewID(), "-", "")
	_, err = root.ExecContext(ctx, "CREATE SCHEMA "+schema)
	teamMust(t, err)
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), 5*time.Second)
		defer done()
		_, err := root.ExecContext(cleanup, "DROP SCHEMA "+schema+" CASCADE")
		if err != nil {
			t.Error("failed to remove the isolated TEAM-1 schema")
		}
	})
	q := base.Query()
	q.Set("search_path", schema)
	base.RawQuery = q.Encode()
	db, err := sql.Open("postgres", base.String())
	teamMust(t, err)
	t.Cleanup(func() { db.Close() })
	vault, err := server.NewSecretVault(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	teamMust(t, err)
	store := &server.Postgres{DB: db, Secrets: vault}
	teamMust(t, store.Migrate(ctx))

	contract, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "contracts", "testdata", "agent-team.json"))
	teamMust(t, err)
	var spec struct {
		Cases []teamContractCase `json:"cases"`
	}
	teamMust(t, json.Unmarshal(contract, &spec))
	cases := make(map[string]teamContractCase, len(spec.Cases))
	for _, c := range spec.Cases {
		cases[c.ID] = c
	}
	t.Setenv("WHIPPET_AI_RUNTIME_PROFILES_JSON", `[{"id":"team-fixture","engine":"builtin","provider":"openai-responses","baseURL":"https://provider.example/v1","model":"fixture-model","reasoningEffort":"low","contextWindowTokens":131072,"contextInputTokens":32768}]`)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	engine := server.NewEngine(store, log)
	api := server.NewAPI(store, nil, engine, teamFixtureNode, log).WithAdminAccess(teamFixtureAdmin, teamFixtureOrigin)
	web := httptest.NewTLSServer(api.Handler(&gateway.Gateway{Engine: engine, Log: log}))
	t.Cleanup(web.Close)
	t.Cleanup(engine.Close)
	return teamWireFixture{ctx: ctx, store: store, engine: engine, web: web, cases: cases}
}

func teamMust(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func teamDecode(t *testing.T, raw []byte, value any) {
	t.Helper()
	teamMust(t, json.Unmarshal(raw, value))
}

func (f teamWireFixture) call(t *testing.T, method, path string, body any, cookie *http.Cookie, headers map[string]string, want int) fixtureHTTPReply {
	t.Helper()
	var input io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		teamMust(t, err)
		input = strings.NewReader(string(raw))
	}
	r, err := http.NewRequestWithContext(f.ctx, method, f.web.URL+path, input)
	teamMust(t, err)
	r.Header.Set("Origin", teamFixtureOrigin)
	r.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		r.AddCookie(cookie)
	}
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	response, err := f.web.Client().Do(r)
	teamMust(t, err)
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	teamMust(t, err)
	if response.StatusCode != want {
		var envelope struct {
			Error struct{ Code string }
		}
		_ = json.Unmarshal(raw, &envelope)
		t.Fatalf("%s %s: HTTP %d (%s), want %d", method, path, response.StatusCode, envelope.Error.Code, want)
	}
	return fixtureHTTPReply{raw, response.Header, response.Cookies()}
}

func (f teamWireFixture) login(t *testing.T, id string) *http.Cookie {
	t.Helper()
	got := f.call(t, "POST", "/api/dev-login", map[string]any{"userId": id}, nil, map[string]string{"X-Whippet-Admin-Token": teamFixtureAdmin}, 200)
	if len(got.cookies) != 1 {
		t.Fatal("login did not issue a platform session")
	}
	return got.cookies[0]
}

func (f teamWireFixture) mcp(t *testing.T, token, method string, params any, want int) []byte {
	t.Helper()
	body := map[string]any{"jsonrpc": "2.0", "method": method}
	if method != "notifications/initialized" {
		body["id"] = 1
	}
	if params != nil {
		body["params"] = params
	}
	reply := f.call(t, "POST", "/mcp", body, nil, map[string]string{
		"Authorization": "Bearer " + token, "Accept": "application/json, text/event-stream", "MCP-Protocol-Version": "2025-06-18",
	}, want)
	return reply.body
}

func (f teamWireFixture) initializeMCP(t *testing.T, token string) {
	t.Helper()
	raw := f.mcp(t, token, "initialize", map[string]any{
		"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
		"clientInfo": map[string]string{"name": "team-v16-fixture", "version": "1"},
	}, 200)
	var response struct {
		Result struct{ ProtocolVersion string }
	}
	teamDecode(t, raw, &response)
	if response.Result.ProtocolVersion != "2025-06-18" {
		t.Fatal("MCP did not negotiate the fixture protocol")
	}
	f.mcp(t, token, "notifications/initialized", nil, 202)
}

func (f teamWireFixture) tool(t *testing.T, token, name string, args any, code string, out any) []byte {
	t.Helper()
	raw := f.mcp(t, token, "tools/call", map[string]any{"name": name, "arguments": args}, 200)
	var response struct {
		Result *struct {
			IsError           bool            `json:"isError"`
			StructuredContent json.RawMessage `json:"structuredContent"`
			Content           []struct{ Type, Text string }
		}
	}
	teamDecode(t, raw, &response)
	if response.Result == nil || response.Result.IsError != (code != "") || len(response.Result.Content) != 1 || response.Result.Content[0].Type != "text" {
		t.Fatalf("%s returned the wrong tool envelope", name)
	}
	if code != "" {
		var detail struct{ Error string }
		teamDecode(t, response.Result.StructuredContent, &detail)
		if detail.Error != code || response.Result.Content[0].Text != code {
			t.Fatalf("%s returned %q, want %q", name, detail.Error, code)
		}
	}
	if out != nil {
		teamDecode(t, response.Result.StructuredContent, out)
	}
	return response.Result.StructuredContent
}

func teamHTTPCode(t *testing.T, raw []byte, want string) {
	t.Helper()
	var response struct{ Error struct{ Code string } }
	teamDecode(t, raw, &response)
	if response.Error.Code != want {
		t.Fatalf("got error %q, want %q", response.Error.Code, want)
	}
}

type teamWireSupervisor struct {
	ID       string
	Revision int
	Model    struct {
		ConfigVersion int
		Key           *struct {
			Configured bool
			Version    int
		}
		MissingFields []string
	}
	Workspaces []teamWireWorkspace
}

type teamWireWorkspace struct {
	Connection string
	Readiness  string
	VerifiedAt *time.Time
	Reasons    []string
}

func TestTEAM1SupervisorOnboardingPostgres(t *testing.T) {
	f := newTeamWireFixture(t)
	admin, siteManager := f.login(t, "dev-admin"), f.login(t, "dev-site-admin")
	legacy, legacySecret, err := f.store.CreateAgentToken(f.ctx, teamFixtureWorkspace, "legacy fixture")
	teamMust(t, err)
	if legacy.ID == "" {
		t.Fatal("legacy token fixture missing")
	}
	type issuedAccess struct {
		Access struct{ TokenID, Token, URL string }
	}
	create := func(name, mode string, launches int) (teamWireSupervisor, issuedAccess) {
		t.Helper()
		createBody := f.cases["create_supervisor_without_model"].Request.Body
		createBody["name"], createBody["modelMode"], createBody["requestId"] = name, mode, server.NewID()
		createBody["workspaceIds"] = []string{teamFixtureWorkspace}
		createBody["limits"] = map[string]int{"workers": 4, "launches": launches}
		out := f.call(t, "POST", teamRoster, createBody, admin, nil, 201)
		var supervisor, retried teamWireSupervisor
		teamDecode(t, out.body, &supervisor)
		teamDecode(t, f.call(t, "POST", teamRoster, createBody, admin, nil, 200).body, &retried)
		if supervisor.ID != retried.ID || supervisor.Revision != 1 {
			t.Fatal("create retry did not retain the original supervisor")
		}
		path := teamRoster + "/" + supervisor.ID + "/access/" + teamFixtureWorkspace
		body := map[string]any{"requestId": server.NewID(), "expectedTokenId": nil}
		issued := f.call(t, "POST", path, body, admin, map[string]string{"X-Forwarded-Prefix": "/qa"}, 201)
		var access issuedAccess
		teamDecode(t, issued.body, &access)
		if access.Access.URL != teamFixtureOrigin+"/qa/mcp" || access.Access.Token == "" || issued.headers.Get("Cache-Control") != "no-store" {
			t.Fatal("credential issue did not return the protected, prefixed access")
		}
		replayed := f.call(t, "POST", path, body, admin, nil, 200)
		var receipt struct{ TokenID string }
		teamDecode(t, replayed.body, &receipt)
		if receipt.TokenID != access.Access.TokenID || strings.Contains(string(replayed.body), access.Access.Token) {
			t.Fatal("credential replay did not return a safe receipt")
		}
		return supervisor, access
	}
	a, accessA := create("主管 A", "managed", 2)
	b, accessB := create("主管 B", "self_managed", 0)
	if !slices.Equal(a.Model.MissingFields, []string{"engine", "provider", "model", "profileId", "apiKey"}) || b.Model.Key != nil {
		t.Fatal("initial supervisor model settings differ from v16")
	}
	pathA, pathB := teamRoster+"/"+a.ID, teamRoster+"/"+b.ID
	model := f.cases["configure_managed_supervisor"].Request.Body
	teamHTTPCode(t, f.call(t, "PUT", pathA+"/model", model, siteManager, nil, 403).body, "forbidden")
	teamDecode(t, f.call(t, "PUT", pathA+"/model", model, admin, nil, 200).body, &a)
	selfModel := map[string]any{"configVersion": 1, "mode": "self_managed", "engine": "codex",
		"provider": "openai-responses", "model": "fixture-model", "profileId": nil, "probeNodeId": nil}
	teamDecode(t, f.call(t, "PUT", pathB+"/model", selfModel, admin, nil, 200).body, &b)
	if !slices.Equal(a.Model.MissingFields, []string{"apiKey"}) || a.Model.ConfigVersion != 2 || b.Model.ConfigVersion != 2 {
		t.Fatal("the two independent model configurations did not commit")
	}

	tokenA, tokenB := accessA.Access.Token, accessB.Access.Token
	f.initializeMCP(t, tokenA)
	f.initializeMCP(t, tokenB)
	var list struct {
		Result struct{ Tools []struct{ Name string } }
	}
	teamDecode(t, f.mcp(t, tokenA, "tools/list", nil, 200), &list)
	names := []string{}
	for _, tool := range list.Result.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"team_cancel", "team_dispatch", "team_heartbeat", "team_launch", "team_list_tasks", "team_list_workers", "team_probe_report", "team_probe_start", "team_register", "team_set_accepting", "team_status", "team_stop"}) {
		t.Fatalf("supervisor tools/list returned %v", names)
	}
	empty := map[string]any{}
	f.tool(t, legacySecret, "team_status", empty, "tool_unavailable", nil)
	f.tool(t, tokenB, "task_claim", empty, "tool_unavailable", nil)
	f.tool(t, tokenA, "team_status", map[string]string{"workspaceId": server.NewID()}, "invalid_request", nil)
	f.tool(t, tokenA, "team_status", empty, "", nil)
	register := f.cases["register_supervisor_without_key"].Request.Params.Arguments
	var regA, regB struct {
		RegistrationID string
		Context        struct{ Workspace teamWireWorkspace }
	}
	f.tool(t, tokenA, "team_register", register, "", &regA)
	if regA.Context.Workspace.Connection != "reconciling" || regA.Context.Workspace.Readiness != "needs_configuration" {
		t.Fatal("missing Key prevented registration or falsely marked the model ready")
	}
	var retried struct{ RegistrationID string }
	f.tool(t, tokenA, "team_register", register, "", &retried)
	if retried.RegistrationID != regA.RegistrationID {
		t.Fatal("registration replay advanced the connection generation")
	}
	registerB := map[string]any{"version": 1, "requestId": server.NewID(), "capabilities": map[string]any{
		"operations": []string{"dispatch"}, "runKinds": []string{"author"}, "engines": []string{"codex"},
		"skillIds": []string{"test-author"}, "modelModes": []string{"self_managed"}, "maxWorkers": 4, "maxLaunches": 0}}
	f.tool(t, tokenB, "team_register", registerB, "", &regB)
	heartbeat := f.cases["heartbeat_while_waiting_for_key"].Request.Params.Arguments
	heartbeat["registrationId"] = regA.RegistrationID
	var hb, replayHB struct {
		ExpiresAt time.Time
		Workspace teamWireWorkspace
	}
	f.tool(t, tokenA, "team_heartbeat", heartbeat, "", &hb)
	f.tool(t, tokenA, "team_heartbeat", heartbeat, "", &replayHB)
	if hb.Workspace.Connection != "online" || hb.Workspace.Readiness != "needs_configuration" || !hb.ExpiresAt.Equal(replayHB.ExpiresAt) {
		t.Fatal("missing Key heartbeat or its receipt did not preserve v16 state")
	}
	f.tool(t, tokenB, "team_heartbeat", map[string]any{"registrationId": regB.RegistrationID, "sequence": 1, "freeLaunches": 0, "freeDispatches": 1}, "", nil)
	f.tool(t, tokenB, "team_heartbeat", map[string]any{"registrationId": regA.RegistrationID, "sequence": 2, "freeLaunches": 0, "freeDispatches": 1}, "stale_registration", nil)
	f.tool(t, tokenB, "team_heartbeat", map[string]any{"registrationId": regB.RegistrationID, "sequence": 1, "freeLaunches": 0, "freeDispatches": 0}, "stale_heartbeat", nil)
	f.tool(t, tokenA, "team_probe_start", map[string]any{"registrationId": regA.RegistrationID, "configVersion": 2, "requestId": server.NewID()}, "model_not_ready", nil)
	tokenAPath := pathA + "/access/" + teamFixtureWorkspace

	var selfProbe struct {
		Probe     struct{ ID, State string }
		Challenge struct{ Prompt string }
	}
	f.tool(t, tokenB, "team_probe_start", map[string]any{"registrationId": regB.RegistrationID, "configVersion": 2, "requestId": server.NewID()}, "", &selfProbe)
	if selfProbe.Probe.State != "running" || selfProbe.Challenge.Prompt != "WHIPPET_PROBE:"+selfProbe.Probe.ID {
		t.Fatal("self-managed supervisor did not receive its own challenge")
	}
	var selfReady struct{ Workspace teamWireWorkspace }
	f.tool(t, tokenB, "team_probe_report", map[string]any{"registrationId": regB.RegistrationID, "configVersion": 2, "probeId": selfProbe.Probe.ID, "status": "passed"}, "", &selfReady)
	if selfReady.Workspace.Readiness != "ready" || selfReady.Workspace.VerifiedAt == nil {
		t.Fatal("self-managed proof did not bind to B's model")
	}

	dialer := websocket.Dialer{TLSClientConfig: f.web.Client().Transport.(*http.Transport).TLSClientConfig}
	conn, _, err := dialer.DialContext(f.ctx, "wss"+strings.TrimPrefix(f.web.URL, "https")+"/api/manager/connect",
		http.Header{"Authorization": []string{"Bearer " + teamFixtureNode}})
	teamMust(t, err)
	t.Cleanup(func() { conn.Close() })
	hello := f.cases["team_node_hello"].Frame
	var helloBody map[string]any
	teamDecode(t, hello.Payload, &helloBody)
	helloBody["team"] = map[string]any{"version": 1, "operations": []string{"supervisor_probe"}}
	teamMust(t, conn.WriteJSON(server.NewEnvelope("hello", hello.ManagerID, "", "", helloBody)))
	teamMust(t, conn.WriteJSON(f.cases["team_node_initial_inventory"].Frame))
	teamMust(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))
	var ack server.Envelope
	teamMust(t, conn.ReadJSON(&ack))
	var negotiated struct {
		Admin struct{ ConnectionNonce string }
		Team  struct {
			Version      int
			Reconciled   bool
			ConnectionID string
		}
	}
	teamDecode(t, ack.Payload, &negotiated)
	if ack.Type != "heartbeat_ack" || !negotiated.Team.Reconciled || negotiated.Team.Version != 1 ||
		negotiated.Admin.ConnectionNonce == "" || !server.ValidID(negotiated.Team.ConnectionID) {
		t.Fatal("team node WSS negotiation lacked reconciliation or a private nonce")
	}

	keyA, rotated := "team-fixture-model-key-A", "team-fixture-model-key-A-new"
	keyBody := f.cases["set_supervisor_key"].Request.Body
	keyBody["apiKey"] = keyA
	keyResponse := f.call(t, "PUT", pathA+"/model-key", keyBody, admin, nil, 200)
	if keyResponse.headers.Get("Cache-Control") != "no-store" || strings.Contains(string(keyResponse.body), keyA) {
		t.Fatal("model Key mutation did not keep the Key private")
	}
	teamDecode(t, keyResponse.body, &a)
	probeBody := f.cases["request_managed_probe"].Request.Body
	probeBody["workspaceId"] = teamFixtureWorkspace
	var pending struct{ ID, State string }
	teamDecode(t, f.call(t, "POST", pathA+"/model/probes", probeBody, admin, nil, 202).body, &pending)
	teamMust(t, f.engine.Tick(f.ctx))
	var command server.Envelope
	teamMust(t, conn.ReadJSON(&command))
	var dispatch struct {
		ProbeID, SupervisorID, WorkspaceID string
		ConfigVersion, SecretVersion       int
		Runtime                            struct{ SHA256 string }
	}
	teamDecode(t, command.Payload, &dispatch)
	var frozen struct{ Runtime struct{ SHA256 string } }
	teamDecode(t, f.cases["send_managed_probe"].Frame.Payload, &frozen)
	if command.Type != "team.supervisor_probe" || pending.State != "pending" || dispatch.ProbeID != pending.ID ||
		dispatch.SupervisorID != a.ID || dispatch.WorkspaceID != teamFixtureWorkspace || dispatch.Runtime.SHA256 != frozen.Runtime.SHA256 ||
		dispatch.ConfigVersion != 3 || dispatch.SecretVersion != 1 || strings.Contains(string(command.Payload), keyA) {
		t.Fatal("WSS managed probe diverged from its pinned non-secret configuration")
	}
	resolveHeaders := map[string]string{"Authorization": "Bearer " + teamFixtureNode, "X-Whippet-Manager-Session": negotiated.Admin.ConnectionNonce}
	resolvePath := "/api/manager/supervisor-keys/resolve"
	resolveBody := map[string]any{"supervisorId": b.ID, "configVersion": 3, "secretVersion": 1, "probeId": pending.ID}
	teamHTTPCode(t, f.call(t, "POST", resolvePath, resolveBody, nil, resolveHeaders, 409).body, "credential_unavailable")
	resolveBody["supervisorId"] = a.ID
	resolved := f.call(t, "POST", resolvePath, resolveBody, nil, resolveHeaders, 200)
	var secret struct{ APIKey, WorkspaceID, ProbeID string }
	teamDecode(t, resolved.body, &secret)
	if secret.APIKey != keyA || secret.WorkspaceID != teamFixtureWorkspace || secret.ProbeID != pending.ID || resolved.headers.Get("Cache-Control") != "no-store" {
		t.Fatal("node did not receive the correct managed Key for its current probe")
	}

	var result map[string]any
	teamDecode(t, f.cases["managed_probe_reclaimed"].Frame.Payload, &result)
	result["probeId"], result["reclaimed"] = pending.ID, false
	teamMust(t, conn.WriteJSON(server.NewEnvelope("team.supervisor_probe_result", hello.ManagerID, "", "", result)))
	assertReadiness := func(path, readiness, reason string) {
		t.Helper()
		end := time.Now().Add(2 * time.Second)
		for {
			var got teamWireSupervisor
			teamDecode(t, f.call(t, "GET", path, nil, admin, nil, 200).body, &got)
			if len(got.Workspaces) == 1 && got.Workspaces[0].Readiness == readiness &&
				(reason == "" || slices.Contains(got.Workspaces[0].Reasons, reason)) {
				return
			}
			if time.Now().After(end) {
				t.Fatalf("%s did not reach %s/%s", path, readiness, reason)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	assertReadiness(pathA, "verifying", "cleanup_pending")
	result["reclaimed"] = true
	teamMust(t, conn.WriteJSON(server.NewEnvelope("team.supervisor_probe_result", hello.ManagerID, "", "", result)))
	assertReadiness(pathA, "ready", "")
	f.call(t, "POST", pathA+"/model/probes", probeBody, admin, nil, 200)

	// Rotate A while its replacement probe owns the singleton node slot.
	// The old node result is valid cleanup evidence, but cannot verify v4.
	probeBody["requestId"] = server.NewID()
	var inFlight struct{ ID string }
	teamDecode(t, f.call(t, "POST", pathA+"/model/probes", probeBody, admin, nil, 202).body, &inFlight)
	teamMust(t, f.engine.Tick(f.ctx))
	teamMust(t, conn.ReadJSON(&command))
	if command.Type != "team.supervisor_probe" {
		t.Fatal("second managed probe was not sent")
	}
	rotation := f.cases["rotate_key_only_for_supervisor_a"].Request.Body
	rotation["apiKey"] = rotated
	f.call(t, "PUT", pathA+"/model-key", rotation, admin, nil, 200)
	teamMust(t, f.engine.Tick(f.ctx))
	teamMust(t, conn.ReadJSON(&command))
	var cancellation struct{ ProbeID string }
	teamDecode(t, command.Payload, &cancellation)
	if command.Type != "team.supervisor_probe_cancel" || cancellation.ProbeID != inFlight.ID {
		t.Fatal("rotation did not cancel the exact in-flight probe")
	}
	teamHTTPCode(t, f.call(t, "POST", resolvePath, resolveBody, nil, resolveHeaders, 409).body, "credential_unavailable")
	resolveBody["probeId"] = inFlight.ID
	teamHTTPCode(t, f.call(t, "POST", resolvePath, resolveBody, nil, resolveHeaders, 409).body, "credential_unavailable")
	probeBody["requestId"], probeBody["configVersion"] = server.NewID(), 4
	teamHTTPCode(t, f.call(t, "POST", pathA+"/model/probes", probeBody, admin, nil, 409).body, "no_capacity")
	result["probeId"] = inFlight.ID
	teamMust(t, conn.WriteJSON(server.NewEnvelope("team.supervisor_probe_result", hello.ManagerID, "", "", result)))
	teamMust(t, conn.WriteJSON(f.cases["team_node_initial_inventory"].Frame))
	teamMust(t, conn.ReadJSON(&ack))
	if ack.Type != "heartbeat_ack" {
		t.Fatal("late result did not reconcile with the current node")
	}
	roster := f.call(t, "GET", teamRoster+"?workspaceId="+teamFixtureWorkspace, nil, admin, nil, 200)
	var page struct{ Items []teamWireSupervisor }
	teamDecode(t, roster.body, &page)
	state := map[string]string{}
	for _, item := range page.Items {
		state[item.ID] = item.Workspaces[0].Readiness
	}
	audit := f.call(t, "GET", "/api/admin/ai/team/audit", nil, admin, nil, 200)
	if len(state) != 2 || state[a.ID] != "needs_probe" || state[b.ID] != "ready" ||
		strings.Contains(string(roster.body)+string(audit.body), keyA) || strings.Contains(string(roster.body)+string(audit.body), rotated) ||
		strings.Contains(string(roster.body)+string(audit.body), tokenA) {
		t.Fatal("rotating A affected B or disclosed a credential")
	}
	f.call(t, "POST", pathA+"/model/probes", probeBody, admin, nil, 202)
	f.call(t, "DELETE", tokenAPath, map[string]string{"expectedTokenId": accessA.Access.TokenID}, admin, nil, 204)
	f.call(t, "DELETE", tokenAPath, map[string]string{"expectedTokenId": accessA.Access.TokenID}, admin, nil, 204)
	denied := f.mcp(t, tokenA, "tools/call", map[string]any{"name": "team_status", "arguments": empty}, 401)
	teamHTTPCode(t, denied, "unauthorized")
}

func TestTeamAuditNumericPaginationPostgres(t *testing.T) {
	f := newTeamWireFixture(t)
	admin := f.login(t, "dev-admin")
	_, err := f.store.DB.ExecContext(f.ctx, `INSERT INTO site_management_audit
 (id,actor_kind,actor_id,action,target_type,target_id,workspace_id,outcome) OVERRIDING SYSTEM VALUE
 SELECT id,'user','dev-admin','assign','worker',$1,$2,'succeeded' FROM (VALUES (12),(9),(10),(8),(11)) AS seed(id)`,
		server.NewID(), teamFixtureWorkspace)
	teamMust(t, err)

	path := "/api/admin/ai/team/audit?workspaceId=" + teamFixtureWorkspace + "&limit=2"
	suffix := ""
	for _, want := range []struct {
		ids    []string
		cursor string
	}{
		{[]string{"8", "9"}, "9"},
		{[]string{"10", "11"}, "11"},
		{[]string{"12"}, ""},
	} {
		var page struct {
			Items     []struct{ ID string }
			NextAfter *string
		}
		teamDecode(t, f.call(t, "GET", path+suffix, nil, admin, nil, 200).body, &page)
		ids := make([]string, 0, len(page.Items))
		for _, item := range page.Items {
			ids = append(ids, item.ID)
		}
		if !slices.Equal(ids, want.ids) {
			t.Fatalf("audit page %q returned %v, want %v", suffix, ids, want.ids)
		}
		if want.cursor == "" {
			if page.NextAfter != nil {
				t.Fatalf("last audit page returned cursor %q", *page.NextAfter)
			}
		} else {
			if page.NextAfter == nil || *page.NextAfter != want.cursor {
				t.Fatalf("audit page %q did not return cursor %q", suffix, want.cursor)
			}
			suffix = "&after=" + *page.NextAfter
		}
	}
}
