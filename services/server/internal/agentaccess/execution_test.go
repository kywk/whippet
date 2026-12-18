package agentaccess

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"
)

func TestValidateRelativePath(t *testing.T) {
	for _, ok := range []string{"", "shop", "a/b/c", "a b/中文", "a..b/c"} {
		if err := ValidateRelativePath(ok); err != nil {
			t.Errorf("%q should be allowed: %v", ok, err)
		}
	}
	for _, bad := range []string{"/etc", "../x", "a/../b", "a/..", "./a", "a//b", "a/", "C:\\x", "a\\b", "~/x", "a\x00b", "a:b"} {
		if err := ValidateRelativePath(bad); err == nil {
			t.Errorf("%q must be rejected", bad)
		}
	}
}

func TestDirectoryAndInputValidation(t *testing.T) {
	base := func() ExecutionPolicyInput {
		return ExecutionPolicyInput{Directory: Directory{Mode: "existing", RootID: "qa", RelativePath: "shop", Access: "read"}, Origins: []string{"https://Shop.Example.test"},
			Stages: []Stage{"script_trial", "explore"}}
	}
	in := base()
	if err := in.normalize(); err != nil || in.Origins[0] != "https://shop.example.test" || in.Stages[0] != "explore" {
		t.Fatalf("normalize: %+v %v", in, err)
	}
	bad := map[string]func(*ExecutionPolicyInput){
		"traversal":       func(i *ExecutionPolicyInput) { i.Directory.RelativePath = "../etc" },
		"absolute":        func(i *ExecutionPolicyInput) { i.Directory.RelativePath = "/etc" },
		"no root":         func(i *ExecutionPolicyInput) { i.Directory.RootID = "" },
		"bad root":        func(i *ExecutionPolicyInput) { i.Directory.RootID = "../x" },
		"bad access":      func(i *ExecutionPolicyInput) { i.Directory.Access = "write" },
		"isolated ro":     func(i *ExecutionPolicyInput) { i.Directory = Directory{Mode: "isolated", Access: "read"} },
		"isolated root":   func(i *ExecutionPolicyInput) { i.Directory = Directory{Mode: "isolated", RootID: "qa", Access: "read_write"} },
		"origin path":     func(i *ExecutionPolicyInput) { i.Origins = []string{"https://a.test/x"} },
		"origin scheme":   func(i *ExecutionPolicyInput) { i.Origins = []string{"file:///etc"} },
		"origin userinfo": func(i *ExecutionPolicyInput) { i.Origins = []string{"https://u:p@a.test"} },
		"no stages":       func(i *ExecutionPolicyInput) { i.Stages = nil },
		"unknown stage":   func(i *ExecutionPolicyInput) { i.Stages = []Stage{"deploy"} },
		"check off-list":  func(i *ExecutionPolicyInput) { i.SiteChecks = []SiteCheck{{Origin: "https://other.test"}} },
		"check abs url":   func(i *ExecutionPolicyInput) { i.SiteChecks = []SiteCheck{{Origin: "https://shop.example.test", Path: "//evil.test/x"}} },
		"account off-list": func(i *ExecutionPolicyInput) {
			i.Accounts = []ExecAccount{{AccountID: "u", Origin: "https://other.test", CredentialMode: "managed"}}
		},
		"account mode": func(i *ExecutionPolicyInput) {
			i.Accounts = []ExecAccount{{AccountID: "u", Origin: "https://shop.example.test", CredentialMode: "plain"}}
		},
		"forged disclosure": func(i *ExecutionPolicyInput) {
			i.Accounts = []ExecAccount{{AccountID: "u", Origin: "https://shop.example.test", CredentialMode: "agent_direct", Disclosure: &Disclosure{ApprovedBy: "me"}}}
		},
	}
	for name, mut := range bad {
		in := base()
		mut(&in)
		if err := in.normalize(); err == nil {
			t.Errorf("%s must be rejected", name)
		}
	}
}

// goodResult is a fully passing report for the policy below.
func probePolicy(access string) ExecutionPolicy {
	return ExecutionPolicy{Directory: Directory{Mode: "existing", RootID: "qa", RelativePath: "shop", Access: access},
		Origins: []string{"https://shop.example.test", "https://login.example.test"},
		SiteChecks: []SiteCheck{{Origin: "https://shop.example.test", Marker: "Shop"}}}
}

func goodResult(access string) ProbeResult {
	var r ProbeResult
	r.Browser.Name, r.Browser.Version, r.Browser.Launched, r.Browser.Closed = "chromium", "140.0", true, true
	r.Directory.RootRegistered, r.Directory.Exists, r.Directory.Readable = true, true, true
	if access == "read_write" {
		r.Directory.WriteAttempted, r.Directory.Writable, r.Directory.Cleaned = true, true, true
	}
	r.Sites = []ProbeSiteResult{
		{Origin: "https://shop.example.test", FinalOrigin: "https://shop.example.test", Status: 200, MarkerChecked: true, MarkerFound: true},
		{Origin: "https://login.example.test", FinalOrigin: "https://login.example.test", Status: 200},
	}
	return r
}

func failedChecks(items []ProbeItem) map[string]string {
	m := map[string]string{}
	for _, i := range items {
		if i.Status != "ok" {
			m[i.Check+":"+i.Target] = i.Reason
		}
	}
	return m
}

func TestEvaluateProbePositive(t *testing.T) {
	for _, access := range []string{"read", "read_write"} {
		if items := EvaluateProbe(probePolicy(access), goodResult(access)); !itemsPassed(items) {
			t.Errorf("%s should pass: %+v", access, items)
		}
	}
	iso := probePolicy("read_write")
	iso.Directory = Directory{Mode: "isolated", Access: "read_write"}
	if items := EvaluateProbe(iso, goodResult("read_write")); !itemsPassed(items) {
		t.Errorf("isolated should pass: %+v", items)
	}
}

func TestEvaluateProbeRefusals(t *testing.T) {
	cases := map[string]struct {
		access string
		mut    func(*ProbeResult)
		want   string
	}{
		"wrong root (not registered)": {"read", func(r *ProbeResult) { r.Directory.RootRegistered = false }, "directory_root:qa"},
		"traversal / link escape":     {"read", func(r *ProbeResult) { r.Directory.Escaped = true }, "directory_scope:qa"},
		"read-only was written":       {"read", func(r *ProbeResult) { r.Directory.WriteAttempted, r.Directory.Writable = true, true }, "directory_write:read"},
		"read-write not writable":     {"read_write", func(r *ProbeResult) { r.Directory.Writable = false }, "directory_write:read_write"},
		"test file left behind":       {"read_write", func(r *ProbeResult) { r.Directory.Cleaned = false }, "directory_clean:read_write"},
		"browser missing":             {"read", func(r *ProbeResult) { r.Browser.Launched = false; r.Browser.Reason = "chromium_not_installed" }, "browser:chromium"},
		"browser not chromium":        {"read", func(r *ProbeResult) { r.Browser.Name = "firefox" }, "browser:chromium"},
		"browser left running":        {"read", func(r *ProbeResult) { r.Browser.Closed = false }, "browser_closed:chromium"},
		"redirect out of origin":      {"read", func(r *ProbeResult) { r.Sites[0].FinalOrigin = "https://idp.evil.test"; r.Sites[0].RedirectedOut = true }, "site:https://shop.example.test"},
		"final origin differs":        {"read", func(r *ProbeResult) { r.Sites[1].FinalOrigin = "https://login.example.test:8443" }, "site:https://login.example.test"},
		"marker missing":              {"read", func(r *ProbeResult) { r.Sites[0].MarkerFound = false }, "site:https://shop.example.test"},
		"marker never checked":        {"read", func(r *ProbeResult) { r.Sites[0].MarkerChecked = false }, "site:https://shop.example.test"},
		"server error page":           {"read", func(r *ProbeResult) { r.Sites[1].Status = 503 }, "site:https://login.example.test"},
		"site skipped":                {"read", func(r *ProbeResult) { r.Sites = r.Sites[:1] }, "site:https://login.example.test"},
		"unapproved origin visited":   {"read", func(r *ProbeResult) { r.Sites = append(r.Sites, ProbeSiteResult{Origin: "https://x.test", FinalOrigin: "https://x.test", Status: 200}) }, "site:https://x.test"},
	}
	for name, c := range cases {
		r := goodResult(c.access)
		c.mut(&r)
		items := EvaluateProbe(probePolicy(c.access), r)
		if itemsPassed(items) {
			t.Errorf("%s: must fail", name)
			continue
		}
		if _, ok := failedChecks(items)[c.want]; !ok {
			t.Errorf("%s: expected failure %s, got %v", name, c.want, failedChecks(items))
		}
	}
}

// The sample was produced by the TypeScript Bridge against a real Chromium
// (runtimes/agent-bridge probe tests); the Go side must accept it strictly.
func TestBridgeProbeSampleDecodesAndPasses(t *testing.T) {
	raw, err := os.ReadFile("../../../../contracts/samples/agent-bridge/probe-result.request.json")
	if err != nil {
		t.Fatal(err)
	}
	var res ProbeResult
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&res); err != nil {
		t.Fatalf("strict decode: %v", err)
	}
	pol := ExecutionPolicy{Directory: Directory{Mode: "existing", RootID: "qa", RelativePath: "shop", Access: "read"}, Origins: []string{"https://shop.example.test"},
		SiteChecks: []SiteCheck{{Origin: "https://shop.example.test", Marker: "Whippet Shop"}}}
	if items := EvaluateProbe(pol, res); !itemsPassed(items) {
		t.Fatalf("sample must pass: %+v", items)
	}
	rw := pol
	rw.Directory.Access = "read_write" // the same facts do not prove a writable directory
	if itemsPassed(EvaluateProbe(rw, res)) {
		t.Fatal("read facts must not satisfy a read_write policy")
	}
	var ch ProbeChallenge
	craw, _ := os.ReadFile("../../../../contracts/samples/agent-bridge/probe-challenge.json")
	d = json.NewDecoder(bytes.NewReader(craw))
	d.DisallowUnknownFields()
	if err := d.Decode(&ch); err != nil || ch.Sites[0].Marker == "" {
		t.Fatalf("challenge sample: %+v %v", ch, err)
	}
}
