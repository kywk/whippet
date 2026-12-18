package assembly

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/bridge"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/httpapi"
	"github.com/whippet/whippet/services/server/internal/plan"
	"github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

// bridgeTasks builds the Bridge task snapshot from the same fixed author
// payload MCP task_claim uses, so both entrances hand out identical tasks.
type bridgeTasks struct{ authoring **author.Service[run.Run] }

// Admit runs the author intent policy before the lease (as MCP task_claim does),
// rejecting the Run on a violation and marking it checked so browser scope
// lookups accept it.
func (b bridgeTasks) Admit(ctx context.Context, tx *sql.Tx, c bridge.ClaimInfo) error {
	var raw []byte
	if err := tx.QueryRowContext(ctx, `SELECT author_payload FROM runs WHERE id=$1 AND workspace_id=$2`, c.RunID, c.WorkspaceID).Scan(&raw); err != nil {
		return core.DBError(err)
	}
	var input author.AuthorInput
	if json.Unmarshal(raw, &input) != nil {
		return core.ErrInvalid
	}
	allowed, err := (*b.authoring).CheckQueuedAuthorIntent(author.IntentContext(ctx, tx, c.WorkspaceID), tx, c.RunID, &input)
	if err != nil {
		return err
	}
	if !allowed {
		return bridge.ErrRejected
	}
	return nil
}

func (b bridgeTasks) Load(ctx context.Context, tx *sql.Tx, c bridge.ClaimInfo) (bridge.Task, error) {
	return b.snapshot(ctx, tx, c, true)
}

func (b bridgeTasks) snapshot(ctx context.Context, tx *sql.Tx, c bridge.ClaimInfo, withTools bool) (bridge.Task, error) {
	var raw []byte
	if err := tx.QueryRowContext(ctx, `SELECT author_payload FROM runs WHERE id=$1 AND workspace_id=$2`, c.RunID, c.WorkspaceID).Scan(&raw); err != nil {
		return bridge.Task{}, core.DBError(err)
	}
	var input author.AuthorInput
	if json.Unmarshal(raw, &input) != nil || input.Budget == nil {
		return bridge.Task{}, core.ErrInvalid
	}
	var tools []string
	if withTools {
		tools = author.ExternalTools(input)
	}
	claim := author.ExternalClaim{RunID: c.RunID, AttemptID: c.AttemptID, LeaseID: c.LeaseID, WorkspaceID: c.WorkspaceID, State: "active", ExpiresAt: c.ExpiresAt, DeadlineAt: c.DeadlineAt,
		ContextRevision: input.ContextRevision, AllowedTools: tools}
	task, err := (*b.authoring).ExternalTask(ctx, tx, claim)
	if err != nil {
		return bridge.Task{}, err
	}
	payload, err := json.Marshal(task)
	if err != nil {
		return bridge.Task{}, err
	}
	allowed := make([]string, 0, len(task.ContextBundle.Author.AllowedTools))
	allowed = append(allowed, task.ContextBundle.Author.AllowedTools...)
	return bridge.Task{Payload: payload, AllowedTools: allowed, MaxToolCalls: input.Budget.MaxToolCalls,
		MaxDuration: time.Duration(input.Budget.MaxDurationMS) * time.Millisecond, Revision: input.ContextRevision, Challenge: core.NewID()}, nil
}

// withBridge mounts the Bridge wire and pairing management. Tool execution and
// candidate application are ports that stay nil here: tool and submit answer
// not_configured until an adapter for the author completion path is supplied.
func (s *services) bridgeService() *bridge.Service {
	if s.DB == nil {
		return nil
	}
	return bridge.New(bridge.Config{DB: s.DB, Tasks: bridge.ValidationTasks{Inner: bridge.ScopedTasks{Inner: bridgeTasks{&s.AuthorService}}}, Tools: bridgeTools{s}, Applier: bridge.TrialApplier{Inner: bridgeApplier{&s.AuthorService}},
		Evidence: run.EvidenceAcceptor{Reports: s.Artifacts},
		Plans:    planRefresher{&s.PlanService},
		Progress: func(ctx context.Context, runIDs []string) error {
			if s.PlanService == nil {
				return nil
			}
			return s.PlanService.ProgressWork(ctx, runIDs, nil)
		},
		Vault: bridgeVault{func() *workspace.Service { return s.WorkspaceService }}})
}

// sweepBridge advances overdue Bridge leases (reconciling, timed_out, unclaimed).
func (s *services) sweepBridge(ctx context.Context) error {
	if svc := s.bridgeService(); svc != nil {
		return svc.Sweep(ctx)
	}
	return nil
}

func (s *services) withAgentBridge(api *httpapi.API) *httpapi.API {
	if svc := s.bridgeService(); svc != nil {
		return api.WithAgentBridge(svc)
	}
	return api
}

// planRefresher gives the Bridge service the plan service's validation-outcome hook. The plan service is
// assembled after the Bridge, so it is read at call time.
type planRefresher struct{ plans **plan.Service }

func (r planRefresher) RefreshOutcomesInTx(ctx context.Context, tx *sql.Tx, testID string) error {
	if *r.plans == nil {
		return nil
	}
	return (*r.plans).RefreshOutcomesInTx(ctx, tx, testID)
}
