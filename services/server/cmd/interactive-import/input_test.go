package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/identity"
)

const exampleMapping = `{"issuer":"https://id.example.org","tenant":"example","subject":"reader","userId":"qa","enabled":true,"expectedRevision":0}`

func TestReadBatch(t *testing.T) {
	raw := `{"identities":[` + exampleMapping + `],"policies":[]}`
	b, err := readBatch(strings.NewReader(raw))
	if err != nil || len(b.Identities) != 1 || b.Identities[0].UserID != "qa" {
		t.Fatalf("invalid batch: %v", err)
	}
	for name, s := range map[string]string{
		"empty":     `{"identities":[],"policies":[]}`,
		"unknown":   strings.Replace(raw, `"issuer"`, `"email":"reader","issuer"`, 1),
		"duplicate": strings.Replace(raw, `"enabled"`, `"enabled":false,"enabled"`, 1),
		"case":      strings.Replace(raw, "userId", "UserID", 1),
		"null":      strings.Replace(raw, "true", "null", 1),
		"missing":   strings.Replace(raw, `,"expectedRevision":0`, "", 1),
		"negative":  strings.Replace(raw, ":0", ":-1", 1),
		"remap":     strings.Replace(raw, exampleMapping, exampleMapping+","+strings.Replace(exampleMapping, "qa", "other", 1), 1),
		"trailing":  raw + "{}",
		"limit":     raw + strings.Repeat(" ", 16<<10),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := readBatch(strings.NewReader(s)); err == nil {
				t.Fatal("accepted invalid batch")
			}
		})
	}
}

func TestInvalidCommandDoesNotEchoInput(t *testing.T) {
	for _, args := range [][]string{nil, {"--actor", "operator", "--unknown=private"}, {"--actor", "operator", "private"}, {"--actor", "operator"}} {
		var out bytes.Buffer
		if code := run(args, "private", strings.NewReader("private"), &out); code != 2 || strings.Contains(out.String(), "private") {
			t.Fatalf("exit %d, output %q", code, out.String())
		}
	}
}

const examplePolicy = `{"workspaceId":"aaaaaaaa-0000-4000-8000-000000000001","profileId":"enterprise","enabled":true,"tools":["workspace_list"],"allowedFields":["workspaceId","name"],"budget":{},"expectedRevision":0}`
const exampleBatch = `{"identities":[` + exampleMapping + `],"policies":[` + examplePolicy + `]}`

func TestPolicyAndProfiles(t *testing.T) {
	b, err := readBatch(strings.NewReader(exampleBatch))
	if err != nil {
		t.Fatal(err)
	}
	profile := identity.Profile{ID: "enterprise", Issuer: "https://id.example.org", Tenant: "example", Tools: []string{"workspace_list"}}
	if err := b.checkProfiles([]identity.Profile{profile}); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*identity.Profile){
		func(p *identity.Profile) { p.Tenant = "foreign" },
		func(p *identity.Profile) { p.Issuer = "https://foreign.example.org" },
		func(p *identity.Profile) { p.ID = "other" },
		func(p *identity.Profile) { p.Tools = nil },
	} {
		p := profile
		change(&p)
		if b.checkProfiles([]identity.Profile{p}) == nil {
			t.Fatal("accepted mismatched profile")
		}
	}
	for _, pair := range [][2]string{
		{"workspace_list", "run_request"}, {"name", "credentials"}, {"{}", `{"unknown":1}`}, {"aaaaaaaa", "wrong"},
		{examplePolicy, examplePolicy + "," + strings.Replace(examplePolicy, "aaaaaaaa", "AAAAAAAA", 1)},
	} {
		if _, err := readBatch(strings.NewReader(strings.Replace(exampleBatch, pair[0], pair[1], 1))); err == nil {
			t.Errorf("accepted %s", pair[1])
		}
	}
}

func TestReadPolicySubset(t *testing.T) {
	raw := strings.NewReplacer(`"workspace_list"`, `"workspace_list","report_get"`, `"name"`, `"name","result","stages"`).Replace(exampleBatch)
	b, err := readBatch(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	profile := identity.Profile{ID: "enterprise", Issuer: "https://id.example.org", Tenant: "example", Tools: []string{"workspace_list"}}
	if b.checkProfiles([]identity.Profile{profile}) == nil {
		t.Fatal("policy widened profile")
	}
	profile.Tools = identity.ReadTools
	if err = b.checkProfiles([]identity.Profile{profile}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{strings.Replace(raw, "report_get", "workspace_list", 1), strings.Replace(raw, "stages", "result", 1), strings.Replace(raw, "result", "error", 1)} {
		if _, err = readBatch(strings.NewReader(bad)); err == nil {
			t.Fatal("invalid read policy")
		}
	}
}

func TestProposalPolicyRequiresProfile(t *testing.T) {
	raw := strings.NewReplacer(`"workspace_list"`, `"workspace_list","draft_get","plan_get","draft_create","plan_propose"`, `"name"`, `"name","testId","editingSessionId","revision","contextRevision","planRevision","planId","status","stages","reviewUrl","nextAction"`).Replace(exampleBatch)
	b, err := readBatch(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	profile := identity.Profile{ID: "enterprise", Issuer: "https://id.example.org", Tenant: "example", Tools: identity.ReadTools}
	if b.checkProfiles([]identity.Profile{profile}) == nil {
		t.Fatal("write enabled on read profile")
	}
	profile.Tools = b.Policies[0].Tools
	if err = b.checkProfiles([]identity.Profile{profile}); err != nil {
		t.Fatal(err)
	}
}
