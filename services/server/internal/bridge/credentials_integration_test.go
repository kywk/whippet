//go:build integration

package bridge

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/core"
)

const siteOrigin = "http://shop.example.test"

// ---- fakes: the workspace login records are a separate port in this package ----

type fakeLogin struct {
	configVersion string
	secretRef     string
	secretVersion int
	loginOrigin   string
	user, pass    string
	unavailable   bool
}

type fakeVault struct {
	mu    sync.Mutex
	sites map[string]*fakeLogin
}

func newFakeVault() *fakeVault { return &fakeVault{sites: map[string]*fakeLogin{}} }

func fvKey(ws, account, origin string) string { return ws + "|" + account + "|" + origin }

func (f *fakeVault) set(ws, account, origin string, l fakeLogin) *fakeLogin {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sites[fvKey(ws, account, origin)] = &l
	return &l
}

type fvBinding struct {
	key           string
	secretVersion int
}

func (f *fakeVault) Resolve(_ context.Context, _ *sql.Tx, ws, account, origin string) (LoginDescriptor, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	l := f.sites[fvKey(ws, account, origin)]
	if l == nil || l.unavailable {
		return LoginDescriptor{}, ErrCredentialUnavailable
	}
	return LoginDescriptor{Facts: agentaccess.LoginFacts{ConfigVersion: l.configVersion, SecretRef: l.secretRef, SecretVersion: l.secretVersion, LoginOrigin: l.loginOrigin},
		EntryURL: l.loginOrigin + "/login", Form: map[string]string{"usernameSelector": "#u", "passwordSelector": "#p", "submitSelector": "#go", "loginRejectedSelector": "#rejected"},
		Success: map[string]string{"url": l.loginOrigin + "/account", "visibleSelector": "#account"}, Binding: fvBinding{fvKey(ws, account, origin), l.secretVersion}}, nil
}

func (f *fakeVault) Open(_ context.Context, _ *sql.Tx, _ string, d LoginDescriptor) (LoginSecret, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b := d.Binding.(fvBinding)
	l := f.sites[b.key]
	if l == nil || l.unavailable || l.secretVersion != b.secretVersion {
		return LoginSecret{}, ErrCredentialUnavailable
	}
	return LoginSecret{Username: l.user, Password: l.pass}, nil
}

// acctTasks hands the same fixed task as stubTasks plus the lease's account refs.
type acctTasks struct {
	mu   sync.Mutex
	refs []string
}

func (a *acctTasks) set(refs ...string) { a.mu.Lock(); a.refs = refs; a.mu.Unlock() }
func (a *acctTasks) Load(ctx context.Context, tx *sql.Tx, c ClaimInfo) (Task, error) {
	t, err := stubTasks{}.Load(ctx, tx, c)
	a.mu.Lock()
	t.AccountRefs = append([]string{}, a.refs...)
	a.mu.Unlock()
	return t, err
}

// ---- env ----

type credEnv struct {
	*env
	vault  *fakeVault
	tasks  *acctTasks
	admin  string
	acct   string // account id
	secret string // synthetic password (must never leave the delivery response)
	user   string
	lease  *Lease
	runID  string
	login  *fakeLogin
	logs   *bytes.Buffer
	site   string
}

func setupCred(t *testing.T) *credEnv {
	t.Helper()
	vault, tasks := newFakeVault(), &acctTasks{}
	e := setup(t, func(c *Config) { c.Vault = vault; c.Tasks = tasks })
	ce := &credEnv{env: e, vault: vault, tasks: tasks, acct: core.NewID(), secret: "SYNTH-PW-" + strings.ReplaceAll(core.NewID(), "-", ""), user: "synth-user-" + core.NewID()[:8], logs: &bytes.Buffer{}}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(ce.logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })
	ce.site = siteOrigin
	ce.admin = "adm-" + core.NewID()[:8]
	mustExec(t, e.db, `INSERT INTO platform_users(id,display_name,site_role) VALUES($1,'Policy Admin','none')`, ce.admin)
	mustExec(t, e.db, `INSERT INTO workspace_memberships(workspace_id,user_id,role) VALUES($1,$2,'workspace_admin')`, e.ws, ce.admin)
	ce.login = vault.set(e.ws, ce.acct, siteOrigin, fakeLogin{configVersion: core.NewID(), secretRef: core.NewID(), secretVersion: 1, loginOrigin: siteOrigin, user: ce.user, pass: ce.secret})
	tasks.set(ce.acct)
	ce.setPolicy(agentaccess.ModeTool, false)
	return ce
}

// setPolicy writes the account entry of the instance's policy directly (the
// W route that normally does so is covered by agentaccess tests).
func (ce *credEnv) setPolicy(mode string, disclosure bool) {
	ce.t.Helper()
	acct := map[string]any{"accountId": ce.acct, "origin": ce.site, "credentialMode": mode}
	if disclosure {
		acct["disclosure"] = map[string]any{"approvedBy": ce.admin, "environmentHash": "sha256:seed", "approvedAt": time.Now().UTC().Format(time.RFC3339)}
	}
	raw, _ := json.Marshal([]any{acct})
	mustExec(ce.t, ce.db, `UPDATE execution_policies SET accounts=$2,origins=ARRAY[$3],updated_by=$4,account_revision=account_revision+1 WHERE id=$1`, ce.policy, string(raw), ce.site, ce.admin)
}

// rebase points the account, policy and fake login at another site origin.
func (ce *credEnv) rebase(origin string) {
	ce.t.Helper()
	ce.site = origin
	ce.login = ce.vault.set(ce.ws, ce.acct, origin, fakeLogin{configVersion: core.NewID(), secretRef: core.NewID(), secretVersion: 1, loginOrigin: origin, user: ce.user, pass: ce.secret})
	ce.setPolicy(agentaccess.ModeTool, false)
}

func (ce *credEnv) claimLease() *Lease {
	ce.t.Helper()
	ce.runID = ce.queue(ce.ws)
	r := ce.claim("claim-" + core.NewID()[:8])
	if r.Lease == nil {
		ce.t.Fatal("no lease")
	}
	ce.lease = r.Lease
	return r.Lease
}

func (ce *credEnv) req(recipient string) credentialGrantRequest {
	return credentialGrantRequest{LeaseID: ce.lease.LeaseID, Generation: ce.lease.Generation, AccountID: ce.acct, Origin: ce.site, Recipient: recipient}
}

func (ce *credEnv) grant(recipient string) (agentaccess.DeliveryGrant, error) {
	return ce.svc.IssueCredentialGrant(ce.ctx, ce.inst, ce.lease.AttemptID, ce.req(recipient))
}

func (ce *credEnv) deliver(grantID, recipient string) (CredentialDelivery, error) {
	return ce.svc.DeliverCredential(ce.ctx, ce.inst, ce.lease.AttemptID, credentialRequest{credentialGrantRequest: ce.req(recipient), GrantID: grantID})
}

func (ce *credEnv) full(recipient string) (CredentialDelivery, error) {
	g, err := ce.grant(recipient)
	if err != nil {
		return CredentialDelivery{}, err
	}
	return ce.deliver(g.ID, recipient)
}

func wantDenied(t *testing.T, err error, reason string) {
	t.Helper()
	if code(err) != "credential_denied" || agentaccess.DenyReason(err) != reason {
		// bridge-side errors carry the reason as Reason on the same code
		var ae *agentaccess.Error
		if !asAE(err, &ae) || ae.Code != "credential_denied" || ae.Reason != reason {
			t.Fatalf("want credential_denied/%s, got %v", reason, err)
		}
	}
}

func asAE(err error, target **agentaccess.Error) bool {
	for err != nil {
		if e, ok := err.(*agentaccess.Error); ok {
			*target = e
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

func (ce *credEnv) auditOutcomes() map[string]int {
	rows, err := ce.db.Query(`SELECT outcome||':'||reason,count(*) FROM credential_audit GROUP BY 1`)
	if err != nil {
		ce.t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var k string
		var n int
		rows.Scan(&k, &n)
		out[k] = n
	}
	return out
}

// scanNoSecret fails if the synthetic password or username exists anywhere in
// the database (every public table, row text) or in the captured logs.
func (ce *credEnv) scanNoSecret() {
	ce.t.Helper()
	rows, err := ce.db.Query(`SELECT table_name FROM information_schema.tables WHERE table_schema='public' AND table_type='BASE TABLE'`)
	if err != nil {
		ce.t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var n string
		rows.Scan(&n)
		tables = append(tables, n)
	}
	rows.Close()
	for _, tb := range tables {
		for _, needle := range []string{ce.secret, ce.user} {
			var n int
			if err := ce.db.QueryRow(`SELECT count(*) FROM public."`+tb+`" x WHERE x::text LIKE '%'||$1||'%'`, needle).Scan(&n); err != nil {
				ce.t.Fatal(tb, err)
			}
			if n != 0 {
				ce.t.Fatalf("synthetic credential found in table %s", tb)
			}
		}
	}
	if strings.Contains(ce.logs.String(), ce.secret) || strings.Contains(ce.logs.String(), ce.user) {
		ce.t.Fatal("synthetic credential found in logs")
	}
}

// ---- tests ----

func TestCredentialToolAndDirectModesDeliverToDifferentRecipients(t *testing.T) {
	ce := setupCred(t)
	ce.claimLease()
	// agent_tool: only the registered login tool recipient is accepted.
	d, err := ce.full(agentaccess.RecipientTool)
	if err != nil || d.Credential.Password != ce.secret || d.Credential.Username != ce.user || d.Mode != "agent_tool" || d.Recipient != "login_tool" || d.LoginOrigin != siteOrigin {
		t.Fatalf("%+v %v", d, err)
	}
	_, err = ce.full(agentaccess.RecipientDirect)
	wantDenied(t, err, "recipient_mismatch")

	// agent_direct needs a recorded disclosure approval and the private channel recipient.
	ce.setPolicy(agentaccess.ModeDirect, false)
	_, err = ce.full(agentaccess.RecipientDirect)
	wantDenied(t, err, "disclosure_missing")
	ce.setPolicy(agentaccess.ModeDirect, true)
	_, err = ce.full(agentaccess.RecipientTool)
	wantDenied(t, err, "recipient_mismatch") // the tool recipient cannot take a direct-mode secret
	d, err = ce.full(agentaccess.RecipientDirect)
	if err != nil || d.Mode != "agent_direct" || d.Recipient != "agent_private_channel" || d.Credential.Password != ce.secret {
		t.Fatalf("%+v %v", d, err)
	}
	// managed accounts are never delivered to a Bridge.
	ce.setPolicy(agentaccess.ModeManaged, false)
	_, err = ce.full(agentaccess.RecipientTool)
	wantDenied(t, err, "mode_not_deliverable")
	got := ce.auditOutcomes()
	if got["delivered:"] != 2 || got["denied:recipient_mismatch"] != 2 || got["denied:disclosure_missing"] != 1 || got["denied:mode_not_deliverable"] != 1 {
		t.Fatalf("audit %v", got)
	}
	// The audit list shows this workspace and instance only, newest first.
	audit, err := ce.service.ListCredentialAudit(ce.ctx, ce.ws, ce.inst.ID, 2)
	if err != nil || len(audit) != 2 || audit[0].Reason != "mode_not_deliverable" || audit[0].CreatedAt.Before(audit[1].CreatedAt) {
		t.Fatalf("%+v %v", audit, err)
	}
	for _, key := range [][2]string{{ce.ws2, ce.inst.ID}, {ce.ws, core.NewID()}} {
		if audit, err = ce.service.ListCredentialAudit(ce.ctx, key[0], key[1], 0); err != nil || len(audit) != 0 {
			t.Fatalf("audit crossed its boundary: %+v %v", audit, err)
		}
	}
	ce.scanNoSecret()
}

func TestCredentialWrongAccountSiteAndLoginDestination(t *testing.T) {
	ce := setupCred(t)
	ce.claimLease()
	other := core.NewID()
	r := ce.req(agentaccess.RecipientTool)
	r.AccountID = other // not in the task refs
	_, err := ce.svc.IssueCredentialGrant(ce.ctx, ce.inst, ce.lease.AttemptID, r)
	wantDenied(t, err, "account_not_in_task")
	ce.tasks.set(ce.acct, other) // in the task but not in the policy
	_, err = ce.svc.IssueCredentialGrant(ce.ctx, ce.inst, ce.lease.AttemptID, r)
	wantDenied(t, err, "account_not_delegated")
	r = ce.req(agentaccess.RecipientTool)
	r.Origin = "http://evil.example.test" // wrong site
	_, err = ce.svc.IssueCredentialGrant(ce.ctx, ce.inst, ce.lease.AttemptID, r)
	wantDenied(t, err, "account_not_delegated")
	// the login destination must be inside the approved origins (login-dependent services).
	ce.login.loginOrigin = "http://idp.example.test"
	_, err = ce.grant(agentaccess.RecipientTool)
	wantDenied(t, err, "login_origin_not_approved")
	ce.login.loginOrigin = siteOrigin
	// a guest-only/unverified site has no login to hand out.
	ce.login.unavailable = true
	_, err = ce.grant(agentaccess.RecipientTool)
	wantDenied(t, err, "credential_unavailable")
	ce.login.unavailable = false
	if _, err = ce.full(agentaccess.RecipientTool); err != nil {
		t.Fatal(err)
	}
	// malformed requests
	bad := ce.req(agentaccess.RecipientTool)
	bad.Recipient = "model"
	_, err = ce.svc.IssueCredentialGrant(ce.ctx, ce.inst, ce.lease.AttemptID, bad)
	wantCode(t, err, "invalid_request")
	ce.scanNoSecret()
}

func TestCredentialVersionChangeReplayAndExpiry(t *testing.T) {
	ce := setupCred(t)
	ce.claimLease()
	// credential rotated between grant and delivery: refuse, then a fresh grant works.
	g, err := ce.grant(agentaccess.RecipientTool)
	if err != nil {
		t.Fatal(err)
	}
	ce.login.secretVersion, ce.login.secretRef = 2, core.NewID()
	_, err = ce.deliver(g.ID, agentaccess.RecipientTool)
	wantDenied(t, err, "credential_changed")
	// login config version changes also invalidate an open permit.
	g, err = ce.grant(agentaccess.RecipientTool)
	if err != nil {
		t.Fatal(err)
	}
	ce.login.configVersion = core.NewID()
	_, err = ce.deliver(g.ID, agentaccess.RecipientTool)
	wantDenied(t, err, "credential_changed")
	// account revision change (policy edit) too.
	g, err = ce.grant(agentaccess.RecipientTool)
	if err != nil {
		t.Fatal(err)
	}
	ce.setPolicy(agentaccess.ModeTool, false)
	_, err = ce.deliver(g.ID, agentaccess.RecipientTool)
	wantDenied(t, err, "credential_changed")
	// delivery limit per attempt/account/site stops a loop.
	for i := agentaccess.MaxDeliveriesPerAttempt - 3; i > 0; i-- {
		if _, err = ce.grant(agentaccess.RecipientTool); err != nil {
			t.Fatal(err)
		}
	}
	_, err = ce.grant(agentaccess.RecipientTool)
	wantDenied(t, err, "delivery_limit")

	// one-time: a used permit cannot be replayed; unknown ids are refused.
	ce2 := setupCred(t)
	ce2.claimLease()
	g, _ = ce2.grant(agentaccess.RecipientTool)
	if _, err = ce2.deliver(g.ID, agentaccess.RecipientTool); err != nil {
		t.Fatal(err)
	}
	_, err = ce2.deliver(g.ID, agentaccess.RecipientTool)
	wantDenied(t, err, "grant_used")
	_, err = ce2.deliver(core.NewID(), agentaccess.RecipientTool)
	wantDenied(t, err, "grant_unknown")
	_, err = ce2.deliver("not-an-id", agentaccess.RecipientTool)
	wantDenied(t, err, "grant_unknown")
	// expiry
	ce3 := setupCred(t)
	ce3.claimLease()
	g, _ = ce3.grant(agentaccess.RecipientTool)
	mustExec(t, ce3.db, `UPDATE credential_grants SET expires_at=now()-interval '1 second' WHERE id=$1`, g.ID)
	_, err = ce3.deliver(g.ID, agentaccess.RecipientTool)
	wantDenied(t, err, "grant_expired")
	for _, c := range []*credEnv{ce, ce2, ce3} {
		c.scanNoSecret()
	}
}

func TestCredentialCrossLeaseAndCrossInstanceReplay(t *testing.T) {
	ce := setupCred(t)
	l1 := ce.claimLease()
	g, err := ce.grant(agentaccess.RecipientTool)
	if err != nil {
		t.Fatal(err)
	}
	// the permit of lease 1 cannot be redeemed under another attempt/lease of the same instance.
	if _, err = ce.svc.Release(ce.ctx, ce.inst, l1.AttemptID, ReleaseRequest{LeaseID: l1.LeaseID, Generation: l1.Generation, Stopped: true, Cleanup: "clean"}); err != nil {
		t.Fatal(err)
	}
	ce.claimLease() // new run, new attempt, new lease
	_, err = ce.deliver(g.ID, agentaccess.RecipientTool)
	wantDenied(t, err, "grant_mismatch")
	// old lease triple against its own (closed) attempt is stale
	_, err = ce.svc.DeliverCredential(ce.ctx, ce.inst, l1.AttemptID, credentialRequest{credentialGrantRequest: credentialGrantRequest{LeaseID: l1.LeaseID, Generation: l1.Generation, AccountID: ce.acct, Origin: siteOrigin, Recipient: agentaccess.RecipientTool}, GrantID: g.ID})
	wantCode(t, err, "lease_stale")
	// wrong lease id / generation on the live attempt
	r := ce.req(agentaccess.RecipientTool)
	r.LeaseID = core.NewID()
	_, err = ce.svc.IssueCredentialGrant(ce.ctx, ce.inst, ce.lease.AttemptID, r)
	wantCode(t, err, "lease_stale")
	// another paired instance cannot touch this attempt.
	other, _ := ce.pair(1)
	_, err = ce.svc.IssueCredentialGrant(ce.ctx, other, ce.lease.AttemptID, ce.req(agentaccess.RecipientTool))
	wantCode(t, err, "not_found")
	ce.scanNoSecret()
}

func TestCredentialRevocationStopsNewDelivery(t *testing.T) {
	// instance revoked after a permit was issued
	ce := setupCred(t)
	ce.claimLease()
	g, err := ce.grant(agentaccess.RecipientTool)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ce.svc.Revoke(ce.ctx, super, ce.srcID, "", ce.inst.ID, "rv-cred-1"); err != nil {
		t.Fatal(err)
	}
	_, err = ce.deliver(g.ID, agentaccess.RecipientTool) // Revoke already cancelled the lease
	wantCode(t, err, "lease_stale")
	_, err = ce.grant(agentaccess.RecipientTool)
	wantCode(t, err, "lease_stale")
	ce.scanNoSecret()

	// the source grant was removed while the lease is still live: authority is re-derived
	ce = setupCred(t)
	ce.claimLease()
	g, _ = ce.grant(agentaccess.RecipientTool)
	mustExec(t, ce.db, `DELETE FROM source_grants WHERE source_id=$1`, ce.srcID)
	_, err = ce.deliver(g.ID, agentaccess.RecipientTool)
	wantCode(t, err, "grant_revoked")

	// the approving user lost their authority
	ce = setupCred(t)
	ce.claimLease()
	g, _ = ce.grant(agentaccess.RecipientTool)
	mustExec(t, ce.db, `DELETE FROM workspace_memberships WHERE user_id=$1`, ce.admin)
	_, err = ce.deliver(g.ID, agentaccess.RecipientTool)
	wantDenied(t, err, "approver_revoked")

	// the stage was removed from the policy / source grant removed mid lease
	ce = setupCred(t)
	ce.claimLease()
	g, _ = ce.grant(agentaccess.RecipientTool)
	mustExec(t, ce.db, `UPDATE execution_policies SET stages=ARRAY['repair'] WHERE id=$1`, ce.policy)
	_, err = ce.deliver(g.ID, agentaccess.RecipientTool)
	wantCode(t, err, "grant_revoked")

	// a stale probe (environment drift) blocks delivery too
	ce = setupCred(t)
	ce.claimLease()
	g, _ = ce.grant(agentaccess.RecipientTool)
	mustExec(t, ce.db, `UPDATE agent_instances SET environment_hash='sha256:drifted' WHERE id=$1`, ce.inst.ID)
	_, err = ce.deliver(g.ID, agentaccess.RecipientTool)
	wantDenied(t, err, "environment_drift")
}

func TestCredentialHTTPWireNoStoreAndStrictDecode(t *testing.T) {
	ce := setupCred(t)
	l := ce.claimLease()
	srv := httptest.NewServer(ce.svc.Handler())
	defer srv.Close()
	post := func(path, cred string, body any) (*http.Response, []byte) {
		raw, _ := json.Marshal(body)
		req, _ := http.NewRequest("POST", srv.URL+"/api/agent/v1/attempts/"+l.AttemptID+path, bytes.NewReader(raw))
		if cred != "" {
			req.Header.Set("Authorization", "Bearer "+cred)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, b
	}
	base := map[string]any{"leaseId": l.LeaseID, "generation": l.Generation, "accountId": ce.acct, "origin": siteOrigin, "recipient": "login_tool"}
	if resp, _ := post("/credentials/grant", "", base); resp.StatusCode != 401 {
		t.Fatalf("no bearer: %d", resp.StatusCode)
	}
	withExtra := map[string]any{"password": "x"}
	for k, v := range base {
		withExtra[k] = v
	}
	if resp, _ := post("/credentials/grant", ce.cred, withExtra); resp.StatusCode != 400 {
		t.Fatalf("unknown field: %d", resp.StatusCode)
	}
	resp, body := post("/credentials/grant", ce.cred, base)
	var g map[string]any
	json.Unmarshal(body, &g)
	if resp.StatusCode != 200 || g["grantId"] == nil || resp.Header.Get("Cache-Control") != "no-store" || bytes.Contains(body, []byte(ce.secret)) {
		t.Fatalf("grant %d %s %v", resp.StatusCode, body, resp.Header)
	}
	base["grantId"] = g["grantId"]
	resp, body = post("/credentials", ce.cred, base)
	if resp.StatusCode != 200 || resp.Header.Get("Cache-Control") != "no-store" || !bytes.Contains(body, []byte(ce.secret)) {
		t.Fatalf("deliver %d %s %v", resp.StatusCode, body, resp.Header)
	}
	// replay: refused, and the refusal body carries no secret and no stored value
	resp, body = post("/credentials", ce.cred, base)
	if resp.StatusCode != 403 || bytes.Contains(body, []byte(ce.secret)) || !bytes.Contains(body, []byte("grant_used")) {
		t.Fatalf("replay %d %s", resp.StatusCode, body)
	}
	ce.scanNoSecret()
}

func TestCredentialRoutesNeedWiring(t *testing.T) {
	e := setup(t) // no vault
	e.queue(e.ws)
	l := e.claim("claim-nowire-1").Lease
	_, err := e.svc.IssueCredentialGrant(e.ctx, e.inst, l.AttemptID, credentialGrantRequest{LeaseID: l.LeaseID, Generation: l.Generation, AccountID: core.NewID(), Origin: siteOrigin, Recipient: agentaccess.RecipientTool})
	wantCode(t, err, "not_configured")
}
