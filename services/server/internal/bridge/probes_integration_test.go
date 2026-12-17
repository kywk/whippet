//go:build integration

package bridge

import (
	"encoding/json"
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
	// A gets a policy; B keeps the SQL-seeded one with no probe.
	for _, ws := range []string{e.ws} {
		if _, err := e.service.PutExecutionPolicy(e.ctx, wsAdm, ws, e.inst.ID, agentaccess.ExecutionPolicyInput{ExpectedRevision: 3,
			Directory: agentaccess.Directory{Mode: "existing", RootID: "qa", RelativePath: "shop", Access: "read"}, Origins: []string{"https://shop.example.test"},
			SiteChecks: []agentaccess.SiteCheck{{Origin: "https://shop.example.test", Path: "/health", Marker: "Shop"}}, Stages: []agentaccess.Stage{"validate"}}); err != nil {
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
	if el, _ := e.service.Eligibility(e.ctx, e.ws, e.inst.ID, "validate"); !el.Eligible {
		t.Fatalf("A eligible: %+v", el)
	}
	if el, _ := e.service.Eligibility(e.ctx, e.ws2, e.inst.ID, "validate"); el.Eligible {
		t.Fatalf("B must stay ineligible: %+v", el)
	}
	if code, m = post(path, e.cred, result("")); code != 409 || m["error"].(map[string]any)["code"] != "probe_stale" {
		t.Fatalf("replay: %d %v", code, m)
	}
	// version drift: a new environment hash voids the passed probe at the next check-in
	checkIn(e.cred, e.inst.ID, "sha256:e2")
	if el, _ := e.service.Eligibility(e.ctx, e.ws, e.inst.ID, "validate"); el.Eligible {
		t.Fatalf("drift must void the probe: %+v", el)
	}
}

func jsonNum(v any) string { b, _ := json.Marshal(v); return string(b) }
