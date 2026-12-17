package corgi

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"time"
)

type State string

const (
	Connected    State = "CONNECTED"
	Degraded     State = "DEGRADED"
	Disconnected State = "DISCONNECTED"
	Initializing State = "INITIALIZING"
	Handshaking  State = "HANDSHAKING"
	Available    State = "AVAILABLE"
	Unavailable  State = "UNAVAILABLE"
	Suspended    State = "SUSPENDED"
	Unauthorized State = "UNAUTHORIZED"
	Archived     State = "ARCHIVED"
	Closed       State = "CLOSED"
)

type Status struct {
	DesiredManifestHash, DesiredReason               string
	Registration, BindingID                          string
	BindingRevision                                  int64
	Connection                                       State
	Name, Online, ManifestHash                       string
	Available, Ready, AllowQueue, PendingApproval    bool
	LastOnlineAt, OnlineValidUntil, StatusValidUntil time.Time
	ActiveRevision, DesiredRevision                  int64
	Error                                            *SDKError
	Capabilities                                     Capabilities
	UnavailableAgents, UnreadyAgents                 []string
	health, valid                                    time.Time
	ProjectID, Alias, Kind                           string
	State                                            State
	Enabled                                          bool
	Reason                                           string
	Revision                                         int64
	ObservedAt                                       time.Time
}
type StatusEvent struct {
	Type, ProjectID, Alias string
	Before, After          Status
	Reason                 string
	Revision               int64
	ObservedAt             time.Time
}
type ProjectUnavailableError struct {
	Status Status
	Cause  error
}

func (e *ProjectUnavailableError) Error() string {
	return fmt.Sprintf("corgi: project %s %s (%s)", e.Status.ProjectID, e.Status.State, e.Status.Reason)
}

type AgentUnavailableError struct {
	Status Status
	Cause  error
}

func (e *AgentUnavailableError) Error() string {
	return fmt.Sprintf("corgi: target %s unavailable (%s)", e.Status.Alias, e.Status.Reason)
}

// Each subscriber drains its own ordered queue outside the state lock.
type listener struct {
	queue  []StatusEvent
	wake   chan struct{}
	active bool
}

func (l *listener) stop() { l.active = false; l.queue = nil; close(l.wake) }

// Subscribe returns an idempotent unsubscribe function. Callbacks run in order per listener.
func (c *Connection) Subscribe(fn func(StatusEvent)) func() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || fn == nil {
		return func() {}
	}
	l := &listener{wake: make(chan struct{}, 1), active: true}
	c.listeners[l] = true
	go func() {
		for range l.wake {
			for {
				c.mu.Lock()
				if len(l.queue) == 0 {
					c.mu.Unlock()
					break
				}
				event := l.queue[0]
				l.queue = l.queue[1:]
				c.mu.Unlock()
				func() { defer func() { recover() }(); fn(event) }()
			}
		}
	}()
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if l.active {
			delete(c.listeners, l)
			l.stop()
		}
	}
}

type Capabilities []string
type AgentInfo = Status

func (s Status) clone() Status {
	s.Error = s.Error.clone()
	s.Capabilities = slices.Clone(s.Capabilities)
	return s
}

func (s Status) at(now time.Time) Status {
	if !now.Before(s.health) {
		s.Online = "unknown"
		s.health = time.Time{}
	}
	if s.Online != "online" {
		s.Ready = false
		if s.Available && !s.AllowQueue {
			s.block("agent_offline")
			if s.Online == "unknown" {
				s.Reason = "online_unknown"
			}
		}
	}
	if !now.Before(s.valid) {
		if s.Available || !s.valid.IsZero() && s.Enabled && s.Error == nil {
			s.block("status_expired")
		}
		s.valid = time.Time{}
	}
	return s
}
func (s *Status) block(reason string) {
	s.State = Unavailable
	s.Available = false
	s.Ready = false
	s.Reason = reason
}
func (p *Project) emit(kind string, b, a Status) {
	for l := range p.c.listeners {
		e := StatusEvent{kind, p.id, a.Alias, b.clone(), a.clone(), a.Reason, p.state.Revision, time.Now()}
		l.queue = append(l.queue, e)
		select {
		case l.wake <- struct{}{}:
		default:
		}
	}
}

func (p *Project) notify(b, a Status) {
	if a.Alias == "" {
		if b.State != a.State || b.Reason != a.Reason || b.Enabled != a.Enabled || b.Connection != a.Connection {
			p.emit("projectStatusChanged", b, a)
		}
		return
	}
	reg := b.DesiredManifestHash != a.DesiredManifestHash || b.DesiredReason != a.DesiredReason || b.Registration != a.Registration || b.PendingApproval != a.PendingApproval || b.DesiredRevision != a.DesiredRevision
	binding := b.BindingID != a.BindingID || b.BindingRevision != a.BindingRevision || b.ActiveRevision != a.ActiveRevision
	if reg || binding || b.State != a.State || b.Reason != a.Reason || b.Enabled != a.Enabled || b.Online != a.Online || b.Ready != a.Ready || b.AllowQueue != a.AllowQueue || !slices.Equal(b.Capabilities, a.Capabilities) {
		p.emit("agentStatusChanged", b, a)
	}
	if reg {
		p.emit("registrationChanged", b, a)
	}
	if binding {
		p.emit("bindingChanged", b, a)
	}
}

func (a *AgentClient) Subscribe(fn func(StatusEvent)) func() {
	if a.project == nil || fn == nil {
		return func() {}
	}
	return a.project.c.Subscribe(func(e StatusEvent) {
		if e.Type != "agentStatusChanged" || e.Alias != a.alias || e.ProjectID != a.project.Status().ProjectID {
			return
		}
		e.Type = "statusChanged"
		fn(e)
		if e.Before.Online != e.After.Online && e.After.Online != "unknown" {
			e.Type = e.After.Online
			fn(e)
		}
		if e.Before.Available != e.After.Available {
			e.Type = "unavailable"
			if e.After.Available {
				e.Type = "available"
			}
			fn(e)
		}
	})
}

func effective(project, target Status, alias string) Status {
	if target.State == "" {
		target = Status{State: Unavailable, Online: "unknown", Reason: "not_ready", Revision: project.Revision}
	}
	target.ProjectID = project.ProjectID
	target.Alias = alias
	target.Name = alias
	target.Connection = project.Connection
	if project.State != Available {
		target.block(project.Reason)
		if project.State == Closed {
			target.State = Closed
		}
	}
	return target
}

func (c *Connection) signal() { close(c.changed); c.changed = make(chan struct{}) }
func (c *Connection) projects() []*Project {
	var projects []*Project
	for _, ref := range slices.Sorted(maps.Keys(c.refs)) {
		p := c.refs[ref]
		if !slices.Contains(projects, p) {
			projects = append(projects, p)
		}
	}
	return projects
}
func (c *Connection) connectionState() State {
	if c.closed {
		return Closed
	}
	if c.invalid {
		return Unauthorized
	}
	states := map[State]bool{}
	for _, p := range c.refs {
		states[p.state.Connection] = true
	}
	if len(states) == 1 {
		for s := range states {
			return s
		}
	}
	if len(states) == 2 && states[Initializing] && states[Connected] {
		return Initializing
	}
	return Degraded
}

// transition publishes all dimensions and re-arms only the earliest expiry.
// All callers hold the connection lock.
func (p *Project) transition(state Status, targets map[string]Status) {
	old, previous := p.state, p.targets
	p.state, p.targets = state, targets
	c := p.c
	c.signal()
	if next := c.connectionState(); next != c.aggregate {
		p.emit("connectionChanged", Status{State: c.aggregate}, Status{State: next, Reason: state.Reason})
		c.aggregate = next
	}
	if len(c.listeners) > 0 {
		p.notify(old, state)
		aliases := maps.Clone(p.known)
		for k := range previous {
			aliases[k] = true
		}
		for k := range targets {
			aliases[k] = true
		}
		for _, k := range slices.Sorted(maps.Keys(aliases)) {
			p.notify(effective(old, previous[k], k), effective(state, targets[k], k))
		}
	}
	if p.expiry != nil {
		p.expiry.Stop()
		p.expiry = nil
	}
	p.nextExpiry = time.Time{}
	if p.ctx.Err() != nil {
		return
	}
	consider := func(d time.Time) {
		if !d.IsZero() && (p.nextExpiry.IsZero() || d.Before(p.nextExpiry)) {
			p.nextExpiry = d
		}
	}
	consider(c.expires)
	consider(p.disconnect)
	for _, s := range targets {
		consider(s.health)
		consider(s.valid)
	}
	if !p.nextExpiry.IsZero() {
		p.expiry = time.AfterFunc(time.Until(p.nextExpiry), func() { c.mu.Lock(); defer c.mu.Unlock(); p.root().expire() })
	}
}
func (p *Project) expire() {
	p.c.expireKey()
	now := time.Now()
	if p.nextExpiry.IsZero() || now.Before(p.nextExpiry) {
		return
	}
	next := p.state
	if !p.disconnect.IsZero() && !now.Before(p.disconnect) {
		next.Connection = Disconnected
		p.disconnect = time.Time{}
	}
	targets := maps.Clone(p.targets)
	for k, s := range targets {
		v := s.at(now)
		if v.valid != s.valid || v.health != s.health {
			p.tag = ""
		}
		targets[k] = v
	}
	p.transition(next, targets)
}
func (p *Project) summary() Status {
	s := p.state.clone()
	s.Available = s.State == Available && !p.loading
	s.Ready = s.Available
	s.Error = p.problem.clone()
	for _, a := range p.declaration.manifest.Agents {
		if !a.Required {
			continue
		}
		st := effective(p.state, p.targets[a.Name], a.Name)
		if !st.Available {
			s.Available = false
			s.UnavailableAgents = append(s.UnavailableAgents, a.Name)
		}
		if !st.Ready {
			s.Ready = false
			s.UnreadyAgents = append(s.UnreadyAgents, a.Name)
		}
	}
	return s
}
func (p *Project) Status() Status {
	p.c.mu.Lock()
	defer p.c.mu.Unlock()
	p = p.root()
	p.expire()
	return p.summary()
}
func (c *Connection) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := Status{Available: true, Ready: true}
	for _, p := range c.projects() {
		p.expire()
		v := p.summary()
		s.Available = s.Available && v.Available
		s.Ready = s.Ready && v.Ready
		if s.Error == nil {
			s.Error = v.Error
		}
		ref := p.id
		if ref == "" {
			ref = p.declaration.ref
		}
		for _, a := range v.UnavailableAgents {
			s.UnavailableAgents = append(s.UnavailableAgents, ref+"/"+a)
		}
		for _, a := range v.UnreadyAgents {
			s.UnreadyAgents = append(s.UnreadyAgents, ref+"/"+a)
		}
	}
	s.State = c.connectionState()
	s.Connection = s.State
	return s
}
func (p *Project) IsAvailable() bool    { return p.Status().Available }
func (p *Project) IsReady() bool        { return p.Status().Ready }
func (c *Connection) IsAvailable() bool { return c.Status().Available }
func (c *Connection) IsReady() bool     { return c.Status().Ready }

func (p *Project) check(alias string) error {
	if p.state.State != Available {
		e := &ProjectUnavailableError{Status: p.state.clone()}
		if p.problem != nil {
			e.Cause = p.problem.clone()
		}
		return e
	}
	if alias != "" {
		s := effective(p.state, p.targets[alias], alias)
		if !s.Available {
			e := &AgentUnavailableError{Status: s.clone()}
			if s.Error != nil {
				e.Cause = s.Error.clone()
			}
			return e
		}
	}
	return nil
}
func (p *Project) condition(alias string, ready bool) (bool, error) {
	p.expire()
	if p.ctx.Err() != nil {
		if err := p.check(""); err != nil {
			return false, nativeError(context.Background(), err)
		}
		return false, p.ctx.Err()
	}
	if p.result == nil || p.loading && (alias == "" || p.held[alias] == nil) {
		return false, nil
	}
	if alias == "" {
		ok := p.state.State == Available
		for _, a := range p.declaration.manifest.Agents {
			if !a.Required {
				continue
			}
			met, err := p.condition(a.Name, ready)
			if err != nil {
				return false, err
			}
			ok = ok && met
		}
		return ok, nil
	}
	s := effective(p.state, p.targets[alias], alias)
	if s.Available && (!ready || s.Ready) {
		return true, nil
	}
	switch s.Reason {
	case "revision_conflict", "rejected", "changes_requested", "revoked", "resource_revoked", "permission_denied", "version_conflict", "binding_conflict", "version_mismatch", "retired":
		return false, nativeError(context.Background(), p.check(alias))
	}
	if s.Reason == "not_ready" && p.declaration.source == "manifest" {
		return false, configError("invalid_request", "unknown requirement")
	}
	return false, nil
}
func (c *Connection) wait(ctx context.Context, p *Project, alias string, ready bool) error {
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		c.mu.Lock()
		ps := c.projects()
		if p != nil {
			ps = []*Project{p.root()}
		}
		ok := true
		var failure error
		for _, q := range ps {
			met, err := q.condition(alias, ready)
			if err != nil {
				failure = err
				break
			}
			ok = ok && met
		}
		ch := c.changed
		c.mu.Unlock()
		if failure != nil || ok {
			return failure
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ch:
		}
	}
}
func (c *Connection) WaitUntilReady(ctx context.Context) error { return c.wait(ctx, nil, "", true) }
func (c *Connection) WaitUntilAvailable(ctx context.Context) error {
	return c.wait(ctx, nil, "", false)
}
func (p *Project) WaitUntilReady(ctx context.Context) error     { return p.c.wait(ctx, p, "", true) }
func (p *Project) WaitUntilAvailable(ctx context.Context) error { return p.c.wait(ctx, p, "", false) }

func (p *Project) Agent(alias string) *AgentClient {
	p.c.mu.Lock()
	defer p.c.mu.Unlock()
	p = p.root()
	if !p.c.closed && agentName.MatchString(alias) {
		p.known[alias] = true
	}
	return &AgentClient{client: p.c.client, project: p, alias: alias}
}
func (a *AgentClient) Status() Status {
	if a.project == nil {
		return Status{State: Available, Enabled: true, Available: true, Ready: true, Online: "unknown"}
	}
	p := a.project
	p.c.mu.Lock()
	defer p.c.mu.Unlock()
	p = p.root()
	p.expire()
	return effective(p.state, p.targets[a.alias], a.alias).clone()
}
func (a *AgentClient) IsAvailable() bool          { return a.Status().Available }
func (a *AgentClient) IsReady() bool              { return a.Status().Ready }
func (a *AgentClient) IsOnline() bool             { return a.Status().Online == "online" }
func (a *AgentClient) Info() AgentInfo            { return a.Status() }
func (a *AgentClient) Capabilities() Capabilities { return a.Status().Capabilities }
func (a *AgentClient) wait(ctx context.Context, ready bool) error {
	if a.project == nil {
		return ctx.Err()
	}
	if !agentName.MatchString(a.alias) {
		return configError("invalid_request", "invalid agent name")
	}
	return a.project.c.wait(ctx, a.project, a.alias, ready)
}
func (a *AgentClient) WaitUntilReady(ctx context.Context) error     { return a.wait(ctx, true) }
func (a *AgentClient) WaitUntilAvailable(ctx context.Context) error { return a.wait(ctx, false) }
func (p *Project) base() string {
	return p.c.client.baseURL + "/v1/projects/" + url.PathEscape(p.Status().ProjectID)
}
