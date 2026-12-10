package workspace

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/whippet/whippet/services/server/internal/core"
)

var ErrWorkspaceSetupIncomplete = errors.New("workspace_setup_incomplete")

type TestScope string

const (
	TestScopeUnknown       TestScope = "unknown"
	TestScopeGuest         TestScope = "guest"
	TestScopeAuthenticated TestScope = "authenticated"
	TestScopeBoth          TestScope = "both"
)

func (s *TestScope) UnmarshalJSON(data []byte) error {
	var value string
	if json.Unmarshal(data, &value) != nil {
		return ConfigError()
	}
	switch TestScope(value) {
	case TestScopeUnknown, TestScopeGuest, TestScopeAuthenticated, TestScopeBoth:
		*s = TestScope(value)
		return nil
	default:
		return ConfigError()
	}
}

type TestAccount struct {
	AccountID *string     `json:"accountId"`
	Name      string      `json:"name"`
	Role      string      `json:"role"`
	Purpose   string      `json:"purpose"`
	Sites     []SiteLogin `json:"sites"`
}

type SiteLogin struct {
	TargetOrigin string         `json:"targetOrigin"`
	LoginMethod  *string        `json:"loginMethod"`
	EntryURL     *string        `json:"entryUrl"`
	Form         *FormSelectors `json:"form"`
	Success      *SuccessCheck  `json:"success"`
}

type FormSelectors struct {
	UsernameSelector      string  `json:"usernameSelector"`
	PasswordSelector      string  `json:"passwordSelector"`
	SubmitSelector        string  `json:"submitSelector"`
	LoginRejectedSelector *string `json:"loginRejectedSelector,omitempty"`
	MFASelector           *string `json:"mfaSelector,omitempty"`
}

type SuccessCheck struct {
	URL             string `json:"url"`
	VisibleSelector string `json:"visibleSelector"`
}

type SiteReadiness struct {
	TargetOrigin string                    `json:"targetOrigin"`
	TestScope    TestScope                 `json:"testScope"`
	Ready        bool                      `json:"ready"`
	Reason       *string                   `json:"reason"`
	Accounts     []SiteAccountVerification `json:"accounts"`
}

type SiteAccountVerification struct {
	AccountID  string     `json:"accountId"`
	State      string     `json:"state"`
	Reason     *string    `json:"reason"`
	RunID      *string    `json:"runId"`
	VerifiedAt *time.Time `json:"verifiedAt"`
}

type AccountCredentialStatus struct {
	AccountID     string `json:"accountId"`
	Configured    bool   `json:"configured"`
	SecretVersion *int   `json:"secretVersion"`
}

type WorkspaceInterviewProposal struct {
	Content       WorkspaceConfig `json:"content"`
	SiteReadiness []SiteReadiness `json:"siteReadiness"`
}

// The configuration within a WorkspaceContext has the original v8 shape.
func ScopeConfig(c *WorkspaceConfig) *WorkspaceConfig {
	if c == nil {
		return nil
	}
	scope := *c
	scope.TestAccounts = nil
	scope.Targets = slices.Clone(c.Targets)
	for i := range scope.Targets {
		scope.Targets[i].TestScope = ""
	}
	return &scope
}

func validLoginSelector(value string) bool {
	if strings.TrimSpace(value) == "" || !utf8.ValidString(value) || strings.ContainsRune(value, '\x00') {
		return false
	}
	// The Worker enforces the limit in UTF-16 code units.
	length := 0
	for _, r := range value {
		length += utf16.RuneLen(r)
		if length > 1000 {
			return false
		}
	}
	return true
}

func normalizeWorkspaceTestAccounts(c *WorkspaceConfig, targets map[string]bool) error {
	if len(c.TestAccounts) > 10 {
		return ConfigError()
	}
	loginDependencies := make(map[string]bool)
	for _, d := range c.Dependencies {
		if d.Purpose == "login" {
			loginDependencies[d.Origin] = true
		}
	}
	seenAccounts := make(map[string]bool)
	for i := range c.TestAccounts {
		account := &c.TestAccounts[i]
		account.Name = strings.TrimSpace(account.Name)
		account.Role = strings.TrimSpace(account.Role)
		if !configName(account.Name) || !configName(account.Role) || !ConfigText(account.Purpose, 8192) || len(account.Sites) > len(targets) {
			return ConfigError()
		}
		if account.AccountID != nil {
			id := strings.ToLower(*account.AccountID)
			if !core.ValidID(id) || seenAccounts[id] {
				return ConfigError()
			}
			seenAccounts[id] = true
			account.AccountID = &id
		}
		seenSites := make(map[string]bool)
		for j := range account.Sites {
			site := &account.Sites[j]
			origin, err := NormalizeOrigin(site.TargetOrigin)
			if err != nil || !targets[origin] || seenSites[origin] {
				return ConfigError()
			}
			site.TargetOrigin = origin
			seenSites[origin] = true
			if err := validateSiteLogin(*site, loginDependencies); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateSiteLogin(site SiteLogin, loginDependencies map[string]bool) error {
	if site.LoginMethod != nil {
		switch *site.LoginMethod {
		case "form", "sso", "mfa", "other":
		default:
			return ConfigError()
		}
	}
	if site.EntryURL != nil {
		origin, err := URLOrigin(*site.EntryURL)
		if err != nil || origin != site.TargetOrigin && !loginDependencies[origin] {
			return ConfigError()
		}
	}
	if form := site.Form; form != nil {
		if !validLoginSelector(form.UsernameSelector) || !validLoginSelector(form.PasswordSelector) || !validLoginSelector(form.SubmitSelector) ||
			form.LoginRejectedSelector != nil && !validLoginSelector(*form.LoginRejectedSelector) || form.MFASelector != nil && !validLoginSelector(*form.MFASelector) {
			return ConfigError()
		}
	}
	if success := site.Success; success != nil {
		origin, err := URLOrigin(success.URL)
		if err != nil || origin != site.TargetOrigin || !validLoginSelector(success.VisibleSelector) {
			return ConfigError()
		}
	}
	return nil
}

// Match the author validator's whitelist from the same frozen input.
func AssignTestAccounts(c *WorkspaceConfig, previous *WorkspaceInterviewProposal) error {
	known := make(map[string]bool)
	if previous != nil {
		for _, account := range previous.Content.TestAccounts {
			known[strings.ToLower(core.StringValue(account.AccountID))] = true
		}
	}
	for i := range c.TestAccounts {
		account := &c.TestAccounts[i]
		if account.AccountID == nil {
			account.AccountID = core.StringPointer(core.NewID())
		} else if !known[*account.AccountID] {
			return ConfigError()
		}
	}
	return nil
}

func pendingSiteAccountReason(site SiteLogin, scopeConfirmed bool) string {
	if site.LoginMethod != nil && *site.LoginMethod != "form" {
		return "unsupported_login_method"
	}
	if site.LoginMethod == nil || site.EntryURL == nil || site.Form == nil || site.Success == nil {
		return "login_setup_required"
	}
	if !scopeConfirmed {
		return "scope_confirmation_required"
	}
	return "credentials_required"
}

func SiteReadinessForConfig(config *WorkspaceConfig, scopeConfirmed bool) []SiteReadiness {
	readiness := []SiteReadiness{}
	if config == nil {
		return readiness
	}
	accountsBySite := make(map[string][]SiteAccountVerification)
	for _, account := range config.TestAccounts {
		for _, site := range account.Sites {
			accountsBySite[site.TargetOrigin] = append(accountsBySite[site.TargetOrigin], SiteAccountVerification{
				AccountID: core.StringValue(account.AccountID), State: "pending", Reason: core.StringPointer(pendingSiteAccountReason(site, scopeConfirmed)),
			})
		}
	}
	for _, target := range config.Targets {
		site := SiteReadiness{TargetOrigin: target.Origin, TestScope: target.TestScope, Accounts: accountsBySite[target.Origin]}
		if site.Accounts == nil {
			site.Accounts = []SiteAccountVerification{}
		}
		switch site.TestScope {
		case TestScopeGuest:
			site.Ready = true
		case TestScopeAuthenticated, TestScopeBoth:
			site.Reason = core.StringPointer("login_verification_required")
		default:
			site.TestScope = TestScopeUnknown
			site.Reason = core.StringPointer("scope_choice_required")
		}
		readiness = append(readiness, site)
	}
	return readiness
}

// Unlike encoding/json's struct matching, these checks require exact keys and
// check exact names and distinguish missing fields from JSON null.
func JSONFields(data []byte, allowed ...string) (map[string]json.RawMessage, bool) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil || fields == nil {
		return nil, false
	}
	for key := range fields {
		if !slices.Contains(allowed, key) {
			return nil, false
		}
	}
	return fields, true
}

func ValidProposalFields(data []byte) bool {
	fields, ok := JSONFields(data, "name", "purpose", "backgroundSummary", "targets", "dependencies", "excludedOrigins", "exclusions",
		"loginRoles", "testAccounts", "defaultTestUrl", "timeoutMs")
	if !ok {
		return false
	}
	if raw, exists := fields["targets"]; exists {
		var targets []json.RawMessage
		if json.Unmarshal(raw, &targets) != nil || targets == nil {
			return false
		}
		for _, target := range targets {
			if fields, ok := JSONFields(target, "name", "purpose", "origin", "testScope"); !ok || fields["testScope"] == nil {
				return false
			}
		}
	} else {
		return false
	}
	raw, exists := fields["testAccounts"]
	if !exists {
		return false
	}
	var accounts []json.RawMessage
	if json.Unmarshal(raw, &accounts) != nil || accounts == nil || len(accounts) > 10 {
		return false
	}
	for _, account := range accounts {
		fields, ok := JSONFields(account, "accountId", "name", "role", "purpose", "sites")
		if !ok || len(fields) != 5 || bytes.Equal(fields["purpose"], []byte("null")) {
			return false
		}
		var sites []json.RawMessage
		if json.Unmarshal(fields["sites"], &sites) != nil || sites == nil || len(sites) > 20 {
			return false
		}
		for _, site := range sites {
			if !validSiteLoginFields(site) {
				return false
			}
		}
	}
	return true
}

func validSiteLoginFields(data []byte) bool {
	fields, ok := JSONFields(data, "targetOrigin", "loginMethod", "entryUrl", "form", "success")
	if !ok || len(fields) != 5 {
		return false
	}
	if form := fields["form"]; !bytes.Equal(form, []byte("null")) {
		selectors, ok := JSONFields(form, "usernameSelector", "passwordSelector", "submitSelector", "loginRejectedSelector", "mfaSelector")
		if !ok || bytes.Equal(selectors["loginRejectedSelector"], []byte("null")) || bytes.Equal(selectors["mfaSelector"], []byte("null")) {
			return false
		}
	}
	return bytes.Equal(fields["success"], []byte("null")) || core.RequiredJSONFields(fields["success"], "url", "visibleSelector")
}
