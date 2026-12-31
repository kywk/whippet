// Package bridge serves the external Agent Bridge: one-time pairing, per
// instance credentials, claim and lease arbitration, tool and submit receipts.
// It owns agent_instances, pairing_codes and dispatch_attempts and never reads
// a Corgi/Gateway table. Task snapshots, tool execution and result application
// are ports supplied by assembly.
package bridge

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/lib/pq"

	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/notice"
)

const (
	DefaultHeartbeat = 30 * time.Second
	DefaultLease     = 90 * time.Second
	DefaultClaimWait = 5 * time.Minute
	DefaultPairTTL   = 10 * time.Minute
	MaxDeadline      = 30 * time.Minute
	credentialPrefix = "wbi1"
)

// ClaimInfo identifies the lease a task snapshot is built for.
type ClaimInfo struct {
	RunID, AttemptID, LeaseID, WorkspaceID, InstanceID, Role, Stage string
	ExpiresAt, DeadlineAt                                           time.Time
}

// Task is the frozen assignment. Payload is returned to the Bridge verbatim.
type Task struct {
	Payload      json.RawMessage
	AllowedTools []string
	MaxToolCalls int           // 0 = no per-attempt ceiling
	MaxDuration  time.Duration // 0 = MaxDeadline
	Revision     int64
	Challenge    string
	AccountRefs  []string
}

// TaskLoader builds the snapshot inside the claim transaction.
type TaskLoader interface {
	Load(ctx context.Context, tx *sql.Tx, c ClaimInfo) (Task, error)
}

// ErrRejected is returned by an Admitter that refused a queued Run and already
// recorded the refusal on it; the claim then commits and offers no work.
var ErrRejected = errors.New("bridge: run rejected before lease")

// Admitter is an optional TaskLoader capability: it applies the author intent
// policy to a queued Run before the lease starts (same gate as MCP task_claim).
type Admitter interface {
	Admit(ctx context.Context, tx *sql.Tx, c ClaimInfo) error
}

// ToolError is a tool failure with a stable code the Bridge can act on
// (busy, browser_unavailable, tool_unavailable, ...), instead of tool_failed.
type ToolError struct{ Code string }

func (e *ToolError) Error() string { return "bridge tool: " + e.Code }

// ErrUnknownResult marks a tool executor failure whose side effect may have happened.
var ErrUnknownResult = errors.New("bridge: unknown result")

// ToolExecutor runs one approved tool call. It is called at most once per
// (attempt, callId); an error wrapping ErrUnknownResult leaves the receipt unknown.
type ToolExecutor interface {
	Execute(ctx context.Context, l Lease, callID, tool string, args json.RawMessage) (json.RawMessage, error)
}

// Applier applies a submitted candidate inside the submit transaction.
type Applier interface {
	Apply(ctx context.Context, tx *sql.Tx, l Lease, submitID string, output json.RawMessage) (json.RawMessage, error)
}

type Config struct {
	DB      *sql.DB
	Tasks   TaskLoader
	Tools   ToolExecutor
	Applier Applier
	// Evidence accepts kind=evidence submissions of the validate stage (AA-11); nil keeps them closed.
	Evidence EvidenceSink
	// Plans receives the same completion hook the managed path runs when a validation Run ends (plan progress).
	Plans PlanRefresher
	// Progress runs after the commit that ended a validation Run (plan stage and Compose progress), like the
	// managed path does after a Manager releases the slot. It is best effort: plan recovery picks up what it misses.
	Progress func(ctx context.Context, runIDs []string) error
	// Vault resolves delegated account logins (AA-09); nil disables delivery.
	Vault          CredentialVault
	HeartbeatEvery time.Duration
	LeaseTTL       time.Duration
	ClaimWait      time.Duration
	PairTTL        time.Duration
	// PairLimit is the number of pair attempts one remote address may make per minute.
	PairLimit int
}

type Service struct {
	Config
	limit *limiter
}

func New(cfg Config) *Service {
	if cfg.HeartbeatEvery <= 0 {
		cfg.HeartbeatEvery = DefaultHeartbeat
	}
	if cfg.LeaseTTL <= 0 {
		cfg.LeaseTTL = DefaultLease
	}
	if cfg.ClaimWait <= 0 {
		cfg.ClaimWait = DefaultClaimWait
	}
	if cfg.PairTTL <= 0 {
		cfg.PairTTL = DefaultPairTTL
	}
	if cfg.PairLimit <= 0 {
		cfg.PairLimit = 10
	}
	return &Service{Config: cfg, limit: &limiter{max: cfg.PairLimit, hits: map[string][]time.Time{}}}
}

// ---- errors ----

func bErr(status int, code string, reason notice.Text) *agentaccess.Error {
	return agentaccess.Noticed(status, code, reason)
}

// notFound names the missing resource for diagnostics only.
func notFound(what string) *agentaccess.Error {
	return &agentaccess.Error{Code: "not_found", Reason: what, Status: http.StatusNotFound}
}

var (
	errIdentity = func() error {
		return bErr(http.StatusUnauthorized, "invalid_identity", notice.IdentityInvalid.Text())
	}
	errStale = func() error {
		return bErr(http.StatusConflict, "lease_stale", notice.LeaseStale.Text())
	}
	errRevoked = func() error { return bErr(http.StatusForbidden, "grant_revoked", notice.GrantRevoked.Text()) }
	errInvalid = func(r notice.Text) error { return bErr(http.StatusBadRequest, "invalid_request", r) }
	errIdem    = func() error { return bErr(http.StatusConflict, "idempotency_conflict", notice.KeyReused.Text()) }
	errUnknown = func() error {
		return bErr(http.StatusConflict, "unknown_result", notice.ResultUnknown.Text())
	}
)

// ---- rate limit ----

type limiter struct {
	mu   sync.Mutex
	max  int
	hits map[string][]time.Time
}

// allow records one attempt for key and reports the wait when over the limit.
func (l *limiter) allow(key string, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	cut := now.Add(-time.Minute)
	kept := l.hits[key][:0]
	for _, t := range l.hits[key] {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= l.max {
		l.hits[key] = kept
		return false, kept[0].Add(time.Minute).Sub(now)
	}
	l.hits[key] = append(kept, now)
	if len(l.hits) > 4096 {
		for k, v := range l.hits {
			if len(v) == 0 || !v[len(v)-1].After(cut) {
				delete(l.hits, k)
			}
		}
	}
	return true, 0
}

// ---- identity ----

// Instance is an authenticated Bridge individual.
type Instance struct {
	ID, SourceID string
	Generation   int
	Roles        []string
	WorkspaceIDs []string
	Capacity     int
}

func sha(b string) []byte { h := sha256.Sum256([]byte(b)); return h[:] }

func newSecret() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func credentialOf(id, secret string) string { return credentialPrefix + "." + id + "." + secret }

// Authenticate resolves a Bearer credential. Revoked or unknown instances and
// stale generations (a rotated secret no longer hashes) are invalid_identity.
func (s *Service) Authenticate(ctx context.Context, bearer string) (Instance, error) {
	parts := strings.Split(bearer, ".")
	if len(parts) != 3 || parts[0] != credentialPrefix || !core.ValidID(parts[1]) || len(parts[2]) < 32 || len(parts[2]) > 128 {
		return Instance{}, errIdentity()
	}
	var in Instance
	var hash []byte
	var revoked sql.NullTime
	var capacity sql.NullInt64
	err := s.DB.QueryRowContext(ctx, `SELECT i.id,i.source_id,i.credential_hash,i.credential_generation,i.roles,i.workspace_ids::text[],i.capacity,i.revoked_at
FROM agent_instances i WHERE i.id=$1`, parts[1]).Scan(&in.ID, &in.SourceID, &hash, &in.Generation, pq.Array(&in.Roles), pq.Array(&in.WorkspaceIDs), &capacity, &revoked)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Instance{}, errIdentity()
		}
		return Instance{}, err
	}
	if subtle.ConstantTimeCompare(hash, sha(parts[2])) != 1 || revoked.Valid {
		return Instance{}, errIdentity()
	}
	in.Capacity = int(capacity.Int64)
	return in, nil
}

// ---- pairing ----

const codeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

func newCode() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	var sb strings.Builder
	sb.WriteString("WHP")
	for i, v := range b {
		if i%4 == 0 {
			sb.WriteByte('-')
		}
		sb.WriteByte(codeAlphabet[int(v)%len(codeAlphabet)])
	}
	return sb.String()
}

func normalizeCode(c string) string {
	c = strings.ToUpper(strings.TrimSpace(c))
	return strings.ReplaceAll(c, "-", "")
}

func codeHash(c string) []byte { return sha(normalizeCode(c)) }

// Capabilities is the declared (not trusted for authorization) host ability.
type Capabilities struct {
	Skills     []string `json:"skills"`
	Playwright string   `json:"playwright,omitempty"`
	Browsers   []string `json:"browsers"`
}

type PairRequest struct {
	Code            string       `json:"code"`
	InstallationID  string       `json:"installationId"`
	Version         string       `json:"version"`
	EnvironmentHash string       `json:"environmentHash"`
	Capabilities    Capabilities `json:"capabilities"`
	Capacity        int          `json:"capacity"`
}

type PairResult struct {
	InstanceID           string    `json:"instanceId"`
	Credential           string    `json:"credential"`
	CredentialGeneration int       `json:"credentialGeneration"`
	SourceID             string    `json:"sourceId"`
	Roles                []string  `json:"roles"`
	WorkspaceIDs         []string  `json:"workspaceIds"`
	HeartbeatSeconds     int       `json:"heartbeatSeconds"`
	LeaseSeconds         int       `json:"leaseSeconds"`
	ServerTime           time.Time `json:"serverTime"`
}

func validText(s string, max int) bool {
	return s != "" && len(s) <= max && !strings.ContainsAny(s, "\x00\r\n")
}

func validCapabilities(c Capabilities) bool {
	if len(c.Skills) > 32 || len(c.Browsers) > 8 || len(c.Playwright) > 32 {
		return false
	}
	for _, v := range append(append([]string{}, c.Skills...), c.Browsers...) {
		if !validText(v, 64) {
			return false
		}
	}
	return true
}

// Pair redeems a one-time code. remote keys the rate limit. The code row is
// locked, so concurrent redemptions yield exactly one instance; the others and
// every unknown, expired or used code answer the same invalid_identity.
func (s *Service) Pair(ctx context.Context, remote string, req PairRequest) (PairResult, error) {
	if ok, wait := s.limit.allow(remote, time.Now()); !ok {
		e := bErr(http.StatusTooManyRequests, "rate_limited", notice.PairingRateLimited.Text())
		e.Retryable = true
		return PairResult{}, &RetryAfterError{Err: e, After: wait}
	}
	if len(normalizeCode(req.Code)) < 16 || len(req.Code) > 64 || !validText(req.InstallationID, 128) || !validText(req.Version, 64) ||
		len(req.EnvironmentHash) > 100 || !validCapabilities(req.Capabilities) || req.Capacity < 1 || req.Capacity > 64 {
		return PairResult{}, errInvalid(notice.PairingContentInvalid.Text())
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return PairResult{}, err
	}
	defer tx.Rollback()
	var codeID, sourceID string
	var roles, workspaces []string
	err = tx.QueryRowContext(ctx, `SELECT id,source_id,roles,workspace_ids::text[] FROM pairing_codes
WHERE code_hash=$1 AND redeemed_at IS NULL AND expires_at>now() FOR UPDATE`, codeHash(req.Code)).Scan(&codeID, &sourceID, pq.Array(&roles), pq.Array(&workspaces))
	if errors.Is(err, sql.ErrNoRows) {
		return PairResult{}, errIdentity()
	}
	if err != nil {
		return PairResult{}, err
	}
	var enabled bool
	var kind string
	if err = tx.QueryRowContext(ctx, `SELECT enabled,kind FROM agent_sources WHERE id=$1 FOR SHARE`, sourceID).Scan(&enabled, &kind); err != nil {
		return PairResult{}, err
	}
	if !enabled || kind != "external" {
		return PairResult{}, errIdentity()
	}
	id, secret := core.NewID(), newSecret()
	caps, _ := json.Marshal(req.Capabilities)
	_, err = tx.ExecContext(ctx, `INSERT INTO agent_instances(id,source_id,installation_id,credential_hash,roles,workspace_ids,version,environment_hash,capabilities,capacity,last_seen_at)
VALUES($1,$2,$3,$4,$5,$6::uuid[],$7,NULLIF($8,''),$9,$10,now())`, id, sourceID, req.InstallationID, sha(secret), pq.Array(roles), pq.Array(workspaces), req.Version, req.EnvironmentHash, string(caps), req.Capacity)
	if err != nil {
		var pe *pq.Error
		if errors.As(err, &pe) && pe.Code == "23505" {
			return PairResult{}, bErr(http.StatusConflict, "idempotency_conflict", notice.InstallationPaired.Text())
		}
		return PairResult{}, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE pairing_codes SET redeemed_at=now(),instance_id=$2 WHERE id=$1`, codeID, id); err != nil {
		return PairResult{}, err
	}
	if err = audit(ctx, tx, "bridge", id, "", "bridge.pair", "instance", id, map[string]any{"sourceId": sourceID, "codeId": codeID}); err != nil {
		return PairResult{}, err
	}
	if err = tx.Commit(); err != nil {
		return PairResult{}, err
	}
	return PairResult{InstanceID: id, Credential: credentialOf(id, secret), CredentialGeneration: 1, SourceID: sourceID, Roles: roles, WorkspaceIDs: workspaces,
		HeartbeatSeconds: int(s.HeartbeatEvery / time.Second), LeaseSeconds: int(s.LeaseTTL / time.Second), ServerTime: time.Now().UTC()}, nil
}

// RetryAfterError adds a Retry-After to a service error.
type RetryAfterError struct {
	Err   error
	After time.Duration
}

func (e *RetryAfterError) Error() string { return e.Err.Error() }
func (e *RetryAfterError) Unwrap() error { return e.Err }

type RotateResult struct {
	InstanceID           string    `json:"instanceId"`
	Credential           string    `json:"credential"`
	CredentialGeneration int       `json:"credentialGeneration"`
	ServerTime           time.Time `json:"serverTime"`
}

// Rotate replaces the secret; the previous credential stops authenticating at once.
func (s *Service) Rotate(ctx context.Context, in Instance, requestID string) (RotateResult, error) {
	if !validRequestID(requestID) {
		return RotateResult{}, errInvalid(notice.RequestIDInvalid.Text())
	}
	secret := newSecret()
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return RotateResult{}, err
	}
	defer tx.Rollback()
	var gen int
	err = tx.QueryRowContext(ctx, `UPDATE agent_instances SET credential_hash=$2,credential_generation=credential_generation+1
WHERE id=$1 AND revoked_at IS NULL AND credential_generation=$3 RETURNING credential_generation`, in.ID, sha(secret), in.Generation).Scan(&gen)
	if errors.Is(err, sql.ErrNoRows) {
		return RotateResult{}, errIdentity()
	}
	if err != nil {
		return RotateResult{}, err
	}
	if err = audit(ctx, tx, "bridge", in.ID, "", "bridge.rotate", "instance", in.ID, map[string]any{"requestId": requestID, "generation": gen}); err != nil {
		return RotateResult{}, err
	}
	if err = tx.Commit(); err != nil {
		return RotateResult{}, err
	}
	return RotateResult{InstanceID: in.ID, Credential: credentialOf(in.ID, secret), CredentialGeneration: gen, ServerTime: time.Now().UTC()}, nil
}

func validRequestID(s string) bool {
	return core.ValidID(s) || (len(s) >= 4 && len(s) <= 96 && !strings.ContainsAny(s, "\x00\r\n"))
}

func audit(ctx context.Context, tx *sql.Tx, actorKind, actorID, workspace, action, targetType, targetID string, detail map[string]any) error {
	var ws any
	if workspace != "" {
		ws = workspace
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO agent_audit(actor_kind,actor_id,workspace_id,action,target_type,target_id,detail) VALUES($1,$2,$3,$4,$5,$6,$7)`,
		actorKind, actorID, ws, action, targetType, targetID, core.JSONText(detail))
	return err
}
