//go:build integration

package bridge

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "github.com/lib/pq"

	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/core"
)

var (
	templateName string
	adminDB      *sql.DB
	databaseURL  *url.URL
)

func TestMain(m *testing.M) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		os.Exit(m.Run())
	}
	code, err := run(dsn, m)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(code)
}

func run(dsn string, m *testing.M) (int, error) {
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
	templateName = "whippet_bridge_template_" + strings.ReplaceAll(core.NewID(), "-", "")
	if _, err = adminDB.Exec("CREATE DATABASE " + templateName + " TEMPLATE template0"); err != nil {
		return 1, err
	}
	defer adminDB.Exec("DROP DATABASE " + templateName + " WITH (FORCE)")
	if err = migrateTemplate(); err != nil {
		return 1, err
	}
	return m.Run(), nil
}

// migrateTemplate applies only the single V1 baseline: no seed callback, so
// every identity in these tests comes from the fixtures below.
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
	name := "whippet_bridge_case_" + strings.ReplaceAll(core.NewID(), "-", "")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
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

func newWorkspace(t *testing.T, db *sql.DB, name string) string {
	t.Helper()
	id := core.NewID()
	mustExec(t, db, `INSERT INTO workspaces(id,name) VALUES($1,$2)`, id, name)
	return id
}

// newRun inserts the smallest valid workspace-author run.
func newRun(t *testing.T, db *sql.DB, workspace string) string {
	t.Helper()
	id := core.NewID()
	mustExec(t, db, `INSERT INTO runs(id,script_snapshot,timeout_ms,kind,workspace_settings,workspace_id,script_origin,author_payload)
VALUES($1,'',60000,'author','{}',$2,'manual','{"skillId":"workspace-author","skillVersion":"1"}')`, id, workspace)
	return id
}

var (
	super = agentaccess.Actor{ID: "fx-super", Site: core.SuperAdmin}
	wsAdm = agentaccess.Actor{ID: "fx-wsadmin", Site: core.NoSiteRole, WorkspaceAdmin: true}
)
