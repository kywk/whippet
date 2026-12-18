package agentaccess

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/lib/pq"

	"github.com/whippet/whippet/services/server/internal/core"
)

// Execution policy: what one Bridge instance may touch in one workspace. Only
// administrators write it (never the Agent); the Bridge re-checks the real
// directory and every origin when it opens them.

type Directory struct {
	Mode         string `json:"mode"` // existing | isolated
	RootID       string `json:"rootId,omitempty"`
	RelativePath string `json:"relativePath,omitempty"`
	Access       string `json:"access"` // read | read_write
}

// SiteCheck is the side-effect-free page opened per approved origin.
type SiteCheck struct {
	Origin string `json:"origin"`
	Path   string `json:"path,omitempty"`   // default "/"
	Marker string `json:"marker,omitempty"` // text the page must contain
}

type Disclosure struct {
	ApprovedBy      string    `json:"approvedBy"`
	EnvironmentHash string    `json:"environmentHash"`
	ApprovedAt      time.Time `json:"approvedAt"`
}

type ExecAccount struct {
	AccountID      string      `json:"accountId"`
	Origin         string      `json:"origin"`
	CredentialMode string      `json:"credentialMode"` // managed | agent_tool | agent_direct
	Disclosure     *Disclosure `json:"disclosure,omitempty"`
}

type ExecutionPolicy struct {
	ID                    string        `json:"id,omitempty"`
	WorkspaceID           string        `json:"workspaceId"`
	InstanceID            string        `json:"instanceId"`
	Revision              int64         `json:"revision"`
	ScopeRevision         int64         `json:"scopeRevision"`
	AccountRevision       int64         `json:"accountRevision"`
	Directory             Directory     `json:"directory"`
	Origins               []string      `json:"origins"`
	SiteChecks            []SiteCheck   `json:"siteChecks"`
	Stages                []Stage       `json:"stages"`
	Accounts              []ExecAccount `json:"accounts"`
	RequireManagedRecheck bool          `json:"requireManagedRecheck"`
	EnvironmentHash       string        `json:"environmentHash,omitempty"`
	UpdatedBy             string        `json:"updatedBy,omitempty"`
	UpdatedAt             time.Time     `json:"updatedAt,omitempty"`
}

type ExecutionPolicyInput struct {
	ExpectedRevision      int64
	Directory             Directory
	Origins               []string
	SiteChecks            []SiteCheck
	Stages                []Stage
	Accounts              []ExecAccount
	RequireManagedRecheck bool
	// ConfirmDirectDisclosure must be true when any account uses agent_direct.
	ConfirmDirectDisclosure bool
}

var rootIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// ValidateRelativePath rejects absolute paths, upward traversal, dot
// segments, backslashes, drive letters and control characters. Links that leave
// the root cannot be seen here; the Bridge checks the resolved path on open.
func ValidateRelativePath(p string) error {
	if p == "" {
		return nil
	}
	if len(p) > 256 || strings.HasPrefix(p, "/") || strings.ContainsAny(p, `\:`) || strings.HasPrefix(p, "~") {
		return errInvalid("relativePath must be a relative path inside the root")
	}
	for _, r := range p {
		if unicode.IsControl(r) {
			return errInvalid("relativePath has control characters")
		}
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return errInvalid("relativePath must not contain empty, '.' or '..' segments")
		}
	}
	return nil
}

func validateDirectory(d Directory) error {
	switch d.Access {
	case "read", "read_write":
	default:
		return errInvalid("directory.access must be read or read_write")
	}
	switch d.Mode {
	case "existing":
		if !rootIDPattern.MatchString(d.RootID) {
			return errInvalid("directory.rootId must be a registered root id")
		}
		return ValidateRelativePath(d.RelativePath)
	case "isolated":
		if d.RootID != "" || d.RelativePath != "" || d.Access != "read_write" {
			return errInvalid("isolated directory is a per-attempt temp dir: read_write, no rootId or relativePath")
		}
		return nil
	}
	return errInvalid("directory.mode must be existing or isolated")
}

// NormalizeOrigin returns scheme://host[:port] in lower case or an error.
func NormalizeOrigin(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(raw, " \t\r\n") {
		return "", errInvalid("origin %q must be scheme://host[:port]", raw)
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host), nil
}

func validSitePath(p string) bool {
	if p == "" {
		return true
	}
	if len(p) > 256 || !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.ContainsAny(p, "\\\r\n\t ") {
		return false
	}
	u, err := url.Parse(p)
	return err == nil && u.Scheme == "" && u.Host == "" && u.RawQuery == "" && u.Fragment == ""
}

func (in *ExecutionPolicyInput) normalize() error {
	if err := validateDirectory(in.Directory); err != nil {
		return err
	}
	if len(in.Origins) > 32 {
		return errInvalid("at most 32 origins")
	}
	set := map[string]bool{}
	origins := []string{}
	for _, o := range in.Origins {
		n, err := NormalizeOrigin(o)
		if err != nil {
			return err
		}
		if !set[n] {
			set[n] = true
			origins = append(origins, n)
		}
	}
	sort.Strings(origins)
	in.Origins = origins
	seen := map[string]bool{}
	checks := []SiteCheck{}
	for _, c := range in.SiteChecks {
		n, err := NormalizeOrigin(c.Origin)
		if err != nil || !set[n] {
			return errInvalid("siteChecks origin must be one of the approved origins")
		}
		if seen[n] || !validSitePath(c.Path) || len(c.Marker) > 128 || strings.ContainsAny(c.Marker, "\r\n") {
			return errInvalid("siteChecks entry invalid or duplicated")
		}
		seen[n] = true
		checks = append(checks, SiteCheck{Origin: n, Path: c.Path, Marker: c.Marker})
	}
	sort.Slice(checks, func(i, j int) bool { return checks[i].Origin < checks[j].Origin })
	in.SiteChecks = checks
	if len(in.Stages) == 0 {
		return errInvalid("stages must name at least one stage; missing stages are not delegated")
	}
	stSet := map[Stage]bool{}
	for _, st := range in.Stages {
		if !st.Valid() {
			return errInvalid("unknown stage %q", st)
		}
		stSet[st] = true
	}
	stages := []Stage{}
	for _, st := range Stages {
		if stSet[st] {
			stages = append(stages, st)
		}
	}
	in.Stages = stages
	if len(in.Accounts) > 32 {
		return errInvalid("at most 32 accounts")
	}
	accts := []ExecAccount{}
	keys := map[string]bool{}
	for _, a := range in.Accounts {
		n, err := NormalizeOrigin(a.Origin)
		if err != nil || !set[n] || a.AccountID == "" || len(a.AccountID) > 64 || a.Disclosure != nil {
			return errInvalid("account needs an accountId and an approved origin")
		}
		switch a.CredentialMode {
		case "managed", "agent_tool", "agent_direct":
		default:
			return errInvalid("credentialMode must be managed, agent_tool or agent_direct")
		}
		k := a.AccountID + "|" + n
		if keys[k] {
			return errInvalid("duplicate account")
		}
		keys[k] = true
		accts = append(accts, ExecAccount{AccountID: a.AccountID, Origin: n, CredentialMode: a.CredentialMode})
	}
	in.Accounts = accts
	return nil
}

func canon(v any) string { b, _ := json.Marshal(v); return string(b) }

func (p ExecutionPolicy) loginOrigins() map[string]bool {
	m := map[string]bool{}
	for _, a := range p.Accounts {
		m[a.Origin] = true
	}
	return m
}

const policyCols = `id,workspace_id,instance_id,revision,scope_revision,account_revision,directory,origins,site_checks,stages,accounts,require_managed_recheck,COALESCE(environment_hash,''),COALESCE(updated_by,''),updated_at`

func scanPolicy(row interface{ Scan(...any) error }) (ExecutionPolicy, error) {
	var p ExecutionPolicy
	var dir, checks, accts []byte
	var origins, stages []string
	if err := row.Scan(&p.ID, &p.WorkspaceID, &p.InstanceID, &p.Revision, &p.ScopeRevision, &p.AccountRevision, &dir, pq.Array(&origins), &checks, pq.Array(&stages), &accts,
		&p.RequireManagedRecheck, &p.EnvironmentHash, &p.UpdatedBy, &p.UpdatedAt); err != nil {
		return p, err
	}
	_ = json.Unmarshal(dir, &p.Directory)
	_ = json.Unmarshal(checks, &p.SiteChecks)
	_ = json.Unmarshal(accts, &p.Accounts)
	p.Origins = nonNilS(origins)
	if p.SiteChecks == nil {
		p.SiteChecks = []SiteCheck{}
	}
	if p.Accounts == nil {
		p.Accounts = []ExecAccount{}
	}
	p.Stages = []Stage{}
	for _, s := range stages {
		p.Stages = append(p.Stages, Stage(s))
	}
	return p, nil
}

func nonNilS(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// GetExecutionPolicy returns not_found when no policy exists yet.
func (s *Service) GetExecutionPolicy(ctx context.Context, workspaceID, instanceID string) (ExecutionPolicy, error) {
	if !core.ValidID(workspaceID) || !core.ValidID(instanceID) {
		return ExecutionPolicy{}, errNotFound("instance")
	}
	p, err := scanPolicy(s.db.QueryRowContext(ctx, `SELECT `+policyCols+` FROM execution_policies WHERE workspace_id=$1 AND instance_id=$2`, workspaceID, instanceID))
	if errors.Is(err, sql.ErrNoRows) {
		return ExecutionPolicy{}, errNotFound("execution policy")
	}
	return p, err
}

// InstanceInWorkspace confirms the instance is live and paired for the workspace.
func (s *Service) InstanceInWorkspace(ctx context.Context, workspaceID, instanceID string) error {
	return instanceInWorkspace(ctx, s.db, workspaceID, instanceID)
}

func instanceInWorkspace(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, workspaceID, instanceID string) error {
	if !core.ValidID(workspaceID) || !core.ValidID(instanceID) {
		return errNotFound("instance")
	}
	var ok bool
	if err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM agent_instances WHERE id=$1 AND revoked_at IS NULL AND $2::uuid = ANY(workspace_ids))`, instanceID, workspaceID).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return errNotFound("instance")
	}
	return nil
}

// PutExecutionPolicy writes the policy guarded by expectedRevision (0 = first
// write). Changing directory, origins or site checks bumps scopeRevision, which
// voids earlier probe results and pending challenges.
func (s *Service) PutExecutionPolicy(ctx context.Context, actor Actor, workspaceID, instanceID string, in ExecutionPolicyInput) (ExecutionPolicy, error) {
	if !actor.WorkspaceAdmin && !actor.siteAdmin() {
		return ExecutionPolicy{}, errForbidden("execution policy needs workspace management rights")
	}
	if err := in.normalize(); err != nil {
		return ExecutionPolicy{}, err
	}
	var out ExecutionPolicy
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var envHash sql.NullString
		if !core.ValidID(workspaceID) || !core.ValidID(instanceID) {
			return errNotFound("instance")
		}
		err := tx.QueryRowContext(ctx, `SELECT environment_hash FROM agent_instances WHERE id=$1 AND revoked_at IS NULL AND $2::uuid = ANY(workspace_ids) FOR UPDATE`, instanceID, workspaceID).Scan(&envHash)
		if errors.Is(err, sql.ErrNoRows) {
			return errNotFound("instance")
		}
		if err != nil {
			return err
		}
		cur, err := scanPolicy(tx.QueryRowContext(ctx, `SELECT `+policyCols+` FROM execution_policies WHERE workspace_id=$1 AND instance_id=$2 FOR UPDATE`, workspaceID, instanceID))
		exists := err == nil
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if (exists && cur.Revision != in.ExpectedRevision) || (!exists && in.ExpectedRevision != 0) {
			return errRevision("execution policy revision is %d", cur.Revision)
		}
		// agent_direct needs an explicit, recorded disclosure approval.
		now := time.Now().UTC()
		for i := range in.Accounts {
			a := &in.Accounts[i]
			if a.CredentialMode != "agent_direct" {
				continue
			}
			var prior *Disclosure
			for _, c := range cur.Accounts {
				if c.AccountID == a.AccountID && c.Origin == a.Origin && c.CredentialMode == "agent_direct" {
					prior = c.Disclosure
				}
			}
			switch {
			case in.ConfirmDirectDisclosure:
				a.Disclosure = &Disclosure{ApprovedBy: actor.ID, EnvironmentHash: envHash.String, ApprovedAt: now}
			case prior != nil:
				a.Disclosure = prior
			default:
				return errInvalid("agent_direct requires confirmDirectDisclosure=true")
			}
		}
		bare := func(as []ExecAccount) string {
			c := make([]ExecAccount, len(as))
			for i, a := range as {
				a.Disclosure = nil
				c[i] = a
			}
			return canon(c)
		}
		dirJSON, _ := json.Marshal(in.Directory)
		chkJSON, _ := json.Marshal(in.SiteChecks)
		acctJSON, _ := json.Marshal(in.Accounts)
		stages := make([]string, len(in.Stages))
		for i, st := range in.Stages {
			stages[i] = string(st)
		}
		if !exists {
			id := core.NewID()
			_, err = tx.ExecContext(ctx, `INSERT INTO execution_policies(id,workspace_id,instance_id,revision,directory,origins,site_checks,stages,accounts,require_managed_recheck,scope_revision,account_revision,updated_by)
VALUES($1,$2,$3,1,$4,$5,$6,$7,$8,$9,1,1,$10)`, id, workspaceID, instanceID, string(dirJSON), pq.Array(in.Origins), string(chkJSON), pq.Array(stages), string(acctJSON), in.RequireManagedRecheck, actor.ID)
		} else {
			scope, acct := cur.ScopeRevision, cur.AccountRevision
			if canon(cur.Directory) != canon(in.Directory) || canon(cur.Origins) != canon(in.Origins) || canon(cur.SiteChecks) != canon(in.SiteChecks) {
				scope++
			}
			if bare(cur.Accounts) != bare(in.Accounts) {
				acct++
			}
			_, err = tx.ExecContext(ctx, `UPDATE execution_policies SET revision=revision+1,directory=$3,origins=$4,site_checks=$5,stages=$6,accounts=$7,require_managed_recheck=$8,scope_revision=$9,account_revision=$10,updated_by=$11,updated_at=now()
WHERE workspace_id=$1 AND instance_id=$2`, workspaceID, instanceID, string(dirJSON), pq.Array(in.Origins), string(chkJSON), pq.Array(stages), string(acctJSON), in.RequireManagedRecheck, scope, acct, actor.ID)
			if err == nil && scope != cur.ScopeRevision {
				// stale challenges must not be answered against the new scope
				_, err = tx.ExecContext(ctx, `UPDATE execution_probes SET status='expired',completed_at=now() WHERE workspace_id=$1 AND instance_id=$2 AND status='pending'`, workspaceID, instanceID)
			}
		}
		if err != nil {
			return err
		}
		ws := workspaceID
		if err = audit(ctx, tx, actor, &ws, "execution_policy.put", "agent_instance", instanceID, map[string]any{"fromRevision": in.ExpectedRevision}); err != nil {
			return err
		}
		out, err = scanPolicy(tx.QueryRowContext(ctx, `SELECT `+policyCols+` FROM execution_policies WHERE workspace_id=$1 AND instance_id=$2`, workspaceID, instanceID))
		return err
	})
	return out, err
}
