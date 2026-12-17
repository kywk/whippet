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
	if snap.SourceKind != agentaccess.KindDirect || snap.Execution != agentaccess.ExecutionManaged {
		return author.ManagedRoute{}, false, author.ErrNoManagedRoute
	}
	var engine sql.NullString
	if err = tx.QueryRowContext(ctx, `SELECT engine FROM agent_source_versions WHERE source_id=$1 AND version=$2`, snap.SourceID, snap.SourceVersion).Scan(&engine); err != nil {
		return author.ManagedRoute{}, false, core.DBError(err)
	}
	return author.ManagedRoute{Snapshot: snap, Engine: engine.String}, true, nil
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
