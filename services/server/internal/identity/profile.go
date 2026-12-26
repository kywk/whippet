// Package identity validates delegated access independently of Agent Tokens.
package identity

import (
	"bytes"
	"encoding/json"
	"net/url"
	"os"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/whippet/whippet/services/server/internal/core"
)

type Profile struct {
	ID       string   `json:"id"`
	Issuer   string   `json:"issuer"`
	Tenant   string   `json:"tenant"`
	Audience string   `json:"audience"`
	ClientID string   `json:"clientId"`
	JWKSURL  string   `json:"jwksUrl"`
	Kind     string   `json:"kind"`
	Tools    []string `json:"tools"`
}

func httpsURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Fragment == ""
}

func LoadProfiles(path string) ([]Profile, error) {
	if path == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var profiles []Profile
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if !utf8.Valid(raw) || core.StrictJSONNoDuplicates(raw) != nil || d.Decode(&profiles) != nil || profiles == nil {
		return nil, core.ErrInvalid
	}
	ids := map[string]bool{}
	bindings := map[[3]string]bool{}
	for _, p := range profiles {
		key := [3]string{p.Issuer, p.Audience, p.ClientID}
		if ids[p.ID] || bindings[key] || !httpsURL(p.Issuer) || !httpsURL(p.JWKSURL) ||
			(p.Kind != "entra" && p.Kind != "oidc") || !ValidTools(p.Tools) {
			return nil, core.ErrInvalid
		}
		for _, s := range []string{p.ID, p.Tenant, p.Audience, p.ClientID} {
			if s == "" || strings.TrimSpace(s) != s {
				return nil, core.ErrInvalid
			}
		}
		ids[p.ID] = true
		bindings[key] = true
	}
	return profiles, nil
}

// Keep the deployment and importer allowlists identical. The server additionally
// requires an explicit handler and a matching registry definition.
var ReadTools = []string{"workspace_list", "workspace_get_context", "test_search", "test_get", "catalog_search", "catalog_get", "run_search", "run_status", "report_get", "draft_get", "plan_get"}
var ExecutionTools = []string{"module_propose", "summary_propose", "validation_request", "run_request"}
var WriteTools = slices.Concat([]string{"draft_create", "plan_propose"}, ExecutionTools)

func Executes(tool string) bool { return tool == "validation_request" || tool == "run_request" }

func ValidTools(tools []string) bool {
	return validSet(tools, slices.Concat(ReadTools, WriteTools), "workspace_list")
}

func ValidFields(fields []string) bool {
	return validSet(fields, []string{"workspaceId", "name", "purpose", "roles", "approvedScope", "settingsRevision",
		"testId", "description", "tags", "versionId", "version", "moduleTestId", "moduleVersionId", "moduleKind", "signature", "preconditions", "postconditions",
		"runId", "status", "createdAt", "startedAt", "finishedAt", "reportAvailable", "result", "stages", "errorCategory", "reportUrl", "editingSessionId", "revision", "contextRevision", "planRevision", "planId", "reviewUrl", "nextAction", "assignmentId", "candidateId", "validationRunId", "summaryRunId", "expiresAt", "stageId", "bundleHash"}, "workspaceId", "name")
}

func validSet(values, allowed []string, required ...string) bool {
	seen := map[string]bool{}
	for _, v := range values {
		if seen[v] || !slices.Contains(allowed, v) {
			return false
		}
		seen[v] = true
	}
	for _, v := range required {
		if !seen[v] {
			return false
		}
	}
	return true
}
