package corgi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math/rand/v2"
	"net/http"
	"regexp"
	"slices"
	"sync"
	"time"
)

var appLabel = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
var processInstance = sync.OnceValues(generateUUIDv4)

func profile(name string) time.Duration {
	switch name {
	case "realtime":
		return 5 * time.Second
	case "", "standard":
		return 10 * time.Second
	case "background":
		return 30 * time.Second
	}
	return 0
}
func connectionTTL(period, minimum time.Duration) time.Duration {
	return max(30*time.Second, max(period*11/10, minimum)+6*time.Second)
}

// Translate server deadlines once, retaining the local monotonic clock.
type timing struct{ start, end, date time.Time }

func newTiming(start time.Time, h http.Header) timing {
	date, _ := http.ParseTime(h.Get("Date"))
	return timing{start, time.Now(), date}
}
func (t timing) deadline(at time.Time) time.Time {
	if t.date.IsZero() {
		return t.start.Add(at.Sub(t.end))
	}
	return t.start.Add(at.Sub(t.date))
}

type flight struct {
	done chan struct{}
	err  error
}

func (p *Project) launch() *flight { return p.launchWith(nil) }
func (p *Project) launchWith(caller context.Context) *flight {
	if p.flight != nil {
		return p.flight
	}
	if p.timer != nil {
		p.timer.Stop()
	}
	f := &flight{done: make(chan struct{})}
	p.flight = f
	view := p.nextProjection()
	d := view.declaration
	tag := p.tag
	if view != p.current {
		tag = ""
	}
	ctx := p.ctx
	id := p.id
	initial := p.result == nil || p.loading
	verifyOnly := p.verifyReload
	epoch := p.epoch
	p.c.childRead++
	read := p.c.childRead
	go func() {
		defer close(f.done)
		var item ProjectResult
		var clock timing
		var nextTag string
		var unchanged bool
		var err error
		var supplement *SDKError
		if initial {
			request, cancel := context.WithCancel(ctx)
			defer cancel()
			if caller != nil {
				stop := context.AfterFunc(caller, cancel)
				defer stop()
			}
			var h PlanResult
			h, err = p.c.compare(request, d, p.c.opts.MaxAttempts)
			if err == nil {
				item = h.Projects[0]
				clock = h.timing
				err = p.bind(request, d, item)
				if err == nil && !verifyOnly {
					err = p.c.submit(request, d, &item, false)
					if errors.As(err, &supplement) && supplement.Category != "AuthenticationError" && supplement.Code == "permission_denied" {
						item.Errors = append(item.Errors, *supplement)
						err = nil
					}
				}
			}
		} else if d.source == "manifest" && len(d.manifest.Agents) == 0 {
			// Query requires at least one selector. A resource-only manifest
			// cannot be widened to discovery. Compare without submitting.
			var h PlanResult
			h, err = p.c.compare(ctx, d, 1)
			if err == nil {
				item = h.Projects[0]
				clock = h.timing
			}
		} else {
			item, clock, nextTag, unchanged, err = p.fetch(ctx, id, d, tag)
		}
		c := p.c
		c.mu.Lock()
		defer c.mu.Unlock()
		if p.flight != f || ctx.Err() != nil {
			f.err = context.Canceled
			return
		}
		p.flight = nil
		p.expire()
		if ctx.Err() != nil {
			f.err = ctx.Err()
			return
		}
		if caller != nil && caller.Err() != nil && err != nil {
			// Never retry a canceled registration. Recovery may only compare.
			p.verifyReload = true
		}
		if epoch != p.epoch {
			f.err = versionConflict()
			p.schedule(nil)
			return
		}
		if err == nil {
			if unchanged {
				if tag == "" || p.tag != tag || nextTag != tag {
					err = invalidHandshake()
				} else {
					p.connected(clock.end, p.state, p.targets)
				}
			} else {
				err = p.publish(item, view, clock, initial)
				if err == nil {
					if view == p.current {
						p.tag = nextTag
						if p.result.ParentProjectID != nil {
							p.childRead = max(p.childRead, read)
						}
					}
					for _, s := range p.targets {
						if s.valid.IsZero() || s.health.IsZero() {
							p.tag = ""
							break
						}
					}
					if supplement != nil {
						p.problem = supplement
					}
				}
			}
		}
		f.err = err
		if err != nil {
			p.failed(err)
		}
		if ctx.Err() == nil {
			p.schedule(err)
		}
	}()
	return f
}

func (p *Project) bind(ctx context.Context, d declaration, item ProjectResult) error {
	c := p.c
	c.mu.Lock()
	defer c.mu.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if p.id != "" && p.id != item.ID || p.accessClient != "" && p.accessClient != item.AccessClient {
		return denied("access_client_mismatch")
	}
	if d.external != "" {
		if parent := c.refs[d.parent]; parent != nil && parent.id != "" && (parent.id != *item.ParentProjectID || parent.accessClient != item.AccessClient) {
			return denied("access_client_mismatch")
		}
	}
	if other := c.refs[item.ID]; other != nil && other != p {
		if d.external != "" && other.declaration.external != "" && d.external != other.declaration.external {
			return invalidHandshake()
		}
		if other.accessClient != "" && other.accessClient != item.AccessClient {
			return denied("access_client_mismatch")
		}
		if other.result != nil && item.ParentProjectID != nil && (other.result.ParentProjectID == nil || *other.result.ParentProjectID != *item.ParentProjectID) {
			return invalidHandshake()
		}
		if d.source != other.declaration.source || d.manifest.ManifestHash != other.declaration.manifest.ManifestHash || d.mode != other.declaration.mode || d.period != other.declaration.period {
			return versionConflict()
		}
		if other.id == item.ID {
			p.mergeInto(other)
			return context.Canceled
		}
		other.mergeInto(p)
	}
	p.id, p.accessClient = item.ID, item.AccessClient
	c.refs[item.ID] = p
	if item.Slug != nil && c.refs[*item.Slug] == nil {
		c.refs[*item.Slug] = p
	}
	return nil
}

func (p *Project) schedule(err error) {
	delay := p.declaration.period
	floor := p.minimum
	if err != nil {
		p.backoff = min(max(p.c.opts.InitialBackoff, 2*p.backoff), p.c.opts.MaxBackoff)
		delay = p.backoff
		var e *SDKError
		if errors.As(err, &e) {
			floor = max(floor, seconds(e.RetryAfter))
		}
	} else {
		p.backoff = 0
	}
	delay = time.Duration(float64(delay) * (0.9 + rand.Float64()*0.2))
	if err != nil {
		delay = min(delay, p.c.opts.MaxBackoff)
	}
	p.notBefore = time.Now().Add(floor)
	ctx := p.ctx
	var timer *time.Timer
	timer = time.AfterFunc(max(floor, delay), func() {
		p.c.mu.Lock()
		defer p.c.mu.Unlock()
		if ctx.Err() == nil && timer == p.timer {
			p.launch()
		}
	})
	p.timer = timer
}
func seconds(n int) time.Duration {
	return time.Duration(min(int64(max(n, 0)), int64SecondsLimit)) * time.Second
}

const int64SecondsLimit = 9223372036

func (p *Project) failed(err error) {
	var e *SDKError
	if !errors.As(err, &e) {
		e = &SDKError{Category: "TransportError", Code: "transport_error", Retryable: true}
	}
	p.tag = ""
	if e.Code == "project_archived" {
		p.stop(Archived, e.Code)
		return
	}
	fatal := e.Category == "AuthenticationError" || e.Category == "AuthorizationError" || e.Category == "VersionConflictError"
	if e.Code != "project_suspended" && (fatal || p.result == nil && !e.Retryable && e.Category != "TransportError") {
		p.controlFailure(e)
		return
	}
	p.problem = e
	s := p.state
	if s.Connection != Disconnected {
		s.Connection = Degraded
	}
	if e.Code == "project_suspended" {
		s.State = Suspended
		s.Enabled = false
		s.Reason = e.Code
		p.transition(s, nil)
		return
	}
	if p.result == nil {
		s.Connection = Disconnected
		s.Reason = e.Code
	}
	p.transition(s, p.targets)
}

func (p *Project) connected(at time.Time, s Status, targets map[string]Status) {
	p.problem = nil
	p.disconnect = at.Add(connectionTTL(p.declaration.period, p.minimum))
	s.Connection = Connected
	p.transition(s, targets)
	p.expire()
}

func (p *Project) publish(item ProjectResult, view *projection, clock timing, initial bool) error {
	d := view.declaration
	if item.ID != p.id || item.AccessClient != p.accessClient {
		return denied("access_client_mismatch")
	}
	if item.Revision < 1 || item.Agents == nil || item.ServerMinInterval < 0 || item.ServerMinInterval > int64SecondsLimit-6 {
		return invalidHandshake()
	}
	if !initial {
		if item.Revision < view.revision || item.Revision < p.state.Revision {
			return invalidHandshake()
		}
		if err := d.normalize(&item); err != nil {
			return err
		}
		if item.Revision == view.revision {
			for _, a := range item.Agents {
				if !a.ObservedAt.IsZero() && a.ObservedAt.Before(view.statuses[a.Name].ObservedAt) {
					return invalidHandshake()
				}
			}
		}
		next := *p.result
		next.Agents, next.Revision, next.Available, next.ServerMinInterval = item.Agents, item.Revision, item.Available, item.ServerMinInterval
		item = next
	}
	if view == p.current {
		p.result = &item
		p.loading = false
		p.minimum = time.Duration(item.ServerMinInterval) * time.Second
	} else {
		p.minimum = max(p.minimum, time.Duration(item.ServerMinInterval)*time.Second)
	}
	p.discover = slices.Contains(item.Permissions.Actions, "discover")
	s := Status{ProjectID: p.id, State: Available, Enabled: item.Available, Revision: item.Revision, ObservedAt: clock.end}
	if !s.Enabled {
		s.State = Unavailable
		s.Reason = "project_unavailable"
	}
	view.revision = item.Revision
	view.statuses = map[string]Status{}
	for _, a := range item.Agents {
		st := p.projectAgent(a, clock)
		st.Revision = item.Revision
		st.ManifestHash = d.manifest.ManifestHash
		st.DesiredManifestHash = st.ManifestHash
		view.statuses[a.Name] = st
	}
	targets := p.combine()
	if item.ParentProjectID != nil {
		// A task remains readable, but its former binding cannot resume it.
		for id, pin := range p.tasks {
			if st := targets[pin.name]; st.BindingID != pin.bindingID || st.BindingRevision != pin.revision {
				delete(p.tasks, id)
			}
		}
	}
	for name, st := range targets {
		targets[name] = st.at(time.Now())
	}
	p.connected(clock.end, s, targets)
	return nil
}

func (p *Project) projectAgent(a AgentStatus, t timing) Status {
	s := Status{
		ProjectID: p.id, Name: a.Name, Alias: a.Name, Kind: "agent", State: Unavailable,
		Enabled: a.Enabled, Online: a.Online, Reason: a.Reason, Revision: p.result.Revision,
		Registration: a.Registration, BindingID: a.BindingID, BindingRevision: a.BindingRevision,
		ActiveRevision: a.ActiveRevision, DesiredRevision: a.DesiredRevision, PendingApproval: a.PendingApproval,
		ObservedAt: a.ObservedAt, LastOnlineAt: a.LastOnlineAt, OnlineValidUntil: a.OnlineValidUntil,
		StatusValidUntil: a.StatusValidUntil, AllowQueue: a.AllowQueue && !p.c.opts.RequireOnline,
		Error: a.Error, Capabilities: a.Capabilities, ManifestHash: p.declaration.manifest.ManifestHash,
	}
	if s.Online != "online" && s.Online != "offline" {
		s.Online = "unknown"
	}
	if s.ActiveRevision == 0 && a.Enabled {
		s.ActiveRevision = a.BindingRevision
	}
	if s.DesiredRevision == 0 {
		s.DesiredRevision = a.BindingRevision
	}
	if !a.ObservedAt.IsZero() {
		sample := a.ObservedAt
		if a.Online == "online" && !a.LastOnlineAt.IsZero() {
			sample = earlier(sample, a.LastOnlineAt)
		}
		s.health = t.deadline(earlier(a.OnlineValidUntil, sample.Add(30*time.Second)))
		s.valid = earlier(t.deadline(earlier(a.StatusValidUntil, a.ObservedAt.Add(p.c.opts.SnapshotTTL))), t.start.Add(p.c.opts.SnapshotTTL))
		s.health = earlier(s.health, t.start.Add(30*time.Second))
	}
	if a.Available && a.Error == nil && s.approved() {
		if slices.Contains(p.result.Permissions.Actions, "invoke") || slices.Contains(p.result.Permissions.Actions, "resume") {
			s.State = Available
			s.Available = true
			s.Ready = a.Ready
		} else {
			s.Reason = "permission_denied"
		}
	} else if s.Reason == "" {
		s.Reason = a.Registration
		if s.Reason == "" || s.Reason == "enabled" {
			s.Reason = "unassigned"
		}
	}
	return s.at(time.Now())
}
func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func (p *Project) fetch(parent context.Context, id string, d declaration, tag string) (ProjectResult, timing, string, bool, error) {
	var item ProjectResult
	ctx, cancel := context.WithTimeout(parent, p.c.opts.CheckTimeout)
	defer cancel()
	method, path := http.MethodGet, p.c.client.baseURL+"/v1/projects/"+id+"/availability"
	h := http.Header{"Accept": {MediaTypeJSON}}
	var body []byte
	if len(d.manifest.Agents) > 0 {
		method = http.MethodPost
		path += "/query"
		h.Set("Content-Type", MediaTypeJSON)
		selectors := []crObject{}
		for i, agent := range d.manifest.Agents {
			a := array(d.manifest.wire, "agents")[i].(crObject)
			sel := crObject{"name": agent.Name, "requirementHash": agent.RequirementHash}
			if v, ok := a["bindingId"]; ok {
				sel["bindingId"] = v
				sel["bindingRevision"] = a["bindingRevision"]
			}
			selectors = append(selectors, sel)
		}
		body, _ = json.Marshal(crObject{"manifestHash": d.manifest.ManifestHash, "agents": selectors, "includeDiscovered": d.source == "hybrid"})
	} else if tag != "" {
		h.Set("If-None-Match", tag)
	}
	if p.c.instance != "" {
		for k, v := range map[string]string{"Instance-Id": p.c.instance, "Sdk-Language": "go", "Sdk-Version": "1.0", "App-Name": p.c.opts.AppName, "App-Version": p.c.opts.AppVersion, "Manifest-Hash": d.manifest.ManifestHash} {
			if v != "" {
				h.Set("Corgi-"+k, v)
			}
		}
	}
	req, err := p.c.client.buildRequest(ctx, method, path, body, h, callOptions{})
	if err != nil {
		return item, timing{}, "", false, err
	}
	start := time.Now()
	resp, err := p.c.client.httpClient.Do(req)
	if err != nil {
		return item, timing{}, "", false, controlError(ctx, err, "HandshakeError")
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	clock := newTiming(start, resp.Header)
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		return item, clock, "", false, controlError(ctx, err, "HandshakeError")
	}
	next := resp.Header.Get("ETag")
	if resp.StatusCode == 304 && method == "GET" && len(raw) == 0 && !clock.date.IsZero() {
		return item, clock, next, true, nil
	}
	if resp.StatusCode != 200 {
		problem := controlError(ctx, ParseAPIError(resp, raw), "HandshakeError")
		if (resp.StatusCode == 403 || resp.StatusCode == 404) && problem.Category != "AuthenticationError" {
			problem.Category = "AuthorizationError"
		}
		return item, clock, "", false, problem
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if _, err := jsonTree(decoder, 0); err != nil || json.Unmarshal(raw, &item) != nil || clock.date.IsZero() {
		return item, clock, "", false, invalidHandshake()
	}
	if method == "GET" && next == "" {
		return item, clock, "", false, invalidHandshake()
	}
	if method == "POST" {
		next = ""
	}
	return item, clock, next, false, nil
}

func (p *Project) Refresh(ctx context.Context) error {
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		p.c.mu.Lock()
		p = p.root()
		p.expire()
		if p.ctx.Err() != nil {
			err := p.check("")
			if err == nil {
				err = p.ctx.Err()
			}
			p.c.mu.Unlock()
			return err
		}
		if delay := time.Until(p.notBefore); p.flight == nil && delay > 0 {
			done := p.ctx.Done()
			p.c.mu.Unlock()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-done:
			case <-time.After(delay):
			}
			continue
		}
		f := p.launch()
		p.c.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-f.done:
			p.c.mu.Lock()
			merged := p.canonical != nil
			p.c.mu.Unlock()
			if !merged {
				return f.err
			}
		}
	}
}
func (c *Connection) Refresh(ctx context.Context) error {
	c.mu.Lock()
	ps := c.projects()
	c.mu.Unlock()
	errs := make(chan error, len(ps))
	for _, p := range ps {
		go func() { errs <- p.Refresh(ctx) }()
	}
	var err error
	for range ps {
		err = errors.Join(err, <-errs)
	}
	return err
}
func (a *AgentClient) Refresh(ctx context.Context) error {
	if a.project == nil {
		return configError("invalid_request", "no Corgi project")
	}
	return a.project.Refresh(ctx)
}
