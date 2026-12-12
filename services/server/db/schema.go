package db

import (
	"context"
	"database/sql"
	"fmt"
)

// CheckSchemaVersion verifies the Flyway baseline before the server accepts work.
func CheckSchemaVersion(ctx context.Context, conn *sql.DB) error {
	expected := ExpectedVersion()
	var actual sql.NullString
	var failed bool
	err := conn.QueryRowContext(ctx, `SELECT
 (SELECT version FROM public.flyway_schema_history WHERE version IS NOT NULL ORDER BY installed_rank DESC LIMIT 1),
 EXISTS (SELECT FROM public.flyway_schema_history WHERE NOT success)`).Scan(&actual, &failed)
	if err != nil {
		return fmt.Errorf("schema version: expected %s, actual unavailable: %w", expected, err)
	}
	if !actual.Valid {
		return fmt.Errorf("schema version: expected %s, actual none", expected)
	}
	if actual.String != expected || failed {
		return fmt.Errorf("schema version: expected %s, actual %s (failed migration: %t)", expected, actual.String, failed)
	}
	return nil
}

// MatchesBaseline compares only versioned migrations, excluding Flyway callbacks.
func MatchesBaseline(ctx context.Context, conn *sql.DB, checksum int32) bool {
	var match bool
	err := conn.QueryRowContext(ctx, `SELECT count(*)=1 AND bool_and(version=$1 AND success AND checksum=$2)
 FROM public.flyway_schema_history WHERE version IS NOT NULL`, ExpectedVersion(), checksum).Scan(&match)
	return err == nil && match
}
