package corgi

import (
	"errors"
	"testing"
	"time"

	corgisdk "github.com/kywk/corgi/sdks/go"
	"github.com/kywk/rudy"
)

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
	delay := 7 * time.Second
	if u := classify(&rudy.Error{Kind: rudy.RateLimited, HTTPStatus: 429, TraceID: "tr", RetryAfter: &delay}); u.status != 429 || u.retryAfter != delay || u.trace != "tr" || u.unknown {
		t.Fatalf("Rudy rate limit: %+v", u)
	}
	api := func(code int, after time.Duration) error {
		return &corgisdk.ProblemDetail{Status: code, Body: corgisdk.Object{"traceId": "tr", "retryAfter": after.Seconds()}}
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
