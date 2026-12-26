package db

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
)

// CheckSchemaVersion verifies every installed migration, ignoring successful
// unversioned callbacks. A matching latest version alone cannot prove V1 is intact.
func CheckSchemaVersion(ctx context.Context, conn *sql.DB) error {
	rows, err := conn.QueryContext(ctx, `SELECT version, checksum, success
 FROM public.flyway_schema_history WHERE version IS NOT NULL OR NOT success
 ORDER BY installed_rank`)
	if err != nil {
		return fmt.Errorf("schema version: expected %s, actual unavailable: %w", ExpectedVersion(), err)
	}
	defer rows.Close()
	last := "none"
	count := 0
	for rows.Next() {
		var version sql.NullString
		var checksum sql.NullInt32
		var success bool
		if err := rows.Scan(&version, &checksum, &success); err != nil {
			return err
		}
		if !success {
			return fmt.Errorf("schema version: expected %s, actual %s (failed migration: true)", ExpectedVersion(), version.String)
		}
		if count >= len(checksums) || version.String != strconv.Itoa(count+1) {
			return fmt.Errorf("schema version: expected V1 through V%s, actual %s at position %d", ExpectedVersion(), version.String, count+1)
		}
		if !checksum.Valid || checksum.Int32 != checksums[count] {
			return fmt.Errorf("schema checksum V%s: expected %d, actual %v", version.String, checksums[count], checksum.Int32)
		}
		last = version.String
		count++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if count != len(checksums) {
		return fmt.Errorf("schema version: expected %s, actual %s", ExpectedVersion(), last)
	}
	return nil
}

// MatchesBaseline keeps health checks consistent with startup validation.
func MatchesBaseline(ctx context.Context, conn *sql.DB, checksum int32) bool {
	return checksum == ExpectedChecksum() && CheckSchemaVersion(ctx, conn) == nil
}
