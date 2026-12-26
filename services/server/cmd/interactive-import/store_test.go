//go:build integration

package main

import (
	"database/sql"
	"os"
	"strings"
	"testing"
)

func TestImportTransaction(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires migrated TEST_DATABASE_URL")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal("open test database")
	}
	defer db.Close()
	// Limit all unqualified queries to this session's temporary schema.
	ctx := t.Context()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal("connect test database")
	}
	defer conn.Close()
	_, err = conn.ExecContext(ctx, `SET search_path=pg_temp;
 CREATE TEMP TABLE platform_users (LIKE public.platform_users INCLUDING ALL);
 CREATE TEMP TABLE workspaces (LIKE public.workspaces INCLUDING ALL);
 CREATE TEMP TABLE external_identity (LIKE public.external_identity INCLUDING ALL);
 CREATE TEMP TABLE interactive_policy (LIKE public.interactive_policy INCLUDING ALL);
 CREATE TEMP TABLE interactive_event (LIKE public.interactive_event INCLUDING ALL);
 INSERT INTO platform_users VALUES ('operator','Admin','site_admin'),('qa','QA','none');
 INSERT INTO workspaces(id,name) VALUES ('aaaaaaaa-0000-4000-8000-000000000001','QA')`)
	if err != nil {
		t.Fatal(err)
	}
	b, err := readBatch(strings.NewReader(exampleBatch))
	if err != nil {
		t.Fatal(err)
	}
	check := func(revision, events int) {
		t.Helper()
		var m, p, n int
		if err := conn.QueryRowContext(ctx, `SELECT COALESCE((SELECT revision FROM external_identity),0),
 COALESCE((SELECT revision FROM interactive_policy),0),(SELECT count(*) FROM interactive_event)`).Scan(&m, &p, &n); err != nil || m != revision || p != revision || n != events {
			t.Fatalf("revisions %d/%d events %d: %v", m, p, n, err)
		}
	}
	if importBatch(ctx, conn, "qa", b, true) == nil {
		t.Fatal("non-admin")
	}
	if err := importBatch(ctx, conn, "operator", b, false); err != nil {
		t.Fatal(err)
	}
	check(0, 0)
	if err := importBatch(ctx, conn, "operator", b, true); err != nil {
		t.Fatal(err)
	}
	check(1, 2)
	b.Identities[0].ExpectedRevision = 1
	b.Identities[0].Enabled = false
	if importBatch(ctx, conn, "operator", b, true) == nil {
		t.Fatal("stale policy")
	}
	check(1, 2)
	b.Policies[0].ExpectedRevision = 1
	if err := importBatch(ctx, conn, "operator", b, true); err != nil {
		t.Fatal(err)
	}
	check(2, 4)
}
