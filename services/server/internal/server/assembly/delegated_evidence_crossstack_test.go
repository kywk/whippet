//go:build integration

package assembly

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/core"
)

// AA-11 T12/T13 across the real stack: the real TypeScript Bridge daemon and evidence collector (real Chromium
// against a real local site) talk HTTP to the real Go Bridge handler on real PostgreSQL. A tampering proxy sits
// in between to prove that a result forged or damaged on the wire is refused by the server, not by the client.

const (
	csPass = `{"steps":[{"op":"goto","path":"/"},{"op":"expectVisible","id":"total","selector":"#t"},{"op":"expectText","id":"title","selector":"h1","text":"x"}]}`
	csFail = `{"steps":[{"op":"goto","path":"/"},{"op":"expectVisible","id":"total","selector":"#t"},{"op":"expectText","id":"title","selector":"h1","text":"not there"}]}`
)

type csStack struct {
	*evEnv
	root, rootDir, site string
	proxy               *httptest.Server
	tamper              func(r *http.Request, body []byte) (replace []byte, short *http.Response)
	lastSubmit          []byte
	submits             int
}

func newCSStack(t *testing.T, script string) *csStack {
	t.Helper()
	root, err := filepath.Abs("../../../../..")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "runtimes/agent-bridge/dist/evidence/index.js")); err != nil {
		t.Skip("run `npm --prefix runtimes/agent-bridge run build` first")
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	e := newEvEnv(t, false)
	e.script, e.hash = script, core.ScriptHash(script)
	siteSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, `<h1>x</h1><p id="t">total</p>`)
	}))
	t.Cleanup(siteSrv.Close)
	rootDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(rootDir, "shop"), 0o755); err != nil {
		t.Fatal(err)
	}
	c := &csStack{evEnv: e, root: root, rootDir: rootDir, site: siteSrv.URL}
	h := e.f.svc.Handler()
	c.proxy = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.HasSuffix(r.URL.Path, "/submit") {
			c.submits++
			if c.tamper != nil {
				if rep, _ := c.tamper(r, body); rep != nil {
					body = rep
				}
			}
			c.lastSubmit = body
		} else if r.Method == http.MethodPut && c.tamper != nil {
			rep, short := c.tamper(r, body)
			if short != nil {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(short.StatusCode)
				io.WriteString(w, `{"artifactId":"report","state":"quarantined","sha256":"x","bytes":1,"replayed":false}`)
				return
			}
			if rep != nil {
				body = rep
			}
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		r.ContentLength = int64(len(body))
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(c.proxy.Close)
	// the Bridge's real environment hash must be what the server froze, so ask the driver first
	env := c.driver(map[string]any{"action": "environment"})
	hash, _ := env["environmentHash"].(string)
	if hash == "" {
		t.Skipf("no Chromium or Playwright available for the Bridge: %v", env)
	}
	e.sql(`UPDATE agent_instances SET environment_hash=$2,capabilities=jsonb_set(COALESCE(capabilities,'{}'::jsonb),'{browsers}','["chromium"]') WHERE id=$1`, e.in.ID, hash)
	e.sql(`UPDATE execution_policies SET environment_hash=$3,origins=ARRAY[$4]::text[],directory=$5::jsonb WHERE workspace_id=$1 AND instance_id=$2`,
		e.f.ws.ID, e.in.ID, hash, c.site, `{"mode":"existing","rootId":"qa","relativePath":"shop","access":"read"}`)
	e.sql(`DELETE FROM execution_probes`)
	if err := agentaccess.TestSeedValidProbe(e.ctx, e.f.p.DB, e.f.ws.ID, e.in.ID); err != nil {
		t.Fatal(err)
	}
	return c
}

func (c *csStack) driver(in map[string]any) map[string]any {
	c.t.Helper()
	in["baseURL"], in["credential"], in["instanceId"], in["rootDir"] = c.proxy.URL+"/api/agent/v1", c.cred, c.in.ID, c.rootDir
	raw, _ := json.Marshal(in)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", filepath.Join(c.root, "scripts/test/agent-access/evidence-driver.mjs"))
	cmd.Dir = c.root
	cmd.Stdin = bytes.NewReader(raw)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		c.t.Fatalf("driver: %v\n%s\n%s", err, stdout.String(), stderr.String())
	}
	var res map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		c.t.Fatalf("driver output %q: %v", stdout.String(), err)
	}
	return res
}

func (c *csStack) runBridge() map[string]any {
	c.t.Helper()
	out := c.driver(map[string]any{"action": "run"})
	if busy, _ := out["seatsBusy"].(float64); busy != 0 {
		c.t.Fatalf("the Bridge must have freed its seat: %v", out)
	}
	return out
}

func (c *csStack) evidenceRow(run string) (status, reason string) {
	c.f.p.DB.QueryRowContext(c.ctx, `SELECT status,COALESCE(reason,'') FROM execution_evidence WHERE run_id=$1`, run).Scan(&status, &reason)
	return
}

func TestCrossStackRealChromiumEvidenceIsAcceptedWithoutASecondTest(t *testing.T) {
	c := newCSStack(t, csPass)
	run := c.issue(1)
	out := c.runBridge()
	res, _ := out["result"].(map[string]any)
	if res["outcome"] != "submitted" {
		t.Fatalf("%v", out)
	}
	if st, reason := c.evidenceRow(run); st != "accepted" {
		t.Fatalf("evidence %s/%s", st, reason)
	}
	if c.runStatus(run) != "succeeded" {
		t.Fatalf("run %s", c.runStatus(run))
	}
	if err := c.canPublish(run, 1); err != nil {
		t.Fatalf("evidence from a real Chromium run must allow publication, and nothing else must run: %v", err)
	}
	var validations int
	c.f.p.DB.QueryRowContext(c.ctx, `SELECT count(*) FROM runs WHERE kind='validation'`).Scan(&validations)
	if validations != 1 {
		t.Fatalf("no second test: %d", validations)
	}
	var state string
	c.f.p.DB.QueryRowContext(c.ctx, `SELECT state FROM evidence_artifacts WHERE run_id=$1`, run).Scan(&state)
	if state != "released" {
		t.Fatal(state)
	}
	// the document that crossed the wire carried a fresh challenge from this job, bound to this revision
	var doc struct {
		Evidence struct {
			Challenge string `json:"challenge"`
			Revision  int    `json:"revision"`
			Status    string `json:"status"`
		} `json:"evidence"`
	}
	json.Unmarshal(c.lastSubmit, &doc)
	if doc.Evidence.Challenge == "" || doc.Evidence.Revision != 1 || doc.Evidence.Status != "passed" {
		t.Fatalf("%s", c.lastSubmit)
	}
}

func TestCrossStackFailedRunIsKeptAndNeverPublishes(t *testing.T) {
	c := newCSStack(t, csFail)
	run := c.issue(1)
	c.runBridge()
	if st, reason := c.evidenceRow(run); st != "failed" || reason != "tests_failed" {
		t.Fatalf("%s/%s", st, reason)
	}
	if c.runStatus(run) != "failed" || c.canPublish(run, 1) == nil {
		t.Fatal("a failed validation must neither succeed nor publish")
	}
}

func TestCrossStackTamperedResultsAreRefusedByTheServer(t *testing.T) {
	jsonRewrite := func(f func(ev map[string]any)) func(*http.Request, []byte) ([]byte, *http.Response) {
		return func(r *http.Request, body []byte) ([]byte, *http.Response) {
			if !strings.HasSuffix(r.URL.Path, "/submit") {
				return nil, nil
			}
			var m map[string]any
			json.Unmarshal(body, &m)
			f(m["evidence"].(map[string]any))
			b, _ := json.Marshal(m)
			return b, nil
		}
	}
	cases := []struct {
		name       string
		script     string
		tamper     func(*http.Request, []byte) ([]byte, *http.Response)
		wantStatus string
		wantReason string
	}{
		{"attachment never arrived", csPass, func(r *http.Request, b []byte) ([]byte, *http.Response) {
			if r.Method == http.MethodPut {
				return nil, &http.Response{StatusCode: 200}
			}
			return nil, nil
		}, "rejected", "artifact_missing"},
		{"required assertion marked skipped", csPass, jsonRewrite(func(ev map[string]any) {
			ev["tests"].([]any)[0].(map[string]any)["assertions"].([]any)[0].(map[string]any)["status"] = "skipped"
		}), "rejected", "assertion_skipped"},
		{"tests emptied", csPass, jsonRewrite(func(ev map[string]any) { ev["tests"] = []any{} }), "rejected", "empty_tests"},
		{"revision changed", csPass, jsonRewrite(func(ev map[string]any) { ev["revision"] = 7 }), "rejected", "version_mismatch"},
		{"bundle hash changed", csPass, jsonRewrite(func(ev map[string]any) { ev["bundleHash"] = "sha256:" + strings.Repeat("a", 64) }), "rejected", "version_mismatch"},
		{"challenge swapped", csPass, jsonRewrite(func(ev map[string]any) { ev["challenge"] = "c1.guess" }), "rejected", "challenge_mismatch"},
		{"attachment digest rewritten", csPass, jsonRewrite(func(ev map[string]any) {
			ev["artifacts"].([]any)[0].(map[string]any)["sha256"] = "sha256:" + strings.Repeat("b", 64)
		}), "rejected", "artifact_hash_mismatch"},
		{"a real failure reported as success", csFail, jsonRewrite(func(ev map[string]any) {
			ev["status"] = "passed"
			tst := ev["tests"].([]any)[0].(map[string]any)
			tst["status"] = "passed"
			for _, a := range tst["assertions"].([]any) {
				a.(map[string]any)["status"] = "passed"
			}
		}), "rejected", "report_mismatch"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := newCSStack(t, tc.script)
			c.tamper = tc.tamper
			run := c.issue(1)
			c.runBridge()
			st, reason := c.evidenceRow(run)
			if st != tc.wantStatus || reason != tc.wantReason {
				t.Fatalf("%s/%s want %s/%s", st, reason, tc.wantStatus, tc.wantReason)
			}
			if c.canPublish(run, 1) == nil || c.runStatus(run) == "succeeded" {
				t.Fatal("tampered evidence must not publish")
			}
		})
	}
}

func TestCrossStackDamagedAttachmentStopsBeforeAnyEvidence(t *testing.T) {
	c := newCSStack(t, csPass)
	c.tamper = func(r *http.Request, b []byte) ([]byte, *http.Response) {
		if r.Method == http.MethodPut {
			return append([]byte(nil), append(b[:len(b)-2], '}', ' ')...), nil // same sha header, other bytes
		}
		return nil, nil
	}
	run := c.issue(1)
	c.runBridge()
	var rows int
	c.f.p.DB.QueryRowContext(c.ctx, `SELECT count(*) FROM execution_evidence WHERE run_id=$1`, run).Scan(&rows)
	if rows != 0 || c.submits != 0 || c.canPublish(run, 1) == nil {
		t.Fatalf("a damaged upload must stop the attempt before a submit (rows=%d submits=%d)", rows, c.submits)
	}
}

func TestCrossStackReplayedEvidenceOfAnEarlierJobIsRefused(t *testing.T) {
	c := newCSStack(t, csPass)
	runA := c.issue(1)
	c.runBridge()
	if st, _ := c.evidenceRow(runA); st != "accepted" {
		t.Fatal(st)
	}
	saved := append([]byte(nil), c.lastSubmit...)
	runB := c.issue(2)
	c.tamper = func(r *http.Request, body []byte) ([]byte, *http.Response) {
		if !strings.HasSuffix(r.URL.Path, "/submit") {
			return nil, nil
		}
		var old, cur map[string]any
		json.Unmarshal(saved, &old)
		json.Unmarshal(body, &cur)
		ev := old["evidence"].(map[string]any)
		ev["runId"] = runB
		cur["evidence"] = ev
		b, _ := json.Marshal(cur)
		return b, nil
	}
	c.runBridge()
	if st, reason := c.evidenceRow(runB); st != "rejected" || reason != "nonce_replayed" {
		t.Fatalf("%s/%s", st, reason)
	}
	if c.canPublish(runB, 2) == nil {
		t.Fatal("replayed evidence must not publish")
	}
	// and the first success is superseded by the newer revision's job
	if gateReason(t, c.canPublish(runA, 1)) != "evidence_invalidated" {
		t.Fatal("older revision result must be invalidated")
	}
}

const (
	csPWPass = `import { test, expect } from '@playwright/test';
test('shop total', async ({ page }) => {
  await page.goto('/');
  await expect(page.locator('#t')).toBeVisible();
  await expect(page.getByRole('heading')).toHaveText('x');
});`
	csPWFail = `import { test, expect } from '@playwright/test';
test('shop total', async ({ page }) => {
  await page.goto('/');
  await expect(page.locator('#t')).toBeVisible();
  await expect(page.getByRole('heading')).toHaveText('nope', { timeout: 800 });
});`
)

// A real Playwright TS script is run by the real Bridge with the worker's runner; Whippet fixed the test and
// the number of expect() calls from the source before the run, so no managed recheck is needed.
func TestCrossStackRealPlaywrightScriptIsAcceptedWithoutRecheck(t *testing.T) {
	c := newCSStack(t, csPWPass)
	var kind string
	run := c.issue(1)
	c.f.p.DB.QueryRowContext(c.ctx, `SELECT script_kind FROM validation_jobs WHERE run_id=$1`, run).Scan(&kind)
	if kind != "playwright" {
		t.Fatal(kind)
	}
	c.runBridge()
	if st, reason := c.evidenceRow(run); st != "accepted" {
		t.Fatalf("%s/%s", st, reason)
	}
	if c.canPublish(run, 1) != nil || c.runStatus(run) != "succeeded" {
		t.Fatal("an accepted Playwright run publishes without any second test")
	}
	var recheck int
	c.f.p.DB.QueryRowContext(c.ctx, `SELECT count(*) FROM runs WHERE kind='validation'`).Scan(&recheck)
	if recheck != 1 {
		t.Fatalf("no recheck run is expected: %d", recheck)
	}
}

func TestCrossStackRealPlaywrightFailureAndTamper(t *testing.T) {
	c := newCSStack(t, csPWFail)
	run := c.issue(1)
	c.runBridge()
	if st, reason := c.evidenceRow(run); st != "failed" || reason != "tests_failed" {
		t.Fatalf("%s/%s", st, reason)
	}
	// the same failure reported as a pass on the wire is caught against the attached report
	c2 := newCSStack(t, csPWFail)
	c2.tamper = func(r *http.Request, body []byte) ([]byte, *http.Response) {
		if !strings.HasSuffix(r.URL.Path, "/submit") {
			return nil, nil
		}
		var m map[string]any
		json.Unmarshal(body, &m)
		ev := m["evidence"].(map[string]any)
		ev["status"] = "passed"
		tst := ev["tests"].([]any)[0].(map[string]any)
		tst["status"] = "passed"
		for _, a := range tst["assertions"].([]any) {
			a.(map[string]any)["status"] = "passed"
		}
		b, _ := json.Marshal(m)
		return b, nil
	}
	run2 := c2.issue(1)
	c2.runBridge()
	if st, reason := c2.evidenceRow(run2); st != "rejected" || reason != "report_mismatch" {
		t.Fatalf("%s/%s", st, reason)
	}
	if c2.canPublish(run2, 1) == nil {
		t.Fatal("forged pass must not publish")
	}
}
