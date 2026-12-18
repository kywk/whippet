//go:build integration

package corgi

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net"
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

	_ "github.com/lib/pq"

	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

const upstreamSHA = "d120f17aff3916794017d53540158c48af059ab9"

var (
	templateName string
	adminDB      *sql.DB
	databaseURL  *url.URL

	up     upstreamInfo
	upErr  error
	upOnce sync.Once
	upStop string
)

type upstreamInfo struct {
	Endpoint     string `json:"endpoint"`
	Token        string `json:"token"`
	AccessClient string `json:"accessClient"`
	Parent       string `json:"parent"`
	ParentID     string `json:"parentId"`
}

func TestMain(m *testing.M) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		os.Exit(m.Run())
	}
	code, err := runMain(dsn, m)
	if upStop != "" {
		_ = os.WriteFile(upStop, []byte("stop"), 0o600)
		time.Sleep(3 * time.Second)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(code)
}

func runMain(dsn string, m *testing.M) (int, error) {
	u, err := url.Parse(dsn)
	if err != nil || u.Hostname() == "" {
		return 1, fmt.Errorf("invalid TEST_DATABASE_URL")
	}
	databaseURL = u
	admin := *u
	admin.Path = "/postgres"
	if adminDB, err = sql.Open("postgres", admin.String()); err != nil {
		return 1, err
	}
	defer adminDB.Close()
	templateName = "whippet_aa12_template_" + strings.ReplaceAll(core.NewID(), "-", "")
	if _, err = adminDB.Exec("CREATE DATABASE " + templateName + " TEMPLATE template0"); err != nil {
		return 1, err
	}
	defer adminDB.Exec("DROP DATABASE " + templateName + " WITH (FORCE)")
	if err = migrateTemplate(); err != nil {
		return 1, err
	}
	return m.Run(), nil
}

func migrateTemplate() error {
	migrations, err := filepath.Abs("../../db/migration")
	if err != nil {
		return err
	}
	u := *databaseURL
	u.Path = "/" + templateName
	u.User = nil
	u.Scheme = "postgresql"
	cli, err := exec.LookPath("flyway")
	var args []string
	if err != nil {
		cli = "docker"
		if u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback() {
			port := u.Port()
			if port == "" {
				port = "5432"
			}
			u.Host = net.JoinHostPort("host.docker.internal", port)
		}
		args = []string{"run", "--rm", "--add-host", "host.docker.internal:host-gateway", "-v", migrations + ":/flyway/sql:ro", "-e", "FLYWAY_URL", "-e", "FLYWAY_USER", "-e", "FLYWAY_PASSWORD", "flyway/flyway:13.13.0"}
		migrations = "/flyway/sql"
	}
	args = append(args, "-locations=filesystem:"+migrations, "migrate", "validate")
	cmd := exec.Command(cli, args...)
	password, _ := databaseURL.User.Password()
	cmd.Env = append(os.Environ(), "FLYWAY_URL=jdbc:"+u.String(), "FLYWAY_USER="+databaseURL.User.Username(), "FLYWAY_PASSWORD="+password)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

func newDB(t *testing.T) (*sql.DB, context.Context) {
	t.Helper()
	if adminDB == nil {
		t.Skip("set TEST_DATABASE_URL to run PostgreSQL integration tests")
	}
	name := "whippet_aa12_case_" + strings.ReplaceAll(core.NewID(), "-", "")
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	t.Cleanup(cancel)
	if _, err := adminDB.ExecContext(ctx, "CREATE DATABASE "+name+" TEMPLATE "+templateName); err != nil {
		t.Fatal(err)
	}
	u := *databaseURL
	u.Path = "/" + name
	db, err := sql.Open("postgres", u.String())
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(32)
	t.Cleanup(func() {
		db.Close()
		adminDB.Exec("DROP DATABASE " + name + " WITH (FORCE)")
	})
	return db, ctx
}

func mustExec(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

// startUpstream launches the real Corgi Gateway (Corgi checkout at CORGI_SRC,
// pinned to upstreamSHA) with an isolated PostgreSQL through the harness file
// injected with `go test -overlay`. The upstream checkout is not modified.
func startUpstream(t *testing.T) upstreamInfo {
	t.Helper()
	upOnce.Do(func() {
		src := os.Getenv("CORGI_SRC")
		if src == "" {
			upErr = fmt.Errorf("skip:CORGI_SRC unset")
			return
		}
		if real, err := filepath.EvalSymlinks(src); err == nil {
			src = real // go -overlay matches real paths only
		}
		sha, err := exec.Command("git", "-C", src, "rev-parse", "HEAD").Output()
		if err != nil || strings.TrimSpace(string(sha)) != upstreamSHA {
			upErr = fmt.Errorf("CORGI_SRC must be at %s (got %q)", upstreamSHA, strings.TrimSpace(string(sha)))
			return
		}
		dir, err := os.MkdirTemp("", "whippet-aa12-upstream-")
		if err != nil {
			upErr = err
			return
		}
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			dir = real // go -overlay needs the real path (macOS /var -> /private/var)
		}
		harness, err := os.ReadFile("testdata/upstream/whippet_harness_test.go.txt")
		if err != nil {
			upErr = err
			return
		}
		hp := filepath.Join(dir, "whippet_harness_test.go")
		_ = os.WriteFile(hp, harness, 0o600)
		overlay, _ := json.Marshal(map[string]any{"Replace": map[string]string{filepath.Join(src, "integration", "whippet_harness_test.go"): hp}})
		op := filepath.Join(dir, "overlay.json")
		_ = os.WriteFile(op, overlay, 0o600)
		info, stop := filepath.Join(dir, "info.json"), filepath.Join(dir, "stop")
		upStop = stop
		goBin := os.Getenv("CORGI_GO")
		if goBin == "" {
			goBin = "/opt/homebrew/bin/go"
		}
		cmd := exec.Command(goBin, "test", "-overlay", op, "-count=1", "-run", "TestWhippetHarness", "-v", "./integration")
		cmd.Dir = src
		cmd.Env = append(os.Environ(), "PWD="+src, "GATEWAY_TEST_DATABASE_URL="+os.Getenv("TEST_DATABASE_URL"), "WHIPPET_HARNESS_INFO="+info, "WHIPPET_HARNESS_STOP="+stop)
		logf, _ := os.Create(filepath.Join(dir, "harness.log"))
		cmd.Stdout, cmd.Stderr = logf, logf
		if err := cmd.Start(); err != nil {
			upErr = err
			return
		}
		go cmd.Wait()
		for i := 0; i < 120; i++ {
			if cmd.ProcessState != nil {
				break
			}
			if raw, err := os.ReadFile(info); err == nil {
				upErr = json.Unmarshal(raw, &up)
				return
			}
			time.Sleep(time.Second)
		}
		upErr = fmt.Errorf("upstream harness did not start; see %s", logf.Name())
	})
	if upErr != nil {
		if strings.HasPrefix(upErr.Error(), "skip:") {
			t.Skip(strings.TrimPrefix(upErr.Error(), "skip:"))
		}
		t.Fatal(upErr)
	}
	return up
}

// ---- fault-injecting proxy ---------------------------------------------------

type fault struct {
	code       string
	status     int
	retryAfter string
	drop       bool // forward to the real Gateway, then cut the connection
	left       int  // -1 forever
}

// faultProxy sits between Whippet and the real Gateway. Without a rule every
// request is forwarded unchanged.
type faultProxy struct {
	*httptest.Server
	mu     sync.Mutex
	rules  map[string]*fault // key: METHOD path-suffix
	counts map[string]int
	bodies map[string][]int // status-query batch sizes
}

func newFaultProxy(t *testing.T, target string) *faultProxy {
	t.Helper()
	p := &faultProxy{rules: map[string]*fault{}, counts: map[string]int{}, bodies: map[string][]int{}}
	tu, _ := url.Parse(target)
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		key := r.Method + " " + r.URL.Path
		short := key
		switch {
		case strings.HasSuffix(r.URL.Path, "/status-query"):
			short = "POST status-query"
			var in struct {
				IDs []string `json:"externalProjectIds"`
			}
			_ = json.Unmarshal(body, &in)
			p.mu.Lock()
			p.bodies[short] = append(p.bodies[short], len(in.IDs))
			p.mu.Unlock()
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/subprojects"):
			short = "POST create"
		case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/subprojects"):
			short = "GET list"
		}
		p.mu.Lock()
		p.counts[short]++
		f := p.rules[short]
		if f != nil && f.left != 0 {
			if f.left > 0 {
				f.left--
			}
		} else {
			f = nil
		}
		p.mu.Unlock()
		if f != nil && f.status != 0 && !f.drop {
			if f.retryAfter != "" {
				w.Header().Set("Retry-After", f.retryAfter)
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(f.status)
			code := firstNonEmpty(f.code, fmt.Sprintf("fault_%d", f.status))
			fmt.Fprintf(w, `{"error":{"code":%q,"message":"injected","traceId":"trace_fixture"}}`, code)
			return
		}
		req, _ := http.NewRequestWithContext(r.Context(), r.Method, target+r.URL.RequestURI(), strings.NewReader(string(body)))
		req.Header = r.Header.Clone()
		req.Host = tu.Host
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		if f != nil && f.drop {
			hj, ok := w.(http.Hijacker)
			if ok {
				c, _, _ := hj.Hijack()
				c.Close()
			}
			return
		}
		for k, v := range resp.Header {
			w.Header()[k] = v
		}
		w.WriteHeader(resp.StatusCode)
		io.Copy(w, resp.Body)
	}))
	t.Cleanup(p.Close)
	return p
}

func (p *faultProxy) set(key string, f *fault) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if f == nil {
		delete(p.rules, key)
		return
	}
	p.rules[key] = f
}
func (p *faultProxy) count(key string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.counts[key]
}

// ---- Whippet-side fixtures ---------------------------------------------------

var (
	superActor = agentaccess.Actor{ID: "fx-super", Site: core.SuperAdmin}
	wsActor    = agentaccess.Actor{ID: "fx-wsadmin", Site: core.NoSiteRole, WorkspaceAdmin: true}
	testKeyB64 = "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=" // 32 bytes, test only
)

type env struct {
	db     *sql.DB
	ctx    context.Context
	svc    *agentaccess.Service
	proxy  *faultProxy
	vault  *workspace.SecretVault
	corgi  agentaccess.Source
	ext    agentaccess.Source
	up     upstreamInfo
	aad    func(sourceID, ref string) []byte
	skills string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	info := startUpstream(t)
	db, ctx := newDB(t)
	vault, err := workspace.NewSecretVault(testKeyB64)
	if err != nil || vault == nil {
		t.Fatal("test vault", err)
	}
	e := &env{db: db, ctx: ctx, svc: agentaccess.NewService(db), vault: vault, up: info, proxy: newFaultProxy(t, info.Endpoint)}
	e.aad = func(sourceID, ref string) []byte {
		return []byte("whippet.agent-source-key.v1:" + sourceID + ":" + ref)
	}
	e.skills, _ = filepath.Abs("../../../../runtimes/worker/skills")
	ref := core.NewID()
	extra, _ := json.Marshal(ParentExtra{Project: info.Parent, AccessClient: info.AccessClient})
	e.corgi, err = e.svc.CreateSource(ctx, superActor, agentaccess.CreateSourceInput{
		Kind: agentaccess.KindCorgi, Name: "corgi-sp6", Enabled: true, Roles: agentaccess.Roles,
		Config: agentaccess.SourceConfig{Endpoint: e.proxy.URL, CredentialRef: ref, Extra: extra},
	})
	if err != nil {
		t.Fatal(err)
	}
	nonce, sealed, err := vault.SealModelKey(e.aad(e.corgi.ID, ref), info.Token)
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, `INSERT INTO agent_source_secrets(secret_ref,source_id,secret_version,nonce,ciphertext) VALUES($1,$2,1,$3,$4)`, ref, e.corgi.ID, nonce, sealed)
	e.ext, err = e.svc.CreateSource(ctx, superActor, agentaccess.CreateSourceInput{Kind: agentaccess.KindExternal, Name: "ext", Enabled: true, Roles: agentaccess.Roles})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) manager() *Subprojects {
	m := NewSubprojects(e.db, VaultKeyOpener(e.db, func() ModelKeyVault { return e.vault }, e.aad), e.skills)
	return m
}

func (e *env) workspace(t *testing.T, name string) string {
	t.Helper()
	id := core.NewID()
	mustExec(t, e.db, `INSERT INTO workspaces(id,name) VALUES($1,$2)`, id, name)
	for _, src := range []string{e.corgi.ID, e.ext.ID} {
		if err := e.svc.SetGrants(e.ctx, superActor, src, id, agentaccess.Roles); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

func (e *env) assign(t *testing.T, ws string, setup, qa *string) {
	t.Helper()
	cur, err := e.svc.GetAssignments(e.ctx, ws)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SetAssignments(e.ctx, wsActor, ws, cur.Revision, []agentaccess.AssignmentInput{
		{Role: agentaccess.RoleWorkspaceSetup, SourceID: setup}, {Role: agentaccess.RoleQAAuthor, SourceID: qa},
	}); err != nil {
		t.Fatal(err)
	}
}

func str(s string) *string { return &s }
