package corgi

import (
	"context"
	"maps"
	"slices"
)

type ReloadMode string

const (
	WhenApproved ReloadMode = "when-approved"
	Immediate    ReloadMode = "immediate"
)

// Diff lists requirement names in declaration order. A resource change may
// alter the effective version without changing the individual requirement hash.
type Diff struct {
	Before, After           string
	Added, Changed, Removed []string
	ResourcesChanged        bool
}

func manifestDiff(before, after Manifest) Diff {
	d := Diff{Before: before.ManifestHash, After: after.ManifestHash, ResourcesChanged: !slices.Equal(before.Resources, after.Resources)}
	old := map[string]string{}
	for _, a := range before.Agents {
		old[a.Name] = a.RequirementHash
	}
	for _, a := range after.Agents {
		if hash, ok := old[a.Name]; !ok {
			d.Added = append(d.Added, a.Name)
		} else if hash != a.RequirementHash {
			d.Changed = append(d.Changed, a.Name)
		}
		delete(old, a.Name)
	}
	for _, a := range before.Agents {
		if _, ok := old[a.Name]; ok {
			d.Removed = append(d.Removed, a.Name)
		}
	}
	return d
}

// A projection is retained only while a requirement or unfinished task uses it.
// Access is serialized by the connection mutex.
type projection struct {
	declaration declaration
	statuses    map[string]Status
	revision    int64
}

func (c *Connection) ReloadManifest(ctx context.Context, input ManifestInput, mode ReloadMode) (Diff, error) {
	p := c.Project("")
	if p == nil {
		return Diff{}, configError("invalid_request", "select one project")
	}
	return p.ReloadManifest(ctx, input, mode)
}

// ReloadManifest validates before changing the generation. Once admitted,
// immediate never falls back, even when the new comparison fails.
func (p *Project) ReloadManifest(ctx context.Context, input ManifestInput, mode ReloadMode) (Diff, error) {
	if ctx.Err() != nil {
		return Diff{}, ctx.Err()
	}
	if mode == "" {
		mode = WhenApproved
	}
	if mode != Immediate && mode != WhenApproved {
		return Diff{}, configError("invalid_request", "invalid reload mode")
	}
	ds, err := declarations(Options{Manifest: &input}, false)
	if err != nil {
		return Diff{}, err
	}
	d := ds[0]
	c := p.c
	c.mu.Lock()
	p = p.root()
	p.expire()
	if ctx.Err() != nil {
		c.mu.Unlock()
		return Diff{}, ctx.Err()
	}
	if p.ctx.Err() != nil {
		err = p.check("")
		c.mu.Unlock()
		if err == nil {
			err = context.Canceled
		}
		return Diff{}, err
	}
	if c.refs[d.ref] != p || d.slug != "" && c.refs[d.slug] != p {
		c.mu.Unlock()
		return Diff{}, configError("invalid_request", "project and manifest disagree")
	}
	if id, ok := d.manifest.wire["accessClient"]; ok && p.accessClient != "" && id != p.accessClient {
		c.mu.Unlock()
		return Diff{}, denied("access_client_mismatch")
	}
	old := p.declaration
	d.mode, d.period = old.mode, old.period
	if old.source == "hybrid" {
		d.source = "hybrid"
		d.body, err = d.handshakeBody(d.ref)
		if err != nil {
			c.mu.Unlock()
			return Diff{}, err
		}
	}
	diff := manifestDiff(old.manifest, d.manifest)
	keep := map[string]*projection{}
	targets := map[string]Status{}
	if mode == WhenApproved {
		for _, a := range d.manifest.Agents {
			prior := p.targets[a.Name]
			if prior.Enabled && prior.BindingID != "" {
				keep[a.Name] = p.activeProjection(a.Name)
				prior.PendingApproval = true
				prior.DesiredRevision = 0
				prior.DesiredManifestHash = d.manifest.ManifestHash
				targets[a.Name] = prior
			}
		}
	}
	p.cancel()
	p.ctx, p.cancel = context.WithCancel(c.ctx)
	p.epoch++
	p.flight = nil
	p.tag = ""
	p.declaration = d
	p.current = &projection{declaration: d}
	p.held = keep
	p.loading = true
	p.verifyReload = false
	p.cursor = 0
	p.transition(p.state, targets)
	f := p.launchWith(ctx)
	c.mu.Unlock()
	select {
	case <-ctx.Done():
		return diff, ctx.Err()
	case <-f.done:
		return diff, f.err
	}
}

func (p *Project) activeProjection(name string) *projection {
	if v := p.held[name]; v != nil {
		return v
	}
	return p.current
}

// Query accepts a single manifestHash. Rotate live projections within the
// same project schedule, always starting with the desired projection.
func (p *Project) nextProjection() *projection {
	if p.loading || p.result == nil {
		return p.current
	}
	live := map[string]*projection{}
	add := func(v *projection) {
		if v != nil && v != p.current {
			live[v.declaration.manifest.ManifestHash] = v
		}
	}
	for _, v := range p.held {
		add(v)
	}
	for _, pin := range p.tasks {
		add(pin.view)
	}
	if len(live) == 0 {
		return p.current
	}
	keys := slices.Sorted(maps.Keys(live))
	i := p.cursor % (1 + len(keys))
	p.cursor++
	if i == 0 {
		return p.current
	}
	return live[keys[i-1]]
}

func (p *Project) combine() map[string]Status {
	targets := maps.Clone(p.current.statuses)
	if targets == nil {
		targets = map[string]Status{}
	}
	for name, held := range p.held {
		desired := targets[name]
		prior := held.statuses[name]
		if desired.approved() ||
			desired.Reason == "permission_denied" || desired.Reason == "resource_revoked" || desired.Reason == "binding_disabled" ||
			prior.BindingID == "" || prior.BindingID != p.targets[name].BindingID || prior.BindingRevision != p.targets[name].BindingRevision {
			delete(p.held, name)
			continue
		}
		prior.DesiredManifestHash = p.declaration.manifest.ManifestHash
		prior.DesiredRevision = desired.DesiredRevision
		prior.Registration = desired.Registration
		prior.PendingApproval = desired.Registration != "rejected" && desired.Registration != "changes_requested"
		prior.DesiredReason = desired.Reason
		targets[name] = prior
	}
	return targets
}

func (s Status) approved() bool {
	return s.Enabled && !s.PendingApproval && (s.Registration == "" || s.Registration == "enabled") &&
		s.ActiveRevision == s.BindingRevision && s.DesiredRevision == s.BindingRevision
}
