package assembly

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/corgi"
	"github.com/whippet/whippet/services/server/internal/modelchannel"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

// WithManagedModel enables the managed path for direct sources. router is the
// AA-01 route resolver; a nil router (or a nil vault) leaves every route on the
// legacy Corgi admission. Corgi is never required here.
func (p *services) WithManagedModel(router agentaccess.Router, vault *workspace.SecretVault) *services {
	if router == nil {
		return p
	}
	p.AgentRouter = router
	if vault != nil {
		store := modelchannel.PGStore{DB: p.DB, Keys: vault, ToolLimits: p.managedLimits}
		p.ManagedStore = &store
		p.ManagedRelay = &modelchannel.Relay{Store: store}
	}
	return p
}

// managedLimits freezes the per-attempt ceilings from the author payload.
func (p *services) managedLimits(ctx context.Context, runID string) (modelchannel.Limits, error) {
	payload, _, _, _, err := author.LoadDispatchInput(ctx, p.DB, runID)
	if err != nil {
		return modelchannel.Limits{}, err
	}
	a := rundomain.Assignment{Run: rundomain.Run{Kind: "author"}}
	if err = rundomain.DecodeAssignmentAuthor(&a, string(payload)); err != nil || a.Author == nil || a.Author.Budget == nil {
		return modelchannel.Limits{}, errors.Join(err, core.ErrInvalid)
	}
	b := a.Author.Budget
	return modelchannel.Limits{AllowedTools: a.Author.AllowedTools, MaxModelRequests: b.MaxModelRequests, MaxToolCalls: b.MaxToolCalls, MaxOutputTokens: b.EffectiveMaxOutputTokens()}, nil
}

// managedAuthor adapts the AA-01 Router to the author package.
type managedAuthor struct{ router agentaccess.Router }

func (m managedAuthor) Resolve(ctx context.Context, tx *sql.Tx, workspaceID string, role agentaccess.Role, stage agentaccess.Stage) (author.ManagedRoute, bool, error) {
	snap, err := m.router.ResolveRoute(ctx, tx, agentaccess.RouteRequest{WorkspaceID: workspaceID, Role: role, Stage: stage})
	if err != nil {
		if agentaccess.CodeOf(err) == "not_configured" {
			return author.ManagedRoute{}, false, fmt.Errorf("%w: %w", author.ErrNoManagedRoute, err)
		}
		return author.ManagedRoute{}, false, err
	}
	switch snap.SourceKind {
	case agentaccess.KindExternal:
		// Prefer a paired Bridge individual with an execution policy for this
		// stage (delegated); otherwise the Agent pulls through MCP task_claim.
		if snap.Stage != "" {
			if delegated, ok, derr := m.delegate(ctx, tx, workspaceID, role, stage, snap); derr != nil {
				return author.ManagedRoute{}, false, derr
			} else if ok {
				snap = delegated
			}
		}
		return author.ManagedRoute{Snapshot: snap}, true, nil
	case agentaccess.KindCorgi:
		// Corgi runs in the workspace's own subproject. It never has paired
		// instances, so only a managed snapshot is valid; the Corgi dispatcher sends it.
		if snap.Execution != agentaccess.ExecutionManaged {
			return author.ManagedRoute{}, false, author.ErrNoManagedRoute
		}
		return author.ManagedRoute{Snapshot: snap}, true, nil
	case agentaccess.KindDirect:
		if snap.Execution != agentaccess.ExecutionManaged {
			return author.ManagedRoute{}, false, author.ErrNoManagedRoute
		}
	default:
		return author.ManagedRoute{}, false, author.ErrNoManagedRoute
	}
	var engine sql.NullString
	if err = tx.QueryRowContext(ctx, `SELECT engine FROM agent_source_versions WHERE source_id=$1 AND version=$2`, snap.SourceID, snap.SourceVersion).Scan(&engine); err != nil {
		return author.ManagedRoute{}, false, core.DBError(err)
	}
	return author.ManagedRoute{Snapshot: snap, Engine: engine.String}, true, nil
}

// delegate picks the least busy recently seen instance of the source that the
// workspace, role and stage policy all allow. ok=false leaves the MCP-pull route.
func (m managedAuthor) delegate(ctx context.Context, tx *sql.Tx, workspaceID string, role agentaccess.Role, stage agentaccess.Stage, base agentaccess.RouteSnapshot) (agentaccess.RouteSnapshot, bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT i.id FROM agent_instances i JOIN execution_policies p ON p.instance_id=i.id AND p.workspace_id=$2::uuid
 WHERE i.source_id=$1::uuid AND i.revoked_at IS NULL AND $3::text = ANY(p.stages)
 ORDER BY (i.last_seen_at IS NOT NULL AND i.last_seen_at > now()-interval '2 minutes') DESC,
  (SELECT count(*) FROM dispatch_attempts a WHERE a.instance_id=i.id AND a.state<>'closed') + (SELECT count(*) FROM agent_dispatches d JOIN runs r ON r.id=d.run_id WHERE d.instance_id=i.id AND r.status='queued'),
  i.last_seen_at DESC NULLS LAST LIMIT 8`, base.SourceID, workspaceID, string(stage))
	if err != nil {
		return base, false, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return base, false, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	for _, id := range ids {
		snap, err := m.router.ResolveRoute(ctx, tx, agentaccess.RouteRequest{WorkspaceID: workspaceID, Role: role, Stage: stage, InstanceID: id})
		if err == nil {
			return snap, true, nil
		}
		if c := agentaccess.CodeOf(err); c != "grant_revoked" && c != "not_configured" && c != "not_found" {
			return base, false, err
		}
	}
	return base, false, nil
}

func (m managedAuthor) Record(ctx context.Context, tx *sql.Tx, runID string, route author.ManagedRoute, digest string, overlay *author.GatewayAuthorSnapshot) error {
	if _, err := m.router.RecordDispatch(ctx, tx, runID, route.Snapshot, digest); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE agent_dispatches SET remote = remote || jsonb_build_object('authorSnapshot', $2::jsonb) WHERE run_id=$1`, runID, core.JSONText(overlay))
	return err
}

// managedValidation keeps Corgi out of validation unless it is configured and
// this workspace routes to it; otherwise the Run stays queued for a local Manager.
func (p *services) managedValidation(ctx context.Context, tx *sql.Tx, workspaceID string, source validationSource) (*corgi.Admission, error) {
	if !p.Corgi.Configured() {
		return nil, nil
	}
	admission, err := p.gatewayValidationAdmission(ctx, tx, workspaceID, source)
	if errors.Is(err, corgi.ErrUnavailable) {
		return nil, nil
	}
	return admission, err
}

func (p *services) managedAuthorDep() author.ManagedAuthor {
	if p.AgentRouter == nil {
		return nil
	}
	return managedAuthor{p.AgentRouter}
}

// managedWorker avoids a typed-nil interface when the relay is disabled.
func (p *services) managedWorker() interface {
	Model(context.Context, string, string, string, string, json.RawMessage) (json.RawMessage, error)
	ToolGrant(context.Context, string, string, string, string, string, string) (json.RawMessage, error)
	Check(context.Context, string, string, string) error
} {
	if p.ManagedRelay == nil {
		return nil
	}
	return p.ManagedRelay
}

// cancelRevokedManaged stops managed Runs after their source is revoked,
// disabled or its grant removed. It is a no-op while the relay is disabled.
func (p *services) cancelRevokedManaged(ctx context.Context) error {
	if p.ManagedStore == nil {
		return nil
	}
	ids, err := p.ManagedStore.CancelRevoked(ctx)
	if err == nil && len(ids) > 0 {
		err = p.PlanService.ProgressWork(ctx, ids, nil)
	}
	return err
}
