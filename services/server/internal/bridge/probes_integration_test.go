//go:build integration

package bridge

import (
	"encoding/json"
	"github.com/whippet/whippet/services/server/internal/core"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/agentaccess"
)

func TestProbeWire(t *testing.T) {
	e := setup(t)
	srv := httptest.NewServer(e.svc.Handler())
	defer srv.Close()
	post := func(path, cred, body string) (int, map[string]any) {
		req, _ := http.NewRequest("POST", srv.URL+"/api/agent/v1/"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+cred)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		return resp.StatusCode, m
	}
	checkIn := func(cred, inst, envHash string) map[string]any {
		code, m := post("check-in", cred, `{"instanceId":"`+inst+`","version":"0.1.0","environmentHash":"`+envHash+`","skills":[],"playwright":"1.55.0","browsers":["chromium"],"capacity":1,"activeAttempts":[]}`)
		if code != 200 {
			t.Fatalf("check-in %d %v", code, m)
		}
		return m
	}
	mustExec(t, e.db, `DELETE FROM execution_probes`) // start without the fixture's seeded probes
	// A gets a policy; B keeps the SQL-seeded one with no probe.
	for _, ws := range []string{e.ws} {
		if _, err := e.service.PutExecutionPolicy(e.ctx, wsAdm, ws, e.inst.ID, agentaccess.ExecutionPolicyInput{ExpectedRevision: 3,
			Directory: agentaccess.Directory{Mode: "existing", RootID: "qa", RelativePath: "shop", Access: "read"}, Origins: []string{"https://shop.example.test"},
			SiteChecks: []agentaccess.SiteCheck{{Origin: "https://shop.example.test", Path: "/health", Marker: "Shop"}}, Stages: []agentaccess.Stage{"script_trial"}}); err != nil {
			t.Fatal(err)
		}
	}
	if m := checkIn(e.cred, e.inst.ID, "sha256:e1"); len(m["probes"].([]any)) != 0 {
		t.Fatalf("no probe requested yet: %v", m["probes"])
	}
	v, err := e.service.StartProbe(e.ctx, wsAdm, e.ws, e.inst.ID)
	if err != nil {
		t.Fatal(err)
	}
	probes := checkIn(e.cred, e.inst.ID, "sha256:e1")["probes"].([]any)
	if len(probes) != 1 {
		t.Fatalf("one challenge expected: %v", probes)
	}
	ch := probes[0].(map[string]any)
	site := ch["sites"].([]any)[0].(map[string]any)
	if ch["probeId"] != v.ID || ch["environmentHash"] != "sha256:e1" || site["path"] != "/health" || site["marker"] != "Shop" || ch["directory"].(map[string]any)["rootId"] != "qa" {
		t.Fatalf("challenge: %v", ch)
	}
	result := func(extra string) string {
		return `{"challenge":"` + ch["challenge"].(string) + `","environmentHash":"sha256:e1","scopeRevision":` + jsonNum(ch["scopeRevision"]) + `,"durationMs":900,
"browser":{"name":"chromium","version":"140.0","launched":true,"closed":true},"versions":{"bridge":"0.1.0","playwright":"1.55.0"},
"directory":{"rootRegistered":true,"exists":true,"escaped":false,"readable":true,"writeAttempted":false,"writable":false,"cleaned":false},
"sites":[{"origin":"https://shop.example.test","finalOrigin":"https://shop.example.test","status":200,"markerChecked":true,"markerFound":true}]` + extra + `}`
	}
	path := "probes/" + v.ID + "/result"
	// a report that smuggles a directory listing or page text is refused whole
	if code, _ := post(path, e.cred, result(`,"entries":["secret.txt"]`)); code != 400 {
		t.Fatalf("listing field must be rejected: %d", code)
	}
	// another instance cannot answer this probe
	other, ocred := e.pair(1)
	_ = other
	if code, m := post(path, ocred, result("")); code != 404 {
		t.Fatalf("foreign instance: %d %v", code, m)
	}
	code, m := post(path, e.cred, result(""))
	if code != 200 || m["status"] != "passed" {
		t.Fatalf("pass: %d %v", code, m)
	}
	if el, _ := e.service.Eligibility(e.ctx, e.ws, e.inst.ID, "script_trial"); !el.Eligible {
		t.Fatalf("A eligible: %+v", el)
	}
	if el, _ := e.service.Eligibility(e.ctx, e.ws2, e.inst.ID, "script_trial"); el.Eligible {
		t.Fatalf("B must stay ineligible: %+v", el)
	}
	if code, m = post(path, e.cred, result("")); code != 409 || m["error"].(map[string]any)["code"] != "probe_stale" {
		t.Fatalf("replay: %d %v", code, m)
	}
	// version drift: a new environment hash voids the passed probe at the next check-in
	checkIn(e.cred, e.inst.ID, "sha256:e2")
	if el, _ := e.service.Eligibility(e.ctx, e.ws, e.inst.ID, "script_trial"); el.Eligible {
		t.Fatalf("drift must void the probe: %+v", el)
	}
}

func jsonNum(v any) string { b, _ := json.Marshal(v); return string(b) }

// Same instance: A has a valid probe and can claim; a queued Run in B (probe
// voided) and a Run after drift stay unclaimed.
func TestClaimNeedsValidProbe(t *testing.T) {
	e := setup(t)
	mustExec(t, e.db, `DELETE FROM execution_probes WHERE workspace_id=$1`, e.ws2) // B has no probe
	runA, runB := e.queue(e.ws), e.queue(e.ws2)
	cl := e.claim("claim-a")
	if cl.Lease == nil || cl.Lease.RunID != runA {
		t.Fatalf("A must be claimable, B not: %+v (A=%s B=%s)", cl.Lease, runA, runB)
	}
	if _, err := e.svc.Release(e.ctx, e.inst, cl.Lease.AttemptID, ReleaseRequest{LeaseID: cl.Lease.LeaseID, Generation: cl.Lease.Generation, Stopped: true, Cleanup: "clean"}); err != nil {
		t.Fatal(err)
	}
	if again := e.claim("claim-b"); again.Lease != nil && again.Lease.RunID == runB {
		t.Fatal("B must stay unclaimed without a valid probe")
	}
	// environment drift on the instance voids A's probe as well
	mustExec(t, e.db, `UPDATE agent_instances SET environment_hash='sha256:changed' WHERE id=$1`, e.inst.ID)
	runA2 := e.queue(e.ws)
	if third := e.claim("claim-c"); third.Lease != nil {
		t.Fatalf("drifted environment must not claim: run %s lease %+v", runA2, third.Lease)
	}
}

func TestInstanceAndLatestProbeStayInsideTheirWorkspace(t *testing.T) {
	e := setup(t)
	outside := newWorkspace(t, e.db, "outside")
	if err := e.service.InstanceInWorkspace(e.ctx, e.ws, e.inst.ID); err != nil {
		t.Fatal(err)
	}
	if p, err := e.service.LatestProbe(e.ctx, e.ws, e.inst.ID); err != nil || p.ID == "" {
		t.Fatalf("%+v %v", p, err)
	}
	for _, key := range [][2]string{{outside, e.inst.ID}, {e.ws, core.NewID()}, {"not-an-id", e.inst.ID}} {
		wantCode(t, e.service.InstanceInWorkspace(e.ctx, key[0], key[1]), "not_found")
	}
	_, err := e.service.LatestProbe(e.ctx, outside, e.inst.ID)
	wantCode(t, err, "not_found")
	mustExec(t, e.db, `UPDATE agent_instances SET revoked_at=now() WHERE id=$1`, e.inst.ID)
	wantCode(t, e.service.InstanceInWorkspace(e.ctx, e.ws, e.inst.ID), "not_found")
}
