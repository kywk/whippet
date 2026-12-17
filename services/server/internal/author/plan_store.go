package author

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/core"
)

// PlanStore provides transaction-scoped operations used by Plan orchestration.
type PlanStore struct{}

func (PlanStore) SavePlanPartial(ctx context.Context, q core.Execer, run, partial string, contextRevision int64) error {
	_, err := savePartialResult(ctx, q, run, partial, &contextRevision)
	return err
}

type PlanContinuationSource struct {
	Input, Partial                []byte
	Session, Test, Engine, Status string
	ContextRevision               *int64
	Released, Cancelled           bool
}

func (PlanStore) LockPlanContinuationSource(ctx context.Context, q *sql.Tx, run, workspace string) (source PlanContinuationSource, err error) {
	err = q.QueryRowContext(ctx, `SELECT author_payload,author_partial,editing_session_id,test_id,CASE WHEN (EXISTS(SELECT FROM gateway_author_dispatches route WHERE route.run_id=runs.id AND route.capability='whippet.author.external') OR EXISTS(SELECT FROM agent_dispatches ad WHERE ad.run_id=runs.id AND ad.source_kind IN ('external','corgi'))) THEN 'external' ELSE 'builtin' END,status,author_partial_context_revision,slot_released,cancel_requested FROM runs WHERE id=$1 AND kind='author' AND workspace_id=$2 FOR UPDATE`, run, workspace).Scan(&source.Input, &source.Partial, &source.Session, &source.Test, &source.Engine, &source.Status, &source.ContextRevision, &source.Released, &source.Cancelled)
	return
}

func (PlanStore) AppendPlanRequest(ctx context.Context, q core.Execer, id, conversation, message, run string, revision int) error {
	_, err := appendUserRequest(ctx, q, id, conversation, message, run, revision)
	return err
}

func (PlanStore) RecordPlanContinuation(ctx context.Context, q core.Execer, source, run, session string, revision int) error {
	_, err := insertContinuation(ctx, q, source, run, session, revision)
	return err
}

func (PlanStore) CreatePlanConversation(ctx context.Context, q core.Execer, conversation, test, session, workspace string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO conversations(id,test_id,editing_session_id,workspace_id) VALUES($1,$2,$3,$4)`, conversation, test, session, workspace)
	return err
}

func (PlanStore) AppendPlanReply(ctx context.Context, tx core.Execer, conversation, message, run string, revision int, applied *int) error {
	_, err := appendAssistantReply(ctx, tx, core.NewID(), conversation, message, run, revision, applied, nil, nil, false)
	return err
}

func (PlanStore) AdvancePlanRecap(ctx context.Context, tx core.Execer, session string, recap *string) error {
	_, err := advanceEditingRecap(ctx, tx, session, recap)
	return err
}
