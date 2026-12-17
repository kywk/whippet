package corgi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
)

func (e *ProjectUnavailableError) Unwrap() error { return e.Cause }
func (e *AgentUnavailableError) Unwrap() error   { return e.Cause }

func (a *AgentClient) options(opts []CallOption) callOptions {
	co := applyCallOptions(opts)
	co.project = a.project
	co.alias = a.alias
	return co
}

func (p *Project) guard(alias string) error {
	p.c.mu.Lock()
	defer p.c.mu.Unlock()
	p = p.root()
	p.expire()
	return p.check(alias)
}

func (co callOptions) guard() error {
	if co.project == nil && co.connection == nil {
		return nil
	}
	if co.tokenProvider != nil {
		return errors.New("corgi: cannot override connection credentials")
	}
	if co.project != nil {
		if co.native != nil {
			return co.native.guard(co.project)
		}
		if co.existing {
			return co.project.guardExisting()
		}
		return co.project.guard(co.alias)
	}
	c := co.connection
	c.mu.Lock()
	defer c.mu.Unlock()
	c.expireKey()
	if c.invalid || c.closed {
		return errors.New("corgi: connection closed or key invalid")
	}
	return nil
}

func (co callOptions) rejection(api *APIError) error {
	if co.project == nil {
		if co.connection != nil && api.StatusCode == 401 {
			c := co.connection
			c.mu.Lock()
			c.invalidate("key_invalid")
			c.mu.Unlock()
		}
		return nil
	}
	p := co.project
	p.c.mu.Lock()
	defer p.c.mu.Unlock()
	p = p.root()
	if co.existing && api.Code == "action_denied" {
		return nil
	}
	if m := co.native; m != nil && m.view != nil && api.StatusCode != 401 && api.Code != "project_inaccessible" && api.Code != "project_archived" && api.Code != "project_suspended" {
		st := m.view.statuses[m.Name]
		if st.BindingID != m.BindingID || st.BindingRevision != m.BindingRevision {
			return nil
		}
		if m.view != p.activeProjection(m.Name) {
			if bindingRejected(api) {
				st.block(api.Code)
				m.view.statuses[m.Name] = st
				p.epoch++
			}
			return nil
		}
	}
	if !p.reject(api, co.alias) {
		return nil
	}
	if p.state.State != Available {
		return &ProjectUnavailableError{Status: p.state, Cause: api}
	}
	return &AgentUnavailableError{Status: effective(p.state, p.targets[co.alias], co.alias).clone(), Cause: api}
}

// List returns authorized projects without opening them.
func (ps Projects) List(ctx context.Context, cursor string) (*ProjectPage, error) {
	endpoint := ps.c.client.baseURL + "/v1/projects"
	if cursor != "" {
		endpoint += "?cursor=" + url.QueryEscape(cursor)
	}
	var page ProjectPage
	err := ps.c.get(ctx, endpoint, &page, callOptions{connection: ps.c})
	return &page, err
}
func (p *Project) Info(ctx context.Context) (*ProjectInfo, error) {
	if err := p.guardExisting(); err != nil {
		return nil, err
	}
	var info ProjectInfo
	if err := p.c.get(ctx, p.base(), &info, callOptions{project: p, existing: true}); err != nil {
		return nil, err
	}
	if info.ID != p.Status().ProjectID {
		return nil, invalidResponse
	}
	return &info, nil
}
func (c *Connection) get(ctx context.Context, endpoint string, out any, co callOptions) error {
	data, _, err := c.client.doBuffered(ctx, http.MethodGet, endpoint, nil, http.Header{"Accept": {MediaTypeJSON}}, true, co)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}

func (a *AgentClient) guard(existing bool) error {
	if !validSegment(a.alias) {
		return &AgentUnavailableError{Status: a.Status()}
	}
	if existing {
		return a.project.guardExisting()
	}
	return a.project.guard(a.alias)
}

// Existing tasks remain readable and cancellable through suspension. The
// Gateway checks ownership and the action for each request.
func (p *Project) guardExisting() error {
	s := p.Status()
	if s.State == Available || s.State == Suspended {
		return nil
	}
	return &ProjectUnavailableError{Status: s}
}
func (a *AgentClient) existingOptions(opts []CallOption) callOptions {
	co := a.options(opts)
	co.existing = true
	return co
}

func (p *Project) guardDiscovery() error {
	p.c.mu.Lock()
	defer p.c.mu.Unlock()
	p = p.root()
	p.expire()
	if err := p.check(""); err != nil {
		return err
	}
	if !p.discover {
		return denied("permission_denied")
	}
	return nil
}
