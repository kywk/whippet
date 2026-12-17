//go:build integration

package assembly

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/whippet/whippet/services/server/internal/bridge"
	"github.com/whippet/whippet/services/server/internal/core"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

// The Bridge delivery port is backed by the real workspace login records and
// the real SecretVault (AES-GCM, AAD bound to workspace/account/ref/version).
func TestBridgeVaultUsesVerifiedWorkspaceLogin(t *testing.T) {
	p, ctx := workspaceTestDB(t)
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 7)
	}
	vault, err := workspacedomain.NewSecretVault(base64.StdEncoding.EncodeToString(key))
	if err != nil || vault == nil {
		t.Fatal(err)
	}
	svc := workspacedomain.NewService(p.DB, workspacedomain.Config{Secrets: vault}, nil, nil, nil, nil, nil)
	bv := bridgeVault{ws: func() *workspacedomain.Service { return svc }}

	const origin, idp = "http://shop.example.test", "http://shop.example.test"
	user, pass := "synth-user-"+core.NewID()[:8], "SYNTH-PW-"+strings.ReplaceAll(core.NewID(), "-", "")
	ws, acct, guestAcct := core.NewID(), core.NewID(), core.NewID()
	ref, cfgVersion := core.NewID(), core.NewID()

	seed := func(scope string, verified bool, secretVersion int) {
		t.Helper()
		site := map[string]any{"targetOrigin": origin, "loginMethod": "form", "entryUrl": idp + "/login",
			"form":    map[string]any{"usernameSelector": "#u", "passwordSelector": "#p", "submitSelector": "#go"},
			"success": map[string]any{"url": origin + "/account", "visibleSelector": "#account"}}
		cfg := map[string]any{"name": "晴日小舖", "purpose": "t", "backgroundSummary": "t", "targets": []any{map[string]any{"name": "shop", "purpose": "t", "origin": origin, "testScope": scope}},
			"dependencies": []any{}, "excludedOrigins": []any{}, "exclusions": "", "loginRoles": []any{}, "defaultTestUrl": origin, "timeoutMs": 60000,
			"testAccounts": []any{map[string]any{"accountId": acct, "name": "會員", "role": "member", "purpose": "訂單", "sites": []any{site}}}}
		state := map[string]any{"sites": map[string]any{acct: map[string]any{origin: map[string]any{"version": cfgVersion}}}}
		if verified {
			state["sites"].(map[string]any)[acct].(map[string]any)[origin].(map[string]any)["runId"] = core.NewID()
			state["sites"].(map[string]any)[acct].(map[string]any)[origin].(map[string]any)["proof"] = map[string]any{"secretRef": ref, "secretVersion": 1, "verifiedAt": time.Now().UTC().Format(time.RFC3339)}
		}
		cj, _ := json.Marshal(cfg)
		sj, _ := json.Marshal(state)
		if _, err := p.DB.Exec(`INSERT INTO workspaces(id,name,lifecycle,canonical_config,login_state,scope_status) VALUES($1,'ws','active',$2,$3,'confirmed')
 ON CONFLICT (id) DO UPDATE SET canonical_config=$2,login_state=$3`, ws, string(cj), string(sj)); err != nil {
			t.Fatal(err)
		}
		if _, err := p.DB.Exec(`INSERT INTO conversations(id,workspace_id,owner_type) SELECT $1,$2,'workspace' WHERE NOT EXISTS (SELECT 1 FROM conversations WHERE workspace_id=$2)`, core.NewID(), ws); err != nil {
			t.Fatal(err)
		}
		if _, err := p.DB.Exec(`INSERT INTO workspace_roles(id,workspace_id,secret_ref,secret_version,configured) VALUES($1,$2,$3,$4,true)
 ON CONFLICT (id) DO UPDATE SET secret_ref=$3,secret_version=$4,configured=true`, acct, ws, ref, secretVersion); err != nil {
			t.Fatal(err)
		}
		nonce, sealed, err := vault.Seal(ws, acct, ref, secretVersion, workspacedomain.CredentialValues{Username: user, Password: pass})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.DB.Exec(`INSERT INTO workspace_secrets(workspace_id,role_id,secret_ref,secret_version,nonce,ciphertext) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`, ws, acct, ref, secretVersion, nonce, sealed); err != nil {
			t.Fatal(err)
		}
	}
	resolve := func(workspace, account, site string) (bridge.LoginDescriptor, error) {
		tx, err := p.DB.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		return bv.Resolve(ctx, tx, workspace, account, site)
	}
	open := func(d bridge.LoginDescriptor) (bridge.LoginSecret, error) {
		tx, _ := p.DB.BeginTx(ctx, nil)
		defer tx.Rollback()
		return bv.Open(ctx, tx, ws, d)
	}
	unavailable := func(label string, err error) {
		t.Helper()
		if !errors.Is(err, bridge.ErrCredentialUnavailable) {
			t.Fatalf("%s: want unavailable, got %v", label, err)
		}
	}

	// authenticated site, verified account: resolves; the secret opens only on Open
	seed("authenticated", true, 1)
	d, err := resolve(ws, acct, origin)
	if err != nil || d.Facts.SecretRef != ref || d.Facts.SecretVersion != 1 || d.Facts.ConfigVersion != cfgVersion || d.Facts.LoginOrigin != idp {
		t.Fatalf("%+v %v", d, err)
	}
	if b, _ := json.Marshal(d); strings.Contains(string(b), pass) || strings.Contains(string(b), user) {
		t.Fatal("descriptor must not hold the secret")
	}
	got, err := open(d)
	if err != nil || got.Username != user || got.Password != pass {
		t.Fatalf("%+v %v", got, err)
	}

	// wrong account, wrong site, other workspace
	_, err = resolve(ws, guestAcct, origin)
	unavailable("unknown account", err)
	_, err = resolve(ws, acct, "http://other.example.test")
	unavailable("wrong site", err)
	_, err = resolve(core.NewID(), acct, origin)
	unavailable("other workspace", err)

	// visitor-only site never yields a login
	seed("guest", true, 1)
	_, err = resolve(ws, acct, origin)
	unavailable("guest scope", err)

	// no success record yet
	seed("authenticated", false, 1)
	_, err = resolve(ws, acct, origin)
	unavailable("unverified", err)

	// credential rotated after verification: the old proof no longer matches, and an
	// already resolved descriptor cannot open the replaced secret
	seed("authenticated", true, 1)
	d, err = resolve(ws, acct, origin)
	if err != nil {
		t.Fatal(err)
	}
	ref2 := core.NewID()
	nonce, sealed, _ := vault.Seal(ws, acct, ref2, 2, workspacedomain.CredentialValues{Username: user, Password: pass + "-new"})
	mustExecDB(t, p.DB, `INSERT INTO workspace_secrets(workspace_id,role_id,secret_ref,secret_version,nonce,ciphertext) VALUES($1,$2,$3,2,$4,$5)`, ws, acct, ref2, nonce, sealed)
	mustExecDB(t, p.DB, `UPDATE workspace_roles SET secret_ref=$2,secret_version=2 WHERE id=$1`, acct, ref2)
	_, err = resolve(ws, acct, origin)
	unavailable("rotated, not re-verified", err)
	mustExecDB(t, p.DB, `UPDATE workspace_secrets SET revoked_at=now() WHERE workspace_id=$1 AND secret_ref=$2`, ws, ref)
	_, err = open(d)
	unavailable("revoked secret version", err)

	// workspace not confirmed (draft)
	mustExecDB(t, p.DB, `UPDATE workspaces SET lifecycle='draft' WHERE id=$1`, ws)
	_, err = resolve(ws, acct, origin)
	unavailable("draft workspace", err)

	// the page listing delegable sites never carries a secret and omits guest-only sites
	mustExecDB(t, p.DB, `UPDATE workspaces SET lifecycle='active' WHERE id=$1`, ws)
	sites, err := svc.AgentLoginSites(ctx, ws)
	if err != nil || len(sites) != 1 || sites[0].AccountID != acct || sites[0].Verified {
		t.Fatalf("%+v %v", sites, err) // rotated and not re-verified: listed, not verified
	}
	if b, _ := json.Marshal(sites); strings.Contains(string(b), pass) || strings.Contains(string(b), user) {
		t.Fatal("site list must not hold the secret")
	}
}

func mustExecDB(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.ExecContext(context.Background(), q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}
