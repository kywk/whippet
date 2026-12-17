package author

import (
	"context"
	"database/sql"
	"errors"

	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/corgi"
)

// ErrNoManagedRoute means the workspace role is not served by a direct source
// run by a Manager. The caller may still use another route kind.
var ErrNoManagedRoute = errors.New("no managed route")

// ManagedRoute is a resolved direct source executed by a Manager Worker, or an
// external source whose Agent pulls the task (instance-bound when delegated).
type ManagedRoute struct {
	Snapshot agentaccess.RouteSnapshot
	// Engine is the harness engine (builtin, vercel or pi) of the source version.
	Engine string
}

// ManagedAuthor resolves and records the managed path. It never calls Corgi.
type ManagedAuthor interface {
	// Resolve returns ok=false with an ErrNoManagedRoute-wrapping error when
	// the role is unassigned or served by another kind of source.
	Resolve(ctx context.Context, tx *sql.Tx, workspace string, role agentaccess.Role, stage agentaccess.Stage) (ManagedRoute, bool, error)
	// Record stores the route snapshot with the Run and the frozen Worker overlay.
	Record(ctx context.Context, tx *sql.Tx, runID string, route ManagedRoute, digest string, overlay *GatewayAuthorSnapshot) error
}

// Admission is the outcome of route admission for one author Run.
type Admission struct {
	corgi   *corgi.Admission
	managed *ManagedRoute
}

func (a *Admission) Managed() bool { return a != nil && a.managed != nil }

// roleStage maps a skill onto the business role and the execution stage used
// to resolve its route.
func roleStage(skill string) (agentaccess.Role, agentaccess.Stage) {
	switch skill {
	case "workspace-author":
		return agentaccess.RoleWorkspaceSetup, "explore"
	case "module-authoring":
		return agentaccess.RoleQAAuthor, "module_trial"
	case "usecase-planner":
		return agentaccess.RoleQAAuthor, "usecase_integration"
	case "acceptance-summary":
		return agentaccess.RoleQAAuthor, "usecase_integration"
	default:
		return agentaccess.RoleQAAuthor, "script_trial"
	}
}

// admitAuthor resolves the managed route first. Corgi is consulted only when
// no managed route exists, and its absence never hides a clearer route error.
func (p *Service[R]) admitAuthor(ctx context.Context, tx *sql.Tx, workspace, actor, skill string) (*Admission, error) {
	var routeErr error
	if p.managed != nil {
		role, stage := roleStage(skill)
		route, ok, err := p.managed.Resolve(ctx, tx, workspace, role, stage)
		switch {
		case err == nil && ok:
			return &Admission{managed: &route}, nil
		case err != nil && !errors.Is(err, ErrNoManagedRoute):
			return nil, err
		default:
			routeErr = err
		}
	}
	admission, err := p.gateway.AdmitAuthor(ctx, tx, workspace, actor)
	if err != nil {
		if routeErr != nil && errors.Is(err, corgi.ErrUnavailable) {
			return nil, routeErr
		}
		return nil, err
	}
	return &Admission{corgi: admission}, nil
}

// SaveGatewayAuthor persists the route of a freshly inserted author Run.
func (p *Service[R]) SaveGatewayAuthor(ctx context.Context, tx *sql.Tx, admission *Admission, runID, workspace string, input AuthorInput) error {
	if admission == nil {
		return corgi.ErrUnavailable
	}
	if admission.managed == nil {
		return p.saveCorgiAuthor(ctx, tx, admission.corgi, runID, workspace, input)
	}
	route := *admission.managed
	if route.Snapshot.SourceKind == agentaccess.KindExternal || route.Snapshot.SourceKind == agentaccess.KindCorgi {
		// Remote authoring: the Agent pulls the fixed task (MCP task_claim or a
		// Bridge claim), or the Corgi dispatcher sends it to the workspace's
		// subproject; no Manager harness or model runtime is involved.
		if input.Budget == nil {
			return ErrSkillUnavailable
		}
		overlay := &GatewayAuthorSnapshot{SourceSHA256: core.ScriptHash(route.Snapshot.SourceID + ":" + core.JSONText(route.Snapshot.SourceVersion) + ":" + string(route.Snapshot.SourceKind))}
		digest := "sha256:" + core.ScriptHash(runID+":"+core.JSONText(input))
		return p.managed.Record(ctx, tx, runID, route, digest, overlay)
	}
	if input.Budget == nil || !ValidAuthorRuntime(input.Runtime) {
		return ErrSkillUnavailable
	}
	if route.Engine != "builtin" && route.Engine != "vercel" && route.Engine != "pi" {
		return ErrSkillUnavailable
	}
	overlay := &GatewayAuthorSnapshot{
		SourceSHA256: core.ScriptHash(route.Snapshot.SourceID + ":" + core.JSONText(route.Snapshot.SourceVersion) + ":" + route.Engine),
		CompanyAgent: &corgi.CompanyAuthorSettings{ID: route.Snapshot.SourceID, Harness: route.Engine},
	}
	digest := "sha256:" + core.ScriptHash(runID+":"+core.JSONText(input))
	return p.managed.Record(ctx, tx, runID, route, digest, overlay)
}
