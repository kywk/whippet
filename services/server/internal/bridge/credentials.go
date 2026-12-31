package bridge

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/notice"
)

// ErrCredentialUnavailable is what a CredentialVault returns when the account
// has no current, verified login for the site.
var ErrCredentialUnavailable = errors.New("bridge: credential unavailable")

// LoginDescriptor is the non-secret login description a CredentialVault
// resolves. Form and Success are selector objects passed through as-is.
type LoginDescriptor struct {
	Facts    agentaccess.LoginFacts
	EntryURL string
	Form     any
	Success  any
	// Binding is an opaque handle the vault gets back on Open.
	Binding any
}

// LoginSecret holds exactly the fields needed to complete a login.
type LoginSecret struct{ Username, Password string }

// CredentialVault resolves and opens an account's current verified login. The
// secret is only opened inside the delivery transaction, after every bound
// fact was checked.
type CredentialVault interface {
	Resolve(ctx context.Context, tx *sql.Tx, workspaceID, accountID, origin string) (LoginDescriptor, error)
	Open(ctx context.Context, tx *sql.Tx, workspaceID string, d LoginDescriptor) (LoginSecret, error)
}

type credentialGrantRequest struct {
	LeaseID    string `json:"leaseId"`
	Generation int    `json:"generation"`
	AccountID  string `json:"accountId"`
	Origin     string `json:"origin"`
	Recipient  string `json:"recipient"`
}

type credentialRequest struct {
	credentialGrantRequest
	GrantID string `json:"grantId"`
}

// CredentialDelivery is the only response that carries secret fields. It is
// never logged, audited, stored or placed in a task, Manifest or CLI argument.
type CredentialDelivery struct {
	GrantID     string `json:"grantId"`
	AccountID   string `json:"accountId"`
	Origin      string `json:"origin"`
	LoginOrigin string `json:"loginOrigin"`
	Mode        string `json:"mode"`
	Recipient   string `json:"recipient"`
	EntryURL    string `json:"entryUrl"`
	Form        any    `json:"form"`
	Success     any    `json:"success"`
	Credential  struct {
		Username string `json:"username"`
		Password string `json:"password"`
	} `json:"credential"`
}

type credentialBinding struct {
	a      attempt
	target agentaccess.DeliveryTarget
	terms  agentaccess.DeliveryTerms
	login  LoginDescriptor
}

func (s *Service) registerCredentialRoutes(mux *http.ServeMux, auth func(func(http.ResponseWriter, *http.Request, Instance)) http.Handler) {
	mux.Handle("POST /api/agent/v1/attempts/{id}/credentials/grant", auth(s.hCredentialGrant))
	mux.Handle("POST /api/agent/v1/attempts/{id}/credentials", auth(s.hCredentialDeliver))
}

func validOriginText(v string) bool {
	return len(v) > 0 && len(v) <= 256 && !strings.ContainsAny(v, " \t\r\n\x00")
}

func (r credentialGrantRequest) valid() bool {
	return core.ValidID(r.LeaseID) && r.Generation > 0 && core.ValidID(r.AccountID) && validOriginText(r.Origin) &&
		(r.Recipient == agentaccess.RecipientTool || r.Recipient == agentaccess.RecipientDirect)
}

// bindCredential locks the attempt and derives every fact a delivery depends
// on from current tables: live lease, instance and source authority, stage
// eligibility, the task's account refs, the policy terms and the current
// verified login. Nothing here trusts the request beyond naming the target.
func (s *Service) bindCredential(ctx context.Context, tx *sql.Tx, in Instance, attemptID string, r credentialGrantRequest) (credentialBinding, error) {
	var b credentialBinding
	if !r.valid() {
		return b, errInvalid(notice.CredentialRequestInvalid.Text())
	}
	if s.Vault == nil || s.Tasks == nil {
		return b, bErr(http.StatusConflict, "not_configured", notice.CredentialDeliveryMissing.Text())
	}
	a, err := lockAttempt(ctx, tx, in, attemptID)
	if err != nil {
		return b, err
	}
	b.a = a
	if err := requireLive(ctx, tx, a, r.LeaseID, r.Generation); err != nil {
		return b, err
	}
	if a.PolicyID == "" || a.InstanceID != in.ID {
		return b, credentialDenied("not_delegated")
	}
	el, err := agentaccess.EligibilityFor(ctx, tx, a.WorkspaceID, in.ID, agentaccess.Stage(a.Stage))
	if err != nil {
		return b, err
	}
	if !el.Eligible {
		reason := "not_eligible"
		if len(el.Reasons) > 0 {
			reason = el.Reasons[0]
		}
		return b, credentialDenied(reason)
	}
	task, err := s.Tasks.Load(ctx, tx, ClaimInfo{RunID: a.RunID, AttemptID: a.ID, LeaseID: a.LeaseID, WorkspaceID: a.WorkspaceID, InstanceID: in.ID, Role: a.Role, Stage: a.Stage,
		ExpiresAt: a.Expires.Time, DeadlineAt: a.Deadline.Time})
	if err != nil {
		return b, err
	}
	granted := false
	for _, ref := range task.AccountRefs {
		granted = granted || ref == r.AccountID
	}
	if !granted {
		return b, credentialDenied("account_not_in_task")
	}
	b.target = agentaccess.DeliveryTarget{WorkspaceID: a.WorkspaceID, InstanceID: in.ID, AttemptID: a.ID, LeaseID: a.LeaseID, Generation: a.Generation,
		Stage: agentaccess.Stage(a.Stage), PolicyID: a.PolicyID, AccountID: r.AccountID, Origin: r.Origin, Recipient: r.Recipient}
	if b.terms, err = agentaccess.ResolveDeliveryTerms(ctx, tx, b.target); err != nil {
		return b, err
	}
	if b.login, err = s.Vault.Resolve(ctx, tx, a.WorkspaceID, r.AccountID, r.Origin); err != nil {
		if errors.Is(err, ErrCredentialUnavailable) {
			return b, credentialDenied("credential_unavailable")
		}
		return b, err
	}
	if !b.terms.LoginOriginApproved(b.login.Facts.LoginOrigin) {
		return b, credentialDenied("login_origin_not_approved")
	}
	return b, nil
}

func credentialDenied(reason string) error {
	return &agentaccess.Error{Code: "credential_denied", Reason: reason, Status: http.StatusForbidden}
}

// auditDenied records a refusal outside the failed transaction. It stores
// fixed codes and ids only.
func (s *Service) auditDenied(ctx context.Context, in Instance, attemptID string, r credentialGrantRequest, b credentialBinding, err error) {
	ws := b.a.WorkspaceID
	if ws == "" {
		return
	}
	reason := agentaccess.CodeOf(err)
	if d := agentaccess.DenyReason(err); d != "" {
		reason = d
	}
	if reason == "" {
		reason = "error"
	}
	mode := b.terms.Mode
	_ = agentaccess.RecordCredentialAudit(ctx, s.DB, agentaccess.CredentialAudit{WorkspaceID: ws, InstanceID: in.ID, AttemptID: b.a.ID, AccountID: boundedText(r.AccountID),
		Origin: boundedText(r.Origin), Mode: mode, Recipient: boundedRecipient(r.Recipient), Stage: b.a.Stage, Outcome: "denied", Reason: reason, ApprovedBy: b.terms.ApprovedBy})
}

func boundedText(v string) string {
	if len(v) > 128 {
		return v[:128]
	}
	return v
}

func boundedRecipient(v string) string {
	if v == agentaccess.RecipientTool || v == agentaccess.RecipientDirect {
		return v
	}
	return ""
}

func (s *Service) hCredentialGrant(w http.ResponseWriter, r *http.Request, in Instance) {
	var req credentialGrantRequest
	if err := readJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	g, err := s.IssueCredentialGrant(r.Context(), in, r.PathValue("id"), req)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, g)
}

func (s *Service) hCredentialDeliver(w http.ResponseWriter, r *http.Request, in Instance) {
	var req credentialRequest
	if err := readJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	d, err := s.DeliverCredential(r.Context(), in, r.PathValue("id"), req)
	if err != nil {
		writeErr(w, err)
		return
	}
	w.Header().Set("Pragma", "no-cache")
	writeJSON(w, http.StatusOK, d)
}

// IssueCredentialGrant issues one one-time permit after every check passed.
func (s *Service) IssueCredentialGrant(ctx context.Context, in Instance, attemptID string, req credentialGrantRequest) (agentaccess.DeliveryGrant, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return agentaccess.DeliveryGrant{}, err
	}
	defer tx.Rollback()
	b, err := s.bindCredential(ctx, tx, in, attemptID, req)
	if err != nil {
		_ = tx.Rollback()
		s.auditDenied(ctx, in, attemptID, req, b, err)
		return agentaccess.DeliveryGrant{}, err
	}
	g, err := agentaccess.IssueGrant(ctx, tx, b.target, b.terms, b.login.Facts)
	if err != nil {
		_ = tx.Rollback()
		s.auditDenied(ctx, in, attemptID, req, b, err)
		return agentaccess.DeliveryGrant{}, err
	}
	if err = agentaccess.RecordCredentialAudit(ctx, tx, agentaccess.CredentialAudit{WorkspaceID: b.a.WorkspaceID, InstanceID: in.ID, AttemptID: b.a.ID, GrantID: g.ID,
		AccountID: req.AccountID, Origin: req.Origin, Mode: b.terms.Mode, Recipient: req.Recipient, Stage: b.a.Stage, Outcome: "issued", ApprovedBy: b.terms.ApprovedBy}); err != nil {
		return agentaccess.DeliveryGrant{}, err
	}
	return g, tx.Commit()
}

// DeliverCredential redeems a permit and opens the secret in one transaction.
// A failure at any point leaves the secret unopened and the permit unused or,
// when the commit itself fails, unspent.
func (s *Service) DeliverCredential(ctx context.Context, in Instance, attemptID string, req credentialRequest) (CredentialDelivery, error) {
	var out CredentialDelivery
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	b, err := s.bindCredential(ctx, tx, in, attemptID, req.credentialGrantRequest)
	if err == nil {
		err = agentaccess.RedeemGrant(ctx, tx, req.GrantID, b.target, b.terms, b.login.Facts)
	}
	var secret LoginSecret
	if err == nil {
		secret, err = s.Vault.Open(ctx, tx, b.a.WorkspaceID, b.login)
		if errors.Is(err, ErrCredentialUnavailable) {
			err = credentialDenied("credential_unavailable")
		}
	}
	if err != nil {
		_ = tx.Rollback()
		s.auditDenied(ctx, in, attemptID, req.credentialGrantRequest, b, err)
		return out, err
	}
	if err = agentaccess.RecordCredentialAudit(ctx, tx, agentaccess.CredentialAudit{WorkspaceID: b.a.WorkspaceID, InstanceID: in.ID, AttemptID: b.a.ID, GrantID: req.GrantID,
		AccountID: req.AccountID, Origin: req.Origin, Mode: b.terms.Mode, Recipient: req.Recipient, Stage: b.a.Stage, Outcome: "delivered", ApprovedBy: b.terms.ApprovedBy}); err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	out = CredentialDelivery{GrantID: req.GrantID, AccountID: req.AccountID, Origin: req.Origin, LoginOrigin: b.login.Facts.LoginOrigin, Mode: b.terms.Mode, Recipient: req.Recipient,
		EntryURL: b.login.EntryURL, Form: b.login.Form, Success: b.login.Success}
	out.Credential.Username, out.Credential.Password = secret.Username, secret.Password
	return out, nil
}
