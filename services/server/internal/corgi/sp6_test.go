package corgi

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	corgisdk "github.com/whippet/corgi/sdks/go"
)

func skillsRoot(t *testing.T) string {
	t.Helper()
	p, _ := filepath.Abs("../../../../runtimes/worker/skills")
	return p
}

func TestManifestIsValidAndDeterministic(t *testing.T) {
	doc, err := SP6Manifest(skillsRoot(t), "testing", "ac_x")
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Skills) != 8 || len(doc.Agents) != 2 || doc.Namespace != "whippet" || doc.AccessClient != "ac_x" {
		t.Fatalf("shape: %d skills %d agents", len(doc.Skills), len(doc.Agents))
	}
	m, err := corgisdk.Validate(corgisdk.ManifestInput{Document: doc})
	if err != nil || !strings.HasPrefix(m.ManifestHash, "sha256:") {
		t.Fatalf("validate: %v", err)
	}
	again, _ := SP6Manifest(skillsRoot(t), "testing", "ac_x")
	m2, err := corgisdk.Validate(corgisdk.ManifestInput{Document: again})
	if err != nil || m2.ManifestHash != m.ManifestHash {
		t.Fatalf("hash not deterministic: %v", err)
	}
	if len(m.Agents) != 2 {
		t.Fatalf("requirements: %+v", m.Agents)
	}
	for _, s := range doc.Skills {
		if len(s.Content) > 32768 {
			t.Errorf("%s over 32 KiB", s.Name)
		}
	}
}

func TestManifestRejectsBadInput(t *testing.T) {
	doc, _ := SP6Manifest(skillsRoot(t), "testing", "")
	doc.Skills[0].Content = strings.Repeat("a", 32769)
	if _, err := corgisdk.Validate(corgisdk.ManifestInput{Document: doc}); err == nil {
		t.Fatal("oversized skill accepted")
	}
	if _, err := SP6SkillBody(skillsRoot(t), "no-such-skill"); err == nil {
		t.Fatal("missing skill accepted")
	}
}

func TestGatewayURLAndParentConfigValidation(t *testing.T) {
	for _, ok := range []string{"https://corgi.example.com", "http://127.0.0.1:8080", "http://localhost:1"} {
		if err := ValidateGatewayURL(ok); err != nil {
			t.Errorf("%s rejected: %v", ok, err)
		}
	}
	for _, bad := range []string{"http://corgi.example.com", "https://u:p@corgi.example.com", "https://corgi.example.com?x=1", "https://corgi.example.com#f", "ftp://x", "", "https://"} {
		if err := ValidateGatewayURL(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if e, err := ParseParentExtra([]byte(`{"project":"testing","accessClient":"ac_abc"}`)); err != nil || e.Project != "testing" {
		t.Fatalf("valid extra: %v", err)
	}
	for _, bad := range []string{`{"project":"Bad Name"}`, `{"project":"testing","accessClient":"x"}`, `{"project":"testing","extra":1}`, `[1]`} {
		if _, err := ParseParentExtra([]byte(bad)); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

func TestStatusMappingCoversTheSixCorgiStates(t *testing.T) {
	want := map[string]string{"PENDING_CONFIGURATION": LinkPendingSet, "PARTIALLY_AVAILABLE": LinkPartial, "AVAILABLE": LinkAvailable,
		"UNAVAILABLE": LinkUnavailable, "SUSPENDED": LinkPaused, "ARCHIVED": LinkArchived}
	for in, out := range want {
		if got, err := mapCorgiStatus(in); err != nil || got != out {
			t.Errorf("%s -> %q %v", in, got, err)
		}
	}
	if _, err := mapCorgiStatus("NEW"); err == nil {
		t.Fatal("unknown status accepted")
	}
}

func TestClassifyUpstreamErrors(t *testing.T) {
	api := func(code int, after time.Duration) error {
		return errors.Join(&corgisdk.SDKError{Code: "x", TraceID: "tr"}, &corgisdk.APIError{StatusCode: code, RetryAfter: after})
	}
	if u := classify(api(429, 7*time.Second)); u.status != 429 || u.retryAfter != 7*time.Second || u.unknown || u.trace != "tr" {
		t.Fatalf("429: %+v", u)
	}
	for _, c := range []int{403, 404, 409} {
		if u := classify(api(c, 0)); u.status != c || u.unknown {
			t.Fatalf("%d: %+v", c, u)
		}
	}
	if u := classify(errors.New("connection reset")); !u.unknown {
		t.Fatal("transport failure must be an unknown result")
	}
	if u := classify(api(502, 0)); !u.unknown {
		t.Fatal("5xx must be an unknown result")
	}
	if backoff(0) != 5*time.Second || backoff(20) != 5*time.Minute {
		t.Fatalf("backoff %v %v", backoff(0), backoff(20))
	}
}

func TestExternalProjectIDIsStable(t *testing.T) {
	if ExternalProjectID("0b7f") != "whippet-0b7f" {
		t.Fatal("external id")
	}
}
