package db

import (
	"bytes"
	"embed"
	"hash/crc32"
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

// ExpectedChecksum matches Flyway's CRC32 over the UTF-8 baseline without
// its byte-order mark or line endings. Use the schema built into this binary.
func ExpectedChecksum() int32 {
	data, err := migrations.ReadFile("migration/V" + ExpectedVersion() + "__schema.sql")
	if err != nil {
		panic(err)
	}
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	h := crc32.NewIEEE()
	for _, line := range bytes.Split(data, []byte("\n")) {
		h.Write(bytes.TrimSuffix(line, []byte("\r")))
	}
	return int32(h.Sum32())
}
