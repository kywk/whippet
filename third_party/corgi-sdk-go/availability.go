package corgi

import (
	"errors"
	"maps"
	"regexp"
)

type ProjectInfo struct {
	ID              string  `json:"id"`
	Name            string  `json:"name"`
	Slug            string  `json:"slug"`
	ParentProjectID *string `json:"parentProjectId"`
}
type ProjectPage struct {
	Items      []ProjectInfo `json:"items"`
	NextCursor string        `json:"next_cursor"`
}

var invalidResponse = errors.New("corgi: invalid availability response")

func (p *Project) controlFailure(err error) {
	if !errors.As(err, &p.problem) {
		p.problem = &SDKError{Category: "HandshakeError", Code: "invalid_response"}
	}
	switch p.problem.Category {
	case "AuthenticationError":
		p.c.invalidate(p.problem.Code)
	case "AuthorizationError":
		p.stop(Unauthorized, p.problem.Code)
	default:
		p.stop(Unavailable, p.problem.Code)
	}
}

var bindingIDPattern = regexp.MustCompile(`^bind_[a-zA-Z0-9_-]{1,123}$`)

func (p *Project) mergeInto(other *Project) {
	p.cancel()
	if p.expiry != nil {
		p.expiry.Stop()
	}
	other.leases += p.leases
	other.persistent = other.persistent || p.persistent
	p.canonical = other
	p.c.signal()
	for ref, v := range p.c.refs {
		if v == p {
			p.c.refs[ref] = other
		}
	}
	maps.Copy(other.known, p.known)
}

// reject applies explicit Gateway decisions only. Task errors do not imply
// that an agent has been disabled.
func (p *Project) reject(e *APIError, alias string) bool {
	if e.StatusCode == 401 {
		p.c.invalidate("key_invalid")
		return true
	}
	if p.state.State == Archived || p.state.State == Unauthorized || p.state.State == Closed {
		return false
	}
	switch {
	case e.StatusCode == 404 && e.Code == "project_inaccessible":
		p.stop(Unauthorized, e.Code)
		return true
	case e.Code == "project_archived":
		p.stop(Archived, e.Code)
		return true
	case e.StatusCode == 403 && e.Code == "project_suspended":
		next := p.state
		next.State = Suspended
		next.Enabled = false
		next.Reason = e.Code
		p.transition(next, nil)
	case alias != "" && bindingRejected(e):
		targets := maps.Clone(p.targets)
		if targets == nil {
			return false
		}
		s := effective(p.state, targets[alias], alias)
		s.block(e.Code)
		s.Online = "unknown"
		if e.Code == "target_disabled" || e.Code == "resource_revoked" || e.Code == "binding_disabled" {
			s.Enabled = false
		}
		targets[alias] = s
		if v := p.activeProjection(alias); v != nil && v.statuses != nil {
			v.statuses[alias] = s
		}
		p.transition(p.state, targets)
	default:
		return false
	}

	p.epoch++
	p.tag = ""
	return true
}

func bindingRejected(e *APIError) bool {
	switch e.Code {
	case "agent_not_configured", "resource_revoked", "binding_disabled", "permission_denied", "revision_conflict", "version_conflict", "version_mismatch", "binding_conflict", "unassigned":
		return true
	case "target_disabled", "action_denied":
		return e.StatusCode == 403
	case "target_inaccessible":
		return e.StatusCode == 404
	}
	return false
}
