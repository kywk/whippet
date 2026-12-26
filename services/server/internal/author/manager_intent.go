package author

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/node"
)

// Only failures before Send prove that no model usage occurred.
var intentNotSent = fmt.Errorf("%w: no available manager", ErrAuthorPolicy)

type intentScope struct {
	tx          core.QueryDB
	workspaceID string
}
type intentScopeKey struct{}

func IntentContext(ctx context.Context, tx core.QueryDB, workspaceID string) context.Context {
	return context.WithValue(ctx, intentScopeKey{}, intentScope{tx, workspaceID})
}

// Intent checks can run inside a queue claim while the dispatch mutex and
// database rows are locked. Replies use a separate, session-bound mailbox.
type intentCapacity interface {
	DispatchState(context.Context, core.QueryDB, string, bool) (node.DispatchState, error)
}

type ManagerIntentBroker struct {
	capacity intentCapacity
	mu       sync.Mutex
	sessions map[string]node.IntentPeer
	pending  map[string]intentReply
}

func NewManagerIntentBroker(capacity intentCapacity) *ManagerIntentBroker {
	return &ManagerIntentBroker{capacity: capacity}
}

type intentReply struct {
	session node.IntentPeer
	ch      chan string
}

func (b *ManagerIntentBroker) Gates() (AuthorIntentGate, NewTestReviewGate) {
	gate := authorIntentClient{classify: b.request}
	return gate.check, gate.reviewNewTest
}

func (b *ManagerIntentBroker) Activate(s node.IntentPeer) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.sessions == nil {
		b.sessions = make(map[string]node.IntentPeer)
		b.pending = make(map[string]intentReply)
	}
	b.sessions[s.ManagerID()] = s
}

func (b *ManagerIntentBroker) Clear(s node.IntentPeer) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if s != nil && s == b.sessions[s.ManagerID()] {
		delete(b.sessions, s.ManagerID())
		for id, pending := range b.pending {
			if pending.session == s {
				delete(b.pending, id)
				close(pending.ch)
			}
		}
	}
}

func (b *ManagerIntentBroker) request(ctx context.Context, instructions string, input any) (string, error) {
	scope, ok := ctx.Value(intentScopeKey{}).(intentScope)
	if !ok || scope.tx == nil || !core.ValidID(scope.workspaceID) {
		return "", ErrAuthorPolicy
	}
	b.mu.Lock()
	sessions := make([]node.IntentPeer, 0, len(b.sessions))
	for _, s := range b.sessions {
		sessions = append(sessions, s)
	}
	b.mu.Unlock()
	sort.Slice(sessions, func(i, j int) bool { return sessions[i].ManagerID() < sessions[j].ManagerID() })
	var s node.IntentPeer
	for _, candidate := range sessions {
		manager, err := b.capacity.DispatchState(ctx, scope.tx, candidate.ManagerID(), false)
		if err == nil && manager.Allows(scope.workspaceID) {
			s = candidate
			break
		}
	}
	if s == nil {
		return "", intentNotSent
	}
	id := core.NewID()
	payload := struct {
		ID           string `json:"requestId"`
		Instructions string `json:"instructions"`
		Input        any    `json:"input"`
	}{id, instructions, input}
	frame := core.NewEnvelope("agent.intent", s.ManagerID(), "", "", payload)
	if len(frame.Payload) > 256<<10 {
		return "", ErrAuthorPolicy
	}
	ch := make(chan string, 1)
	b.mu.Lock()
	if b.sessions[s.ManagerID()] != s || len(b.pending) >= 16 {
		b.mu.Unlock()
		return "", intentNotSent
	}
	b.pending[id] = intentReply{s, ch}
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.pending, id)
		b.mu.Unlock()
	}()
	if err := s.Send(frame); err != nil {
		return "", ErrAuthorPolicy
	}
	timer := time.NewTimer(25 * time.Second)
	defer timer.Stop()
	select {
	case reply := <-ch:
		if reply == "" || reply == "unavailable" {
			return "", ErrAuthorPolicy
		}
		return reply, nil
	case <-ctx.Done():
		return "", ErrAuthorPolicy
	case <-timer.C:
		return "", ErrAuthorPolicy
	}
}

func (b *ManagerIntentBroker) Result(s node.IntentPeer, m core.Envelope) error {
	var result struct {
		ID    string `json:"requestId"`
		Reply string `json:"reply"`
	}
	if len(m.Payload) > 512 || core.DecodeManagementJSON(m.Payload, &result) != nil || !core.ValidID(result.ID) || result.Reply == "" || len(result.Reply) > 64 {
		return core.ErrInvalid
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.sessions[s.ManagerID()] != s {
		return core.ErrConflict
	}
	if pending, ok := b.pending[result.ID]; ok {
		if pending.session != s {
			return core.ErrConflict
		}
		delete(b.pending, result.ID)
		pending.ch <- result.Reply
	}
	return nil
}
