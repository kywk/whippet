//go:build integration

package assembly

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

	serverdb "github.com/whippet/whippet/services/server/db"
	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/access/audit"
	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/node"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

var templateName string
var adminDB *sql.DB
var databaseURL *url.URL

func TestMain(m *testing.M) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		os.Exit(m.Run())
	}
	code, err := runDatabaseTests(dsn, m)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(code)
}

func runDatabaseTests(dsn string, m *testing.M) (int, error) {
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Hostname() == "" || len(u.Path) < 2 {
		return 1, fmt.Errorf("invalid TEST_DATABASE_URL")
	}
	databaseURL = u
	admin := *u
	admin.Path = "/postgres"
	adminDB, err = sql.Open("postgres", admin.String())
	if err != nil {
		return 1, err
	}
	defer adminDB.Close()
	templateName = "whippet_template_" + strings.ReplaceAll(core.NewID(), "-", "")
	if _, err = adminDB.Exec("CREATE DATABASE " + templateName + " TEMPLATE template0"); err != nil {
		return 1, err
	}
	defer func() {
		if _, err := adminDB.Exec("DROP DATABASE " + templateName); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
	}()
	if err = prepareTemplate(); err != nil {
		return 1, err
	}
	return m.Run(), nil
}

func prepareTemplate() error {
	migrations, err := filepath.Abs("../../../db/migration")
	if err != nil {
		return err
	}
	seed, err := filepath.Abs("../../../../../deploy/db/seed-local")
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
		args = []string{"run", "--rm", "--add-host", "host.docker.internal:host-gateway", "-v", migrations + ":/flyway/sql:ro", "-v", seed + ":/flyway/seed:ro", "-e", "FLYWAY_URL", "-e", "FLYWAY_USER", "-e", "FLYWAY_PASSWORD", "flyway/flyway:13.13.0"}
		migrations = "/flyway/sql"
		seed = "/flyway/seed"
	}
	args = append(args, "-locations=filesystem:"+migrations+",filesystem:"+seed, "migrate", "validate")
	cmd := exec.Command(cli, args...)
	password, _ := databaseURL.User.Password()
	cmd.Env = append(os.Environ(), "FLYWAY_URL=jdbc:"+u.String(), "FLYWAY_USER="+databaseURL.User.Username(), "FLYWAY_PASSWORD="+password)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("prepare Flyway test template: %w", err)
	}
	return nil
}

func WorkspaceTestDB(t *testing.T) (*services, context.Context) {
	t.Helper()
	if adminDB == nil {
		t.Skip("set TEST_DATABASE_URL to run PostgreSQL integration tests")
	}
	name := "whippet_case_" + strings.ReplaceAll(core.NewID(), "-", "")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	if _, err := adminDB.ExecContext(ctx, "CREATE DATABASE "+name+" TEMPLATE "+templateName); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := adminDB.Exec("DROP DATABASE " + name + " WITH (FORCE)"); err != nil {
			t.Error(err)
		}
	})
	u := *databaseURL
	u.Path = "/" + name
	db, err := sql.Open("postgres", u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	store := (&services{DB: db, AgentRouter: &fixtureRouter{}, AuthorIntent: allowFixtureAuthorIntent}).WithRun(nil).WithTestcase()
	audits := audit.Store{}
	store.WithAccess(access.NewService(db, accessWorkspace{}, accessRevocations{&store.BrowserService, &store.AuthorService}, audits), access.RoleStore{}, access.TokenStateStore{}, audits)
	store.Nodes = newFixtureNodeService(store)
	store.WithWorkspace(workspacedomain.Config{AgentDefaults: agentaccess.NewService(db)})
	return store.WithBrowser().WithPlan().WithAuthor(), ctx
}

func newFixtureNodeService(store *services) *node.Service {
	return node.NewService(store.DB, store.accessRoles, store.accessAudits, workspacedomain.LockActiveManagementWorkspace)
}

func workspaceTestDB(t *testing.T) (*services, context.Context) {
	t.Helper()
	return WorkspaceTestDB(t)
}

func fixtureDatabaseURL(t *testing.T, ctx context.Context, p *services) string {
	t.Helper()
	var name string
	if err := p.DB.QueryRowContext(ctx, `SELECT current_database()`).Scan(&name); err != nil {
		t.Fatal(err)
	}
	u := *databaseURL
	u.Path = "/" + name
	return u.String()
}

func TestStartupSchemaVersion(t *testing.T) {
	for _, tc := range []struct{ name, statement, want string }{
		{"matching", "", ""}, {"mismatch", "UPDATE flyway_schema_history SET version='42'", "actual 42"},
		{"empty", "DELETE FROM flyway_schema_history", "actual none"}, {"failed", "UPDATE flyway_schema_history SET success=false", "failed migration: true"},
		{"missing baseline", "DELETE FROM flyway_schema_history WHERE version='1'", "actual 2"},
		{"pending upgrade", "DELETE FROM flyway_schema_history WHERE version<>'1'", "actual 1"},
		{"baseline checksum", "UPDATE flyway_schema_history SET checksum=checksum+1 WHERE version='1'", "schema checksum V1"},
		{"MCP checksum", "UPDATE flyway_schema_history SET checksum=NULL WHERE version='2'", "schema checksum V2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, ctx := workspaceTestDB(t)
			if tc.statement != "" {
				if _, err := p.DB.ExecContext(ctx, tc.statement); err != nil {
					t.Fatal(err)
				}
			}
			if serverdb.MatchesBaseline(ctx, p.DB, serverdb.ExpectedChecksum()) != (tc.want == "") {
				t.Fatal("health probe misclassified Flyway baseline")
			}
			err := serverdb.CheckSchemaVersion(ctx, p.DB)
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "expected") {
				t.Fatalf("unexpected schema check: %v", err)
			}
		})
	}
}
