package db

import (
	"bytes"
	"embed"
	"hash/crc32"
	"strconv"
	"strings"
)

//go:embed migration/V*__*.sql
var migrations embed.FS

// Migrations use consecutive integer versions starting at V1. Index by number
// so V10 follows V9 even though ReadDir returns names in lexical order.
var checksums = loadChecksums()

func loadChecksums() []int32 {
	entries, err := migrations.ReadDir("migration")
	if err != nil || len(entries) == 0 {
		panic("missing embedded Flyway migrations")
	}
	result := make([]int32, len(entries))
	seen := make([]bool, len(entries))
	for _, entry := range entries {
		version, _, _ := strings.Cut(strings.TrimPrefix(entry.Name(), "V"), "__")
		n, err := strconv.Atoi(version)
		if err != nil || n < 1 || n > len(entries) || strconv.Itoa(n) != version || seen[n-1] {
			panic("invalid or duplicate Flyway version: " + entry.Name())
		}
		data, err := migrations.ReadFile("migration/" + entry.Name())
		if err != nil {
			panic(err)
		}
		seen[n-1] = true
		result[n-1] = flywayChecksum(data)
	}
	return result
}

func ExpectedVersion() string { return strconv.Itoa(len(checksums)) }

// ExpectedChecksum returns the latest migration's checksum.
func ExpectedChecksum() int32 { return checksums[len(checksums)-1] }

// Flyway computes CRC32 without the UTF-8 byte-order mark or line endings.
func flywayChecksum(data []byte) int32 {
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	h := crc32.NewIEEE()
	for _, line := range bytes.Split(data, []byte("\n")) {
		h.Write(bytes.TrimSuffix(line, []byte("\r")))
	}
	return int32(h.Sum32())
}
