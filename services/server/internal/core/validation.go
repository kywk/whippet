package core

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

func ValidMetadataText(s string, limit int) bool {
	return len(s) <= limit && utf8.ValidString(s) && !strings.ContainsRune(s, '\x00')
}

func CheckRevision(expected, current int) error {
	if expected < 1 {
		return fmt.Errorf("%w: revision must be positive", ErrInvalid)
	}
	if expected != current {
		return fmt.Errorf("%w: draft revision changed; reload the current draft", ErrConflict)
	}
	return nil
}

func ValidOutputText(s string, limit int) bool {
	return strings.TrimSpace(s) != "" && ValidMetadataText(s, limit)
}

func JSONText(value any) string { data, _ := json.Marshal(value); return string(data) }

func ScriptHash(script string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(script))) }
