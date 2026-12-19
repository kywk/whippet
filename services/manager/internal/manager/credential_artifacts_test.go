package manager

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"testing"
)

func TestCredentialArtifactRedactionMatchesLog(t *testing.T) {
	const message = `demo a&b|demo a\u0026b|demo+a%26b|demo%20a&b|demo`
	const want = "[redacted]|[redacted]|[redacted]|[redacted]|[redacted]"
	attachment := credentialZIP(t, "inner.zip", credentialZIP(t, "trace.txt", []byte(message)))
	name := fmtHash(attachment) + ".zip"
	// The filename must be replaced before its prefix can be redacted.
	values := []string{"", "demo", "demo a&b", name[:8]}
	m := Manager{secrets: map[string][]string{"attempt": values}}
	if got := m.redactCredentialLog("attempt", message); got != want {
		t.Fatalf("log = %q", got)
	}

	dir := t.TempDir()
	out := filepath.Join(dir, "output")
	if err := os.MkdirAll(filepath.Join(out, "data"), 0700); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(out, "data", name)
	if err := os.WriteFile(old, attachment, 0600); err != nil {
		t.Fatal(err)
	}
	report := filepath.Join(out, "report.html")
	data, err := json.Marshal(map[string]string{"message": message, "path": "data/" + name})
	if err != nil {
		t.Fatal(err)
	}
	payload := base64.StdEncoding.EncodeToString(credentialZIP(t, "report.json", data))
	html := "<template>data:application/zip;base64," + payload + "</template>"
	if err := os.WriteFile(report, []byte(html), 0600); err != nil {
		t.Fatal(err)
	}
	if err := sanitizeCredentialOutputs(dir, values); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("original attachment still accessible: %v", err)
	}
	data, err = os.ReadFile(report)
	if err != nil {
		t.Fatal(err)
	}
	match := embeddedReportZIP.FindSubmatch(data)
	if match == nil {
		t.Fatal("missing embedded report")
	}
	raw, err := base64.StdEncoding.DecodeString(string(match[1]))
	if err != nil {
		t.Fatal(err)
	}
	data = readCredentialZIP(t, raw, "report.json")
	var result struct{ Message, Path string }
	if err := json.Unmarshal(data, &result); err != nil || result.Message != want || !evidencePattern.MatchString(result.Path) {
		t.Fatalf("unexpected report %s: %v", data, err)
	}
	archive, err := os.ReadFile(filepath.Join(out, result.Path))
	if err != nil {
		t.Fatal(err)
	}
	inner := readCredentialZIP(t, archive, "inner.zip")
	if got := readCredentialZIP(t, inner, "trace.txt"); string(got) != want {
		t.Fatalf("trace = %q", got)
	}
}

func readCredentialZIP(t *testing.T, data []byte, name string) []byte {
	t.Helper()
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	body, err := fs.ReadFile(reader, name)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func credentialZIP(t *testing.T, name string, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	entry, err := w.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestCredentialArtifactRejectsInvalidZIP(t *testing.T) {
	nested := credentialZIP(t, "inner.zip", credentialZIP(t, "trace.txt", []byte("demo")))
	for name, data := range map[string][]byte{
		"truncated": nested[:4],
		"too-deep":  credentialZIP(t, "nested.zip", nested),
	} {
		if _, err := scrubCredentialBytes(data, secretReplacer([]string{"demo"}), 0); !errors.Is(err, errCredentials) {
			t.Errorf("%s: got %v, want errCredentials", name, err)
		}
	}
}
