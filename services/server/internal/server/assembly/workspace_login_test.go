package assembly

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func TestWLA2LoginEvidence(t *testing.T) {
	const target = "https://orders.example"
	good := json.RawMessage(`{"observedOrigin":"https://orders.example","guest":"denied","submitted":true,"authenticated":"selector_visible"}`)
	for _, test := range []struct {
		name, status string
		raw          json.RawMessage
		resolved     bool
		want, reason string
	}{
		{"verified", "succeeded", good, true, "succeeded", ""},
		{"no credential resolution", "succeeded", good, false, "failed", "invalid_evidence"},
		{"wrong site", "succeeded", json.RawMessage(strings.ReplaceAll(string(good), "orders", "support")), true, "failed", "invalid_evidence"},
		{"form only", "succeeded", json.RawMessage(`{"submitted":true}`), true, "failed", "invalid_evidence"},
		{"rejection", "failed", json.RawMessage(`{"reason":"login_rejected"}`), true, "failed", "login_rejected"},
		{"unsafe failure", "failed", json.RawMessage(`{"reason":"login_rejected","password":"synthetic"}`), true, "failed", "invalid_evidence"},
		{"timeout", "timed_out", nil, false, "timed_out", "timed_out"},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, reason := workspacedomain.LoginResultDisposition(workspacedomain.LoginResult{Status: test.status, LoginVerification: test.raw}, target, test.resolved)
			if status != test.want || reason != test.reason {
				t.Fatalf("got %s/%s, want %s/%s", status, reason, test.want, test.reason)
			}
		})
	}
}

func TestAccountSnapshotPublicProjection(t *testing.T) {
	id := core.NewID()
	config := workspacedomain.WorkspaceConfig{Targets: []workspacedomain.WorkspaceOrigin{{Origin: "https://orders.example"}}, TestAccounts: []workspacedomain.TestAccount{{AccountID: &id}}}
	binding := workspacedomain.LoginBinding{AccountID: id, TargetOrigin: config.Targets[0].Origin, SecretRef: core.NewID(), SecretVersion: 1}
	snapshot := workspacedomain.WorkspaceContext{
		WorkspaceID: core.NewID(),
		RoleRefs:    []workspacedomain.RoleRef{{RoleID: id, SecretRef: &binding.SecretRef, SecretVersion: &binding.SecretVersion, Configured: true}},
	}
	workspacedomain.SetAccountSnapshot(&snapshot, &config, []workspacedomain.LoginBinding{binding})
	public := author.ScrubExternalContext(&snapshot)
	if public.SchemaVersion != "2" || public.AccountBindings != nil || public.RoleRefs[0].SecretRef != nil ||
		public.RoleRefs[0].SecretVersion != nil || public.TestAccounts[0].AccountID != id ||
		snapshot.RoleRefs[0].SecretRef == nil || len(snapshot.AccountBindings) != 1 {
		t.Fatal("MCP projection leaked private binding references or changed its source snapshot")
	}
	if raw := core.JSONText(rundomain.Run{WorkspaceContext: &snapshot}); strings.Contains(raw, "accountBindings") {
		t.Fatal("public Run exposes a trusted account binding")
	}
}
