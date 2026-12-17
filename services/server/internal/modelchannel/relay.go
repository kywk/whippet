package modelchannel

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"sync"
	"time"
)

var (
	// ErrNoAttempt: the attempt is not live, not bound to this Manager, or its
	// route/grant no longer permits model use.
	ErrNoAttempt = errors.New("modelchannel: attempt not active")
	// ErrBudget: the attempt's model request or tool budget is spent.
	ErrBudget = errors.New("modelchannel: budget exhausted")
)

// Attempt is one live managed attempt of a direct source.
type Attempt struct {
	RunID, AttemptID, ManagerID, WorkspaceID string
	SourceID                                 string
	SourceVersion                            int
}

// Limits are the per-attempt ceilings frozen in the task snapshot.
type Limits struct {
	AllowedTools     []string
	MaxModelRequests int
	MaxToolCalls     int
	MaxOutputTokens  int // 0 means the request's own value up to 16384
}

// SourceVersion is the immutable, non-secret part of a direct source version
// plus its decrypted key. Callers must not log it.
type SourceVersion struct {
	BaseURL, Protocol, Model, APIKey string
}

// Store is the Server-side data the relay needs. Implementations re-check the
// route, grant and source state on every call so revocation takes effect at once.
type Store interface {
	Active(ctx context.Context, runID, attemptID, managerID string) (Attempt, error)
	Limits(ctx context.Context, runID string) (Limits, error)
	Source(ctx context.Context, sourceID string, version int) (SourceVersion, error)
	Policy(ctx context.Context) (Policy, error)
}

// Relay serves the Manager's per-attempt model and tool-grant calls for
// direct sources. One Relay serves the whole Server.
type Relay struct {
	Store   Store
	Timeout time.Duration

	mu       sync.Mutex
	attempts map[string]*attemptState
}

type attemptState struct {
	models   int
	tools    map[string][2]string // requestId -> name, digest
	lastID   string
	lastBody json.RawMessage
}

var requestID = regexp.MustCompile(`^[0-9a-fA-F-]{36}$`)

func (r *Relay) state(attempt string) *attemptState {
	if r.attempts == nil {
		r.attempts = map[string]*attemptState{}
	}
	s := r.attempts[attempt]
	if s == nil {
		s = &attemptState{tools: map[string][2]string{}}
		r.attempts[attempt] = s
	}
	return s
}

// Check reports whether the attempt may still use the channel.
func (r *Relay) Check(ctx context.Context, managerID, runID, attemptID string) error {
	if _, err := r.Store.Active(ctx, runID, attemptID, managerID); err != nil {
		return ErrNoAttempt
	}
	return nil
}

// Forget drops attempt counters once the attempt is closed.
func (r *Relay) Forget(attemptID string) {
	r.mu.Lock()
	delete(r.attempts, attemptID)
	r.mu.Unlock()
}

// Model forwards one Chat Completions shaped turn to the approved upstream and
// returns a Chat Completions shaped body, whichever protocol the source speaks.
func (r *Relay) Model(ctx context.Context, managerID, runID, attemptID, reqID string, raw json.RawMessage) (json.RawMessage, error) {
	if !requestID.MatchString(reqID) {
		return nil, &Error{Kind: KindInvalidRequest}
	}
	att, err := r.Store.Active(ctx, runID, attemptID, managerID)
	if err != nil {
		return nil, ErrNoAttempt
	}
	lim, err := r.Store.Limits(ctx, runID)
	if err != nil {
		return nil, ErrNoAttempt
	}
	var req Request
	dec := json.NewDecoder(bytes.NewReader(raw))
	if dec.Decode(&req) != nil || lim.MaxModelRequests < 1 {
		return nil, &Error{Kind: KindInvalidRequest}
	}
	maxOut := lim.MaxOutputTokens
	if maxOut == 0 {
		maxOut = 16384
	}
	if req.MaxOutputTokens > maxOut {
		return nil, &Error{Kind: KindInvalidRequest}
	}
	// The Worker owns the tool catalogue (platform tools included); the relay
	// only bounds its size. Grants are checked per call in ToolGrant.
	if len(req.Tools) > 64 || len(raw) > 1<<20 {
		return nil, &Error{Kind: KindInvalidRequest}
	}
	r.mu.Lock()
	s := r.state(attemptID)
	if s.lastID == reqID && s.lastBody != nil { // Manager replay after a lost response.
		body := s.lastBody
		r.mu.Unlock()
		return body, nil
	}
	if s.models >= lim.MaxModelRequests {
		r.mu.Unlock()
		return nil, ErrBudget
	}
	s.models++
	r.mu.Unlock()

	src, err := r.Store.Source(ctx, att.SourceID, att.SourceVersion)
	if err != nil {
		return nil, &Error{Kind: KindCredential}
	}
	pol, err := r.Store.Policy(ctx)
	if err != nil {
		return nil, &Error{Kind: KindEndpointNotApproved}
	}
	timeout := r.Timeout
	if timeout <= 0 {
		timeout = 70 * time.Second
	}
	client, err := New(Config{BaseURL: src.BaseURL, Protocol: src.Protocol, Model: src.Model, APIKey: src.APIKey, Timeout: timeout}, pol)
	if err != nil {
		return nil, err
	}
	reply, err := client.Complete(ctx, req)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(reply.ChatEnvelope())
	if err != nil || len(body) > MaxReplyBytes+64<<10 {
		return nil, &Error{Kind: KindInvalidResponse}
	}
	r.mu.Lock()
	s.lastID, s.lastBody = reqID, body
	r.mu.Unlock()
	return body, nil
}

var digestRE = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ToolGrant authorizes one tool call by name and argument digest against the
// task's allowed tools and call budget. A repeated requestId must repeat the
// same name and digest and does not consume budget again.
func (r *Relay) ToolGrant(ctx context.Context, managerID, runID, attemptID, reqID, name, digest string) (json.RawMessage, error) {
	if !requestID.MatchString(reqID) || !digestRE.MatchString(digest) || name == "" {
		return nil, &Error{Kind: KindInvalidRequest}
	}
	if _, err := r.Store.Active(ctx, runID, attemptID, managerID); err != nil {
		return nil, ErrNoAttempt
	}
	lim, err := r.Store.Limits(ctx, runID)
	if err != nil {
		return nil, ErrNoAttempt
	}
	if !slices.Contains(lim.AllowedTools, name) {
		return nil, &Error{Kind: KindInvalidRequest}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.state(attemptID)
	if prior, ok := s.tools[reqID]; ok {
		if prior != [2]string{name, digest} {
			return nil, &Error{Kind: KindInvalidRequest}
		}
		return json.RawMessage(`{"authorized":true}`), nil
	}
	if len(s.tools) >= lim.MaxToolCalls {
		return nil, ErrBudget
	}
	s.tools[reqID] = [2]string{name, digest}
	return json.RawMessage(`{"authorized":true}`), nil
}

// Digest is the argument digest the Worker computes (sha256 hex of the JSON).
func Digest(arguments []byte) string {
	sum := sha256.Sum256(arguments)
	const hex = "0123456789abcdef"
	out := make([]byte, 0, 64)
	for _, b := range sum {
		out = append(out, hex[b>>4], hex[b&15])
	}
	return string(out)
}
