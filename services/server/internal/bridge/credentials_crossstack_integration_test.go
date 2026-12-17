//go:build integration

package bridge

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/core"
)

// loginSite is the test target: a cookie-session login form plus a protected page.
type loginSite struct {
	*httptest.Server
	mu       sync.Mutex
	sessions map[string]bool
	logins   int
	user     string
	pass     string
}

func newLoginSite(t *testing.T, user, pass string) *loginSite {
	s := &loginSite{sessions: map[string]bool{}, user: user, pass: pass}
	form := `<form method=post action=/login><input id=u name=u><input id=p name=p type=password><button id=go>登入</button></form>`
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET" && r.URL.Path == "/login":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(form))
		case r.Method == "POST" && r.URL.Path == "/login":
			r.ParseForm()
			if r.Form.Get("u") == s.user && r.Form.Get("p") == s.pass {
				sid := core.NewID()
				s.mu.Lock()
				s.sessions[sid] = true
				s.logins++
				s.mu.Unlock()
				http.SetCookie(w, &http.Cookie{Name: "sid", Value: sid, Path: "/", HttpOnly: true})
				http.Redirect(w, r, "/account", http.StatusFound)
				return
			}
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`<p id=rejected>帳號或密碼錯誤</p>` + form))
		case r.URL.Path == "/account":
			c, err := r.Cookie("sid")
			s.mu.Lock()
			ok := err == nil && s.sessions[c.Value]
			s.mu.Unlock()
			if !ok {
				http.Redirect(w, r, "/login", http.StatusFound)
				return
			}
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`<div id=account>會員中心</div>`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *loginSite) loginCount() int { s.mu.Lock(); defer s.mu.Unlock(); return s.logins }

func fp(user, pass string) string {
	h := sha256.Sum256([]byte(user + ":" + pass))
	return hex.EncodeToString(h[:])
}

type driver struct {
	t       *testing.T
	root    string
	baseURL string
	cred    string
	state   string
	out     bytes.Buffer // everything the Bridge side printed
}

func newDriver(t *testing.T, baseURL, cred string) *driver {
	t.Helper()
	root, err := filepath.Abs("../../../..")
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(root, "scripts/test/agent-access/login-driver.mjs")
	if _, err := os.Stat(script); err != nil {
		t.Skip("login driver missing")
	}
	if _, err := os.Stat(filepath.Join(root, "runtimes/agent-bridge/dist/login/index.js")); err != nil {
		t.Skip("run `npm --prefix runtimes/agent-bridge run build` first")
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	return &driver{t: t, root: root, baseURL: baseURL, cred: cred, state: t.TempDir()}
}

// run calls the real TypeScript login components. The request travels on stdin only.
func (d *driver) run(in map[string]any) map[string]any {
	d.t.Helper()
	in["baseURL"], in["credential"], in["stateDir"] = d.baseURL, d.cred, d.state
	raw, _ := json.Marshal(in)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", filepath.Join(d.root, "scripts/test/agent-access/login-driver.mjs"))
	cmd.Dir = d.root
	cmd.Stdin = bytes.NewReader(raw)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		d.t.Fatalf("driver: %v\n%s\n%s", err, stdout.String(), stderr.String())
	}
	d.out.Write(stdout.Bytes())
	d.out.Write(stderr.Bytes())
	var res map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		d.t.Fatalf("driver output %q: %v", stdout.String(), err)
	}
	return res
}

func (d *driver) lease(ce *credEnv) map[string]any {
	return map[string]any{"attemptId": ce.lease.AttemptID, "leaseId": ce.lease.LeaseID, "generation": ce.lease.Generation}
}

func wantErr(t *testing.T, res map[string]any, code, reason string) {
	t.Helper()
	if res["error"] != code || (reason != "" && res["reason"] != reason) {
		t.Fatalf("want %s/%s, got %v", code, reason, res)
	}
}

// TestT10CrossStack drives the real Go Bridge HTTP handler with the real
// TypeScript login components, real Chromium and a local login site. Only the
// workspace login records (CredentialVault) are a fake here; the real
// workspace vault is covered in the assembly tests.
func TestT10CrossStackThreeModesAndRefusals(t *testing.T) {
	ce := setupCred(t)
	site := newLoginSite(t, ce.user, ce.secret)
	ce.rebase(site.URL)
	ce.claimLease()
	srv := httptest.NewServer(ce.svc.Handler())
	defer srv.Close()
	d := newDriver(t, srv.URL+"/api/agent/v1", ce.cred)
	base := func(action string) map[string]any {
		return map[string]any{"action": action, "lease": d.lease(ce), "accountId": ce.acct, "origin": site.URL}
	}
	want := fp(ce.user, ce.secret)

	// 1. agent_tool: the registered login tool signs in; the model-facing result is a result only.
	res := d.run(base("tool"))
	r, _ := res["result"].(map[string]any)
	if r == nil || r["ok"] != true || site.loginCount() != 1 {
		t.Fatalf("tool: %v logins=%d", res, site.loginCount())
	}
	// 2. agent_direct: a different recipient (private channel) receives the same account's login.
	ce.setPolicy(agentaccess.ModeDirect, true)
	res = d.run(base("direct"))
	if res["fingerprint"] != want || res["wiped"] != true {
		t.Fatalf("direct: %v", res)
	}
	// the tool recipient cannot take the direct-mode secret, nor the channel the tool-mode one
	in := base("grant")
	in["recipient"] = "login_tool"
	wantErr(t, d.run(in), "credential_denied", "recipient_mismatch")
	ce.setPolicy(agentaccess.ModeTool, false)
	in["recipient"] = "agent_private_channel"
	wantErr(t, d.run(in), "credential_denied", "recipient_mismatch")
	// 3. managed accounts are never delivered to a Bridge (they use the Worker login channel).
	ce.setPolicy(agentaccess.ModeManaged, false)
	wantErr(t, d.run(base("direct")), "credential_denied", "mode_not_deliverable")
	ce.setPolicy(agentaccess.ModeTool, false)

	// wrong account / wrong site
	in = base("tool")
	in["accountId"] = core.NewID()
	wantErr(t, d.run(in), "credential_denied", "account_not_in_task")
	in = base("tool")
	in["origin"] = "http://127.0.0.1:1"
	wantErr(t, d.run(in), "credential_denied", "account_not_delegated")
	if site.loginCount() != 1 {
		t.Fatal("a refused login must not reach the site")
	}

	// credential version changed between permit and redemption; replay of a used permit
	grant := func(recipient string) string {
		in := base("grant")
		in["recipient"] = recipient
		g, _ := d.run(in)["grant"].(map[string]any)
		if g == nil {
			t.Fatal("no grant")
		}
		return g["grantId"].(string)
	}
	redeem := func(id, recipient string) map[string]any {
		in := base("redeem")
		in["recipient"], in["grantId"] = recipient, id
		return d.run(in)
	}
	id := grant("login_tool")
	ce.login.secretVersion, ce.login.secretRef = 2, core.NewID()
	wantErr(t, redeem(id, "login_tool"), "credential_denied", "credential_changed")
	// the site still has the old password; the account's credential rotated, so the new one is delivered now
	ce.login.pass = "ROTATED-" + ce.secret
	id = grant("login_tool")
	if got := redeem(id, "login_tool"); got["fingerprint"] != fp(ce.user, ce.login.pass) {
		t.Fatalf("rotated delivery: %v", got)
	}
	wantErr(t, redeem(id, "login_tool"), "credential_denied", "grant_used")

	// cross-lease replay: a permit of lease 1 redeemed under lease 2
	ce.login.pass = ce.secret
	id = grant("login_tool")
	l1 := ce.lease
	if _, err := ce.svc.Release(ce.ctx, ce.inst, l1.AttemptID, ReleaseRequest{LeaseID: l1.LeaseID, Generation: l1.Generation, Stopped: true, Cleanup: "clean"}); err != nil {
		t.Fatal(err)
	}
	ce.claimLease()
	wantErr(t, redeem(id, "login_tool"), "credential_denied", "grant_mismatch")

	// revoked authority stops new delivery
	id = grant("login_tool")
	if _, err := ce.db.Exec(`DELETE FROM source_grants WHERE source_id=$1`, ce.srcID); err != nil {
		t.Fatal(err)
	}
	wantErr(t, redeem(id, "login_tool"), "lease_stale", "grant_revoked")
	wantErr(t, d.run(base("tool")), "lease_stale", "")

	// nothing synthetic outside the delivery responses: Bridge output, database, server logs
	if strings.Contains(d.out.String(), ce.secret) || strings.Contains(d.out.String(), ce.user) {
		t.Fatal("Bridge output holds the synthetic credential")
	}
	ce.scanNoSecret()
	if _, err := url.Parse(srv.URL); err != nil {
		t.Fatal(err)
	}
	outcomes := ce.auditOutcomes()
	if outcomes["delivered:"] != 3 || outcomes["denied:recipient_mismatch"] < 2 {
		t.Fatalf("audit %v", outcomes)
	}
}
