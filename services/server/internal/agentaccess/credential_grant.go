package agentaccess

import (
	"context"
	"database/sql"
	"net/http"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
)

// Credential modes of an execution-policy account (contract §1, R6).
const (
	ModeManaged = "managed"
	ModeTool    = "agent_tool"
	ModeDirect  = "agent_direct"
)

// Recipients. The recipient implied by the policy mode is looked up here; the
// Bridge states what it is and a mismatch is refused (contract §2 item 3).
const (
	RecipientTool   = "login_tool"
	RecipientDirect = "agent_private_channel"
)

const (
	// GrantTTL bounds how long an issued, unused permit can be redeemed.
	GrantTTL = 60 * time.Second
	// MaxDeliveriesPerAttempt caps permits per (attempt, account, origin), so a
	// stuck Bridge cannot loop the server into repeated secret openings.
	MaxDeliveriesPerAttempt = 5
)

// RecipientFor maps a credential mode to the recipient kind allowed to receive it.
func RecipientFor(mode string) string {
	switch mode {
	case ModeTool:
		return RecipientTool
	case ModeDirect:
		return RecipientDirect
	}
	return ""
}

func errDenied(reason string) error {
	return newErr("credential_denied", http.StatusForbidden, core.ErrForbidden, "%s", reason)
}

// DenyReason returns the fixed denial code of a credential_denied error.
func DenyReason(err error) string {
	if e, ok := err.(*Error); ok && e.Code == "credential_denied" {
		return e.Reason
	}
	return ""
}

// DeliveryTarget names exactly what one delivery is bound to.
type DeliveryTarget struct {
	WorkspaceID, InstanceID, AttemptID, LeaseID string
	Generation                                  int
	Stage                                       Stage
	PolicyID                                    string
	AccountID, Origin, Recipient                string
}

// DeliveryTerms are the server-side facts derived from the approved policy.
type DeliveryTerms struct {
	Mode            string
	Recipient       string
	ApprovedBy      string
	PolicyRevision  int64
	AccountRevision int64
	Origins         []string
}

// LoginOriginApproved reports whether the login destination is inside the approved origins.
func (t DeliveryTerms) LoginOriginApproved(origin string) bool {
	for _, o := range t.Origins {
		if o == origin {
			return true
		}
	}
	return false
}

// LoginFacts are the current verified login facts of the account on the site.
type LoginFacts struct {
	ConfigVersion string
	SecretRef     string
	SecretVersion int
	LoginOrigin   string
}

// DeliveryGrant is a one-time delivery permit. It holds no secret.
type DeliveryGrant struct {
	ID        string    `json:"grantId"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type execQuerier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

// approverCurrent reports whether the user still holds authority over the workspace.
func approverCurrent(ctx context.Context, q rowQuerier, workspaceID, user string) (bool, error) {
	if user == "" {
		return false, nil
	}
	var ok bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM platform_users u WHERE u.id=$2 AND u.site_role IN ('superadmin','site_admin'))
 OR EXISTS(SELECT 1 FROM workspace_memberships m WHERE m.workspace_id=$1::uuid AND m.user_id=$2 AND m.role='workspace_admin')`, workspaceID, user).Scan(&ok)
	return ok, err
}

// ResolveDeliveryTerms derives the delivery terms from the current policy. The
// mode and the allowed recipient come from this table, never from a request.
func ResolveDeliveryTerms(ctx context.Context, q rowQuerier, t DeliveryTarget) (DeliveryTerms, error) {
	var terms DeliveryTerms
	p, err := scanPolicy(q.QueryRowContext(ctx, `SELECT `+policyCols+` FROM execution_policies WHERE id=NULLIF($1::text,'')::uuid AND workspace_id=$2::uuid AND instance_id=$3::uuid`,
		t.PolicyID, t.WorkspaceID, t.InstanceID))
	if err == sql.ErrNoRows {
		return terms, errDenied("policy_missing")
	}
	if err != nil {
		return terms, err
	}
	stageOK := false
	for _, s := range p.Stages {
		stageOK = stageOK || s == t.Stage
	}
	if !stageOK {
		return terms, errDenied("stage_not_delegated")
	}
	var acct *ExecAccount
	for i := range p.Accounts {
		if p.Accounts[i].AccountID == t.AccountID && p.Accounts[i].Origin == t.Origin {
			acct = &p.Accounts[i]
		}
	}
	if acct == nil {
		return terms, errDenied("account_not_delegated")
	}
	switch acct.CredentialMode {
	case ModeTool, ModeDirect:
	default:
		return terms, errDenied("mode_not_deliverable")
	}
	terms = DeliveryTerms{Mode: acct.CredentialMode, Recipient: RecipientFor(acct.CredentialMode), ApprovedBy: p.UpdatedBy,
		PolicyRevision: p.Revision, AccountRevision: p.AccountRevision, Origins: p.Origins}
	if t.Recipient != terms.Recipient {
		return terms, errDenied("recipient_mismatch")
	}
	approvers := []string{p.UpdatedBy}
	if acct.CredentialMode == ModeDirect {
		if acct.Disclosure == nil || acct.Disclosure.ApprovedBy == "" {
			return terms, errDenied("disclosure_missing")
		}
		approvers = append(approvers, acct.Disclosure.ApprovedBy)
		terms.ApprovedBy = acct.Disclosure.ApprovedBy
	}
	for _, who := range approvers {
		ok, err := approverCurrent(ctx, q, t.WorkspaceID, who)
		if err != nil {
			return terms, err
		}
		if !ok {
			return terms, errDenied("approver_revoked")
		}
	}
	return terms, nil
}

// IssueGrant records a new one-time permit bound to lease, account, login
// destination and the credential version it was issued against.
func IssueGrant(ctx context.Context, tx execQuerier, t DeliveryTarget, terms DeliveryTerms, f LoginFacts) (DeliveryGrant, error) {
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM credential_grants WHERE attempt_id=$1::uuid AND account_id=$2 AND origin=$3`,
		t.AttemptID, t.AccountID, t.Origin).Scan(&n); err != nil {
		return DeliveryGrant{}, err
	}
	if n >= MaxDeliveriesPerAttempt {
		return DeliveryGrant{}, errDenied("delivery_limit")
	}
	if _, err := tx.ExecContext(ctx, `UPDATE credential_grants SET state='expired' WHERE attempt_id=$1::uuid AND account_id=$2 AND origin=$3 AND state='issued'`,
		t.AttemptID, t.AccountID, t.Origin); err != nil {
		return DeliveryGrant{}, err
	}
	g := DeliveryGrant{ID: core.NewID()}
	err := tx.QueryRowContext(ctx, `INSERT INTO credential_grants(id,workspace_id,instance_id,attempt_id,lease_id,generation,account_id,origin,login_origin,mode,recipient,stage,
 policy_revision,account_revision,login_config_version,secret_ref,secret_version,approved_by,expires_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16::uuid,$17,$18,now()+make_interval(secs => $19::float8)) RETURNING expires_at`,
		g.ID, t.WorkspaceID, t.InstanceID, t.AttemptID, t.LeaseID, t.Generation, t.AccountID, t.Origin, f.LoginOrigin, terms.Mode, terms.Recipient, string(t.Stage),
		terms.PolicyRevision, terms.AccountRevision, f.ConfigVersion, f.SecretRef, f.SecretVersion, terms.ApprovedBy, GrantTTL.Seconds()).Scan(&g.ExpiresAt)
	return g, err
}

// RedeemGrant consumes the permit if, and only if, every bound fact still
// matches. Any change in the credential version, account revision, login
// destination, lease, recipient or stage leaves the permit unused and refuses.
func RedeemGrant(ctx context.Context, tx execQuerier, grantID string, t DeliveryTarget, terms DeliveryTerms, f LoginFacts) error {
	if !core.ValidID(grantID) {
		return errDenied("grant_unknown")
	}
	var id string
	err := tx.QueryRowContext(ctx, `UPDATE credential_grants SET state='used',used_at=now()
 WHERE id=$1::uuid AND state='issued' AND expires_at>now() AND workspace_id=$2::uuid AND instance_id=$3::uuid AND attempt_id=$4::uuid AND lease_id=$5::uuid AND generation=$6
  AND account_id=$7 AND origin=$8 AND recipient=$9 AND mode=$10 AND stage=$11 AND account_revision=$12 AND login_origin=$13
  AND login_config_version=$14 AND secret_ref=$15::uuid AND secret_version=$16 RETURNING id`,
		grantID, t.WorkspaceID, t.InstanceID, t.AttemptID, t.LeaseID, t.Generation, t.AccountID, t.Origin, t.Recipient, terms.Mode, string(t.Stage),
		terms.AccountRevision, f.LoginOrigin, f.ConfigVersion, f.SecretRef, f.SecretVersion).Scan(&id)
	if err == nil {
		return nil
	}
	if err != sql.ErrNoRows {
		return err
	}
	var state string
	var live bool
	var bound bool
	err = tx.QueryRowContext(ctx, `SELECT state,expires_at>now(),
  (workspace_id=$2::uuid AND instance_id=$3::uuid AND attempt_id=$4::uuid AND lease_id=$5::uuid AND generation=$6 AND account_id=$7 AND origin=$8 AND recipient=$9 AND mode=$10 AND stage=$11)
  FROM credential_grants WHERE id=$1::uuid`,
		grantID, t.WorkspaceID, t.InstanceID, t.AttemptID, t.LeaseID, t.Generation, t.AccountID, t.Origin, t.Recipient, terms.Mode, string(t.Stage)).Scan(&state, &live, &bound)
	switch {
	case err == sql.ErrNoRows:
		return errDenied("grant_unknown")
	case err != nil:
		return err
	case !bound:
		return errDenied("grant_mismatch")
	case state == "used":
		return errDenied("grant_used")
	case state != "issued":
		return errDenied("grant_closed")
	case !live:
		return errDenied("grant_expired")
	}
	return errDenied("credential_changed")
}

// CredentialAudit is one secret-free audit row.
type CredentialAudit struct {
	ID          string    `json:"id"`
	WorkspaceID string    `json:"workspaceId"`
	InstanceID  string    `json:"instanceId"`
	AttemptID   string    `json:"attemptId,omitempty"`
	GrantID     string    `json:"grantId,omitempty"`
	AccountID   string    `json:"accountId,omitempty"`
	Origin      string    `json:"origin,omitempty"`
	Mode        string    `json:"mode,omitempty"`
	Recipient   string    `json:"recipient,omitempty"`
	Stage       string    `json:"stage,omitempty"`
	Outcome     string    `json:"outcome"` // issued | delivered | denied
	Reason      string    `json:"reason,omitempty"`
	ApprovedBy  string    `json:"approvedBy,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
}

// RecordCredentialAudit appends an audit row. Fields are fixed codes and ids; a
// secret value never reaches this function.
func RecordCredentialAudit(ctx context.Context, q execQuerier, r CredentialAudit) error {
	_, err := q.ExecContext(ctx, `INSERT INTO credential_audit(id,workspace_id,instance_id,attempt_id,grant_id,account_id,origin,mode,recipient,stage,outcome,reason,approved_by)
 VALUES($1,$2,$3,NULLIF($4,'')::uuid,NULLIF($5,'')::uuid,$6,$7,$8,$9,$10,$11,$12,$13)`,
		core.NewID(), r.WorkspaceID, r.InstanceID, r.AttemptID, r.GrantID, r.AccountID, r.Origin, r.Mode, r.Recipient, r.Stage, r.Outcome, r.Reason, r.ApprovedBy)
	return err
}

// ListCredentialAudit returns recent audit rows of one instance, newest first.
func (s *Service) ListCredentialAudit(ctx context.Context, workspaceID, instanceID string, limit int) ([]CredentialAudit, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,workspace_id,instance_id,COALESCE(attempt_id::text,''),COALESCE(grant_id::text,''),account_id,origin,mode,recipient,stage,outcome,reason,approved_by,created_at
 FROM credential_audit WHERE workspace_id=$1::uuid AND instance_id=$2::uuid ORDER BY created_at DESC,id LIMIT $3`, workspaceID, instanceID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CredentialAudit{}
	for rows.Next() {
		var r CredentialAudit
		if err := rows.Scan(&r.ID, &r.WorkspaceID, &r.InstanceID, &r.AttemptID, &r.GrantID, &r.AccountID, &r.Origin, &r.Mode, &r.Recipient, &r.Stage, &r.Outcome, &r.Reason, &r.ApprovedBy, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
