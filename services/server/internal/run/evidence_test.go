package run

import (
	"bytes"
	"crypto/sha1"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/core"
)

func evidenceName(body []byte, extension string) string {
	return fmt.Sprintf("data/%x.%s", sha1.Sum(body), extension)
}

func TestEvidenceNamesLimitsAndStorageValidation(t *testing.T) {
	files, err := NewLocalArtifacts(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	runID, attemptID := core.NewID(), core.NewID()
	// Transport fixture deliberately only has a ZIP signature: no unpacking or
	// full-archive parsing is part of this server contract.
	zip := []byte("PK\x03\x04synthetic trace")
	md := []byte("# 錯誤情境\n<script>untrusted</script>\n")
	for _, tc := range []struct {
		body  []byte
		ext   string
		limit int64
	}{{zip, "zip", 64 << 20}, {md, "md", 1 << 20}} {
		name := evidenceName(tc.body, tc.ext)
		if !ValidArtifact(name) || !ArtifactAllowed("run", name) || !ArtifactAllowed("validation", name) || ArtifactAllowed("author", name) || ArtifactAllowed("unknown", name) || ArtifactLimit(name) != tc.limit {
			t.Fatalf("evidence allowlist/limit: %s", name)
		}
		first, err := files.Save(runID, attemptID, name, bytes.NewReader(tc.body))
		if err != nil {
			t.Fatal(err)
		}
		retry, err := files.Save(runID, attemptID, name, bytes.NewReader(tc.body))
		if err != nil || retry.StorageKey != first.StorageKey || retry.SHA256 != first.SHA256 {
			t.Fatalf("identical upload did not preserve key/hash: %+v %v", retry, err)
		}
		if _, err := files.Save(runID, attemptID, name, strings.NewReader("conflicting content")); !errors.Is(err, core.ErrInvalid) {
			t.Fatalf("wrong filename hash accepted: %v", err)
		}
		f, err := files.Open(first.StorageKey)
		if err != nil {
			t.Fatal(err)
		}
		saved, err := io.ReadAll(f)
		f.Close()
		if err != nil || !bytes.Equal(saved, tc.body) {
			t.Fatal("saved evidence bytes changed")
		}
	}
	for _, name := range []string{"trace.zip", "error-context.md", "data/" + strings.Repeat("A", 40) + ".zip", "data/" + strings.Repeat("a", 39) + ".md", "data/" + strings.Repeat("a", 40) + ".ZIP", "data/" + strings.Repeat("a", 40) + ".html", "data/../trace.zip", "data/extra/" + strings.Repeat("a", 40) + ".md"} {
		if ValidArtifact(name) {
			t.Fatalf("unsupported evidence path accepted: %s", name)
		}
	}
	for _, tc := range []struct {
		body []byte
		ext  string
	}{{[]byte("not a ZIP"), "zip"}, {[]byte{0xff, 0xfe}, "md"}, {nil, "md"}} {
		if _, err := files.Save(runID, attemptID, evidenceName(tc.body, tc.ext), bytes.NewReader(tc.body)); !errors.Is(err, core.ErrInvalid) {
			t.Fatalf("bad evidence bytes accepted: %s %v", tc.ext, err)
		}
	}
	oversize := bytes.Repeat([]byte("m"), int(MaxMarkdownBytes+1))
	if _, err := files.Save(runID, attemptID, evidenceName(oversize, "md"), bytes.NewReader(oversize)); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("oversized Markdown accepted: %v", err)
	}
	if err := checkEvidenceQuota(31, MaxEvidenceTotalBytes-MaxArtifactBytes, MaxArtifactBytes); err != nil {
		t.Fatal("exact combined quota rejected")
	}
	for _, quota := range [][3]int64{{32, 0, 1}, {0, MaxEvidenceTotalBytes, 1}} {
		if err := checkEvidenceQuota(quota[0], quota[1], quota[2]); !errors.Is(err, core.ErrInvalid) {
			t.Fatal("combined ZIP/MD quota exceeded")
		}
	}
}
