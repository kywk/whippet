package db

import (
	"embed"
	"strings"
)

//go:embed migration/V*__*.sql
var migrations embed.FS

// ExpectedVersion reads the single baseline's version from its embedded filename.
func ExpectedVersion() string {
	entries, err := migrations.ReadDir("migration")
	if err != nil || len(entries) != 1 {
		panic("expected one embedded Flyway baseline")
	}
	version, _, _ := strings.Cut(strings.TrimPrefix(entries[0].Name(), "V"), "__")
	return version
}
