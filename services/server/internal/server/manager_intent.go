package server

import (
	"context"
	"database/sql"
	"sort"
	"sync"
	"time"
)

type intentScope struct {
	tx          *sql.Tx
	workspaceID string
}
type intentScopeKey struct{}

func intentContext(ctx context.Context, tx *sql.Tx, workspaceID string) context.Context {
	return context.WithValue(ctx, intentScopeKey{}, intentScope{tx, workspaceID})
}

// Intent checks can run inside a queue claim while the dispatch mutex and
// database rows are locked. Replies use a separate, session-bound mailbox.
type managerIntentBroker struct {
	mu       sync.Mutex
	sessions map[string]*Session
	pending  map[string]intentReply
}

type intentReply struct {
	session *Session
	ch      chan string
}

func (e *Engine) ManagerAuthorIntentGates() (AuthorIntentGate, NewTestReviewGate) {
	gate := authorIntentClient{manager: &e.intents}
	return gate.check, gate.reviewNewTest
}

func (b *managerIntentBroker) activate(s *Session) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.sessions == nil {
		b.sessions = make(map[string]*Session)
		b.pending = make(map[string]intentReply)
	}
	b.sessions[s.managerID] = s
}

func (b *managerIntentBroker) clear(s *Session) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if s != nil && s == b.sessions[s.managerID] {
		delete(b.sessions, s.managerID)
		for id, pending := range b.pending {
			if pending.session == s {
				delete(b.pending, id)
				close(pending.ch)
			}
		}
	}
}

func (b *managerIntentBroker) request(ctx context.Context, instructions string, input any) (string, error) {
	scope, ok := ctx.Value(intentScopeKey{}).(intentScope)
	if !ok || scope.tx == nil || !ValidID(scope.workspaceID) {
		return "", ErrAuthorPolicy
	}
	b.mu.Lock()
	sessions := make([]*Session, 0, len(b.sessions))
	for _, s := range b.sessions {
		sessions = append(sessions, s)
	}
	b.mu.Unlock()
	sort.Slice(sessions, func(i, j int) bool { return sessions[i].managerID < sessions[j].managerID })
	var s *Session
	for _, candidate := range sessions {
		manager, err := readNodeDispatchState(ctx, scope.tx, candidate.managerID, false)
		if err == nil && manager.allows(scope.workspaceID) {
			s = candidate
			break
		}
	}
	if s == nil {
		return "", ErrAuthorPolicy
	}
	id := NewID()
	payload := struct {
		ID           string `json:"requestId"`
		Instructions string `json:"instructions"`
		Input        any    `json:"input"`
	}{id, instructions, input}
	frame := NewEnvelope("agent.intent", s.managerID, "", "", payload)
	if len(frame.Payload) > 256<<10 {
		return "", ErrAuthorPolicy
	}
	ch := make(chan string, 1)
	b.mu.Lock()
	if b.sessions[s.managerID] != s || len(b.pending) >= 16 {
		b.mu.Unlock()
		return "", ErrAuthorPolicy
	}
	b.pending[id] = intentReply{s, ch}
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.pending, id)
		b.mu.Unlock()
	}()
	if err := s.peer.Send(frame); err != nil {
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

func (e *Engine) HandleIntentResult(s *Session, m Envelope) error {
	if ValidateEnvelope(m) != nil || m.Type != "agent.intent_result" || m.ManagerID != s.managerID || m.RunID != "" || m.AttemptID != "" || !s.authorIntent {
		return ErrInvalid
	}
	var result struct {
		ID    string `json:"requestId"`
		Reply string `json:"reply"`
	}
	if len(m.Payload) > 512 || decodeManagementJSON(m.Payload, &result) != nil || !ValidID(result.ID) || result.Reply == "" || len(result.Reply) > 64 {
		return ErrInvalid
	}
	b := &e.intents
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.sessions[s.managerID] != s {
		return ErrConflict
	}
	if pending, ok := b.pending[result.ID]; ok {
		if pending.session != s {
			return ErrConflict
		}
		delete(b.pending, result.ID)
		pending.ch <- result.Reply
	}
	return nil
}
