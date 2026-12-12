package author

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
)

type MessageActor func(context.Context, *sql.Tx, string, string, bool) (context.Context, error)

type messageJob struct {
	messageKey
	MessageInput
	scope                string
	generation, attempts int
	retrySafe            bool
}

// Rebuild the same domain input before and after classification. Never apply a
// decision to a changed transcript, skill or shortlist.
type intentDecisionInput struct {
	skill      string
	messages   []core.ChatMessage
	candidates []SimilarTestCandidate
	match      string
	result     error
	ready      bool
}

var errClassify = errors.New("classification required")

func (d *intentDecisionInput) resolve(skill string, m []core.ChatMessage, c []SimilarTestCandidate) (string, error) {
	if !d.ready {
		d.skill, d.messages, d.candidates = skill, m, c
		return "", errClassify
	}
	if d.skill != skill || !reflect.DeepEqual(d.messages, m) || !reflect.DeepEqual(d.candidates, c) {
		return "", core.ErrConflict
	}
	return d.match, d.result
}

func (p *Service[R]) messageIntent(ctx context.Context, d *intentDecisionInput, skill string, m []core.ChatMessage) error {
	if d == nil {
		return p.CheckAuthorIntent(ctx, skill, m)
	}
	_, err := d.resolve(skill, m, nil)
	return err
}

func (p *Service[R]) claimMessage(ctx context.Context) (j messageJob, err error) {
	err = p.store.db.QueryRowContext(ctx, `WITH due AS (
 SELECT workspace_id,actor_id,request_id FROM message_requests
 WHERE next_check_at<=now() AND run_id IS NULL AND state IN ('accepted','classifying')
 ORDER BY next_check_at,request_id FOR UPDATE SKIP LOCKED LIMIT 1)
 UPDATE message_requests m SET state='classifying',sequence=sequence+1,claim_generation=claim_generation+1,
 claim_until=now()+interval '30 seconds',next_check_at=now()+interval '30 seconds',updated_at=now()
 FROM due WHERE (m.workspace_id,m.actor_id,m.request_id)=(due.workspace_id,due.actor_id,due.request_id)
 RETURNING m.workspace_id,m.actor_id,m.request_id,target_id,COALESCE(editing_session_id::text,''),content,
 revision,context_revision,scope_hash,claim_generation,intent_attempts,retry_safe`).Scan(&j.workspace, &j.actor, &j.id, &j.TargetID, &j.SessionID, &j.Content, &j.Revision, &j.ContextRevision, &j.scope, &j.generation, &j.attempts, &j.retrySafe)
	return
}

const liveMessage = `workspace_id=$1 AND actor_id=$2 AND request_id=$3 AND claim_generation=$4
 AND state='classifying' AND claim_until>clock_timestamp() AND run_id IS NULL`

func (j messageJob) finish(ctx context.Context, q core.Execer, state, reason, conversation, run, review string) error {
	res, err := q.ExecContext(ctx, `UPDATE message_requests SET state=$5,reason_code=NULLIF($6,''),conversation_id=NULLIF($7,'')::uuid,
 run_id=NULLIF($8,'')::uuid,review_id=NULLIF($9,'')::uuid,sequence=sequence+1,content=NULL,claim_until=NULL,next_check_at=NULL,
 updated_at=clock_timestamp() WHERE `+liveMessage, j.workspace, j.actor, j.id, j.generation, state, reason, conversation, run, review)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return sql.ErrNoRows
	}
	return err
}

func (p *Service[R]) processTurn(ctx context.Context, j messageJob, d *intentDecisionInput) error {
	tx, err := p.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	ctx, err = p.messageActor(ctx, tx, j.workspace, j.actor, j.SessionID == "")
	if err != nil {
		return err
	}
	var out AuthorSubmission[R]
	if j.SessionID == "" {
		out, err = p.interviewInTx(ctx, tx, j.workspace, j.Content, j.Revision, j.ContextRevision, d)
	} else {
		draft, s, e := p.tests.RequireEditingDraft(ctx, tx, j.TargetID, j.SessionID)
		if e != nil {
			return e
		}
		if s.WorkspaceID != j.workspace || s.TestDeleted || draft.Revision != j.Revision || s.ContextRevision != j.ContextRevision {
			return core.ErrConflict
		}
		out, err = p.createAuthorInTxForRuntime(ctx, tx, draft, s, j.Content, "", nil, nil, d)
	}
	// The domain locks remain held until both the Run and its receipt commit.
	scope, e := messageScope(ctx, tx, j.workspace)
	if e != nil {
		return e
	}
	if scope != j.scope {
		return core.ErrConflict
	}
	if errors.Is(err, errClassify) {
		var attempt int
		e = tx.QueryRowContext(ctx, `UPDATE message_requests SET intent_attempts=intent_attempts+1,retry_safe=false WHERE `+liveMessage+` RETURNING intent_attempts`, j.workspace, j.actor, j.id, j.generation).Scan(&attempt)
		if e != nil {
			return e
		}
		if e = tx.Commit(); e != nil {
			return e
		}
		return errClassify
	}
	state, reason, run, review := "dispatched", "", "", ""
	switch {
	case errors.Is(err, ErrAuthorClarification):
		state, reason = "needs_input", ErrAuthorClarification.Error()
	case errors.Is(err, ErrAuthorOffTopic):
		state, reason = "rejected", ErrAuthorOffTopic.Error()
	case err != nil:
		return err
	case out.SimilarTest != nil:
		state, review = "similar", out.SimilarTest.ID
	default:
		run = out.Run.AuthorRunID()
	}
	if err = j.finish(ctx, tx, state, reason, out.ConversationID, run, review); err != nil {
		return err
	}
	return tx.Commit()
}

func (p *Service[R]) ProcessMessage(ctx context.Context) (bool, error) {
	j, err := p.claimMessage(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var d intentDecisionInput
	// After a crash the Manager cannot attest to prior usage. Do not resubmit.
	if j.attempts > 0 && !j.retrySafe {
		err = ErrAuthorPolicy
	} else {
		err = p.processTurn(ctx, j, &d)
	}
	if errors.Is(err, errClassify) {
		call, cancel := context.WithTimeout(IntentContext(ctx, p.store.db, j.workspace), 15*time.Second)
		if len(d.candidates) > 0 {
			gate := p.newTestReview()
			if gate == nil {
				d.result = ErrAuthorPolicy
			} else {
				d.match, d.result = gate(call, d.messages, d.candidates)
			}
		} else {
			d.result = p.CheckAuthorIntent(call, d.skill, d.messages)
		}
		if call.Err() != nil {
			d.result = ErrAuthorPolicy
		}
		cancel()
		if errors.Is(d.result, intentNotSent) && j.attempts == 0 {
			_, err = p.store.db.ExecContext(ctx, `UPDATE message_requests SET retry_safe=true,claim_until=NULL,
   next_check_at=now()+interval '1 second',updated_at=now() WHERE `+liveMessage, j.workspace, j.actor, j.id, j.generation)
			return true, err
		}
		d.ready = true
		err = p.processTurn(ctx, j, &d)
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		reason := "target_changed"
		if errors.Is(err, ErrAuthorPolicy) || d.result != nil {
			reason = ErrAuthorPolicy.Error()
		}
		err = j.finish(ctx, p.store.db, "failed", reason, "", "", "")
	}
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return true, err
}
