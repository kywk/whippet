package plan

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/lib/pq"
	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/notice"
)

const planColumns = `id,test_id,editing_session_id,revision,base_revision,context_revision,status,stages,validation_run_id,error,through_stage_id`

func scanPlan(row core.Scanner) (*Plan, error) {
	var p Plan
	var raw []byte
	err := row.Scan(&p.ID, &p.TestID, &p.EditingSessionID, &p.Revision, &p.BaseRevision, &p.ContextRevision, &p.Status, &raw, &p.ValidationRunID, &p.Error, &p.ThroughStageID)
	if err == nil {
		err = json.Unmarshal(raw, &p.Stages)
	}
	if err != nil {
		return nil, core.DBError(err)
	}
	p.setError(p.Error)
	return &p, nil
}

// setError keeps the code in step with the sentence.
func (p *Plan) setError(message *string) {
	p.Error, p.ErrorCode = message, ""
	if core.StringValue(message) == StageCheckpointPause {
		p.ErrorCode = notice.StageCheckpointSaved
	}
}

func readByID(ctx context.Context, q core.QueryDB, id string) (*Plan, error) {
	return scanPlan(q.QueryRowContext(ctx, `SELECT `+planColumns+` FROM plans WHERE id=$1`, id))
}

func readByEditingSession(ctx context.Context, q core.QueryDB, test, session string) (*Plan, error) {
	return scanPlan(q.QueryRowContext(ctx, `SELECT `+planColumns+` FROM plans WHERE test_id=$1 AND editing_session_id=$2`, test, session))
}

func insertPlanCandidate(ctx context.Context, q core.Execer, id, run, attempt, session string, revision int, contextRevision int64, hash, stages string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO plan_candidates(id,run_id,attempt_id,editing_session_id,base_revision,context_revision,content_hash,stages) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, id, run, attempt, session, revision, contextRevision, hash, stages)
	return err
}

func readBySessionID(ctx context.Context, q core.QueryDB, session string) (*Plan, error) {
	return scanPlan(q.QueryRowContext(ctx, `SELECT `+planColumns+` FROM plans WHERE editing_session_id=$1`, session))
}

func insertModuleCandidate(ctx context.Context, q core.Execer, id, plan, stage, run, test, session string, revision int, contextRevision int64, hash string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO plan_module_candidates(id,plan_id,stage_id,source_run_id,test_id,editing_session_id,revision,context_revision,bundle_hash) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, id, plan, stage, run, test, session, revision, contextRevision, hash)
	return err
}

func insertModuleValidation(ctx context.Context, q core.Execer, run, test, session string, revision int, contextRevision int64, resolved bool) error {
	_, err := q.ExecContext(ctx, `INSERT INTO module_validation_requests(source_run_id,test_id,editing_session_id,revision,context_revision,resolved) VALUES($1,$2,$3,$4,$5,$6)`, run, test, session, revision, contextRevision, resolved)
	return err
}

func lockModuleValidation(ctx context.Context, q *sql.Tx, run string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT q.revision,q.context_revision,q.resolved,r.slot_released,r.status,
		r.author_payload->'platform'->>'planId' IS NULL,
		CASE WHEN r.author_payload->'platform'->>'planId' IS NULL THEN true ELSE EXISTS(SELECT 1 FROM plans p WHERE p.id::text=r.author_payload->'platform'->>'planId' AND p.status='running' AND EXISTS(SELECT 1 FROM jsonb_array_elements(p.stages) stage WHERE stage->>'id'=r.author_payload->'platform'->>'stageId' AND stage->>'authorRunId'=r.id::text AND stage->>'status'='authoring')) END
		FROM module_validation_requests q JOIN runs r ON r.id=q.source_run_id WHERE q.source_run_id=$1 FOR UPDATE OF q,r`, run)
}

func startModuleValidation(ctx context.Context, q *sql.Tx) error {
	_, err := q.ExecContext(ctx, "SAVEPOINT module_validation")
	return err
}

func rollbackModuleValidation(ctx context.Context, q *sql.Tx) error {
	_, err := q.ExecContext(ctx, "ROLLBACK TO SAVEPOINT module_validation")
	return err
}

func resolveModuleValidation(ctx context.Context, q core.Execer, run string, validation *string) error {
	_, err := q.ExecContext(ctx, `UPDATE module_validation_requests SET resolved=true,validation_run_id=$2 WHERE source_run_id=$1`, run, validation)
	return err
}

func lockBySessionID(ctx context.Context, q *sql.Tx, session string) (*Plan, error) {
	return scanPlan(q.QueryRowContext(ctx, `SELECT `+planColumns+` FROM plans WHERE editing_session_id=$1 FOR UPDATE`, session))
}

func saveEditedPlan(ctx context.Context, q core.QueryDB, id, test, session string, revision, baseRevision int, contextRevision int64, stages, origin string) (*Plan, error) {
	return scanPlan(q.QueryRowContext(ctx, `INSERT INTO plans(id,test_id,editing_session_id,revision,base_revision,context_revision,status,stages,script_origin) VALUES($1,$2,$3,$4,$5,$6,'draft',$7,$8)
 ON CONFLICT(editing_session_id) DO UPDATE SET revision=EXCLUDED.revision,base_revision=EXCLUDED.base_revision,context_revision=EXCLUDED.context_revision,status='draft',stages=EXCLUDED.stages,validation_run_id=NULL,error=NULL,through_stage_id=NULL,script_origin=EXCLUDED.script_origin RETURNING `+planColumns, id, test, session, revision, baseRevision, contextRevision, stages, origin))
}

func insertStageBinding(ctx context.Context, q core.Execer, run, plan, stage, binding string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO plan_stage_author_bindings(run_id,plan_id,stage_id,binding) VALUES($1,$2,$3,$4)`, run, plan, stage, binding)
	return err
}

func readContinuation(ctx context.Context, q core.QueryDB, plan, run string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT stage_id,request,result FROM plan_stage_continuations WHERE plan_id=$1 AND source_run_id=$2`, plan, run)
}

func checkStageBinding(ctx context.Context, q core.QueryDB, run, plan, stage, binding string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT binding=$4::jsonb FROM plan_stage_author_bindings WHERE run_id=$1 AND plan_id=$2 AND stage_id=$3`, run, plan, stage, binding)
}

func readSplitRun(ctx context.Context, q core.QueryDB, plan, stage string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT run_id FROM plan_stage_split_runs WHERE plan_id=$1 AND stage_id=$2`, plan, stage)
}

func resumePlan(ctx context.Context, q core.Execer, id string, revision int, stages []PlanStage) error {
	_, err := q.ExecContext(ctx, `UPDATE plans SET status='running',error=NULL,revision=$2,stages=$3 WHERE id=$1`, id, revision, core.JSONText(stages))
	return err
}

func insertContinuation(ctx context.Context, q core.Execer, source, run, plan, stage string, revision int, request, result string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO plan_stage_continuations(source_run_id,run_id,plan_id,stage_id,request_plan_revision,request,result) VALUES($1,$2,$3,$4,$5,$6,$7)`, source, run, plan, stage, revision, request, result)
	return err
}

func saveStages(ctx context.Context, q core.Execer, plan string, stages []PlanStage) error {
	_, err := q.ExecContext(ctx, `UPDATE plans SET stages=$2 WHERE id=$1`, plan, core.JSONText(stages))
	return err
}

func recordSplitRun(ctx context.Context, q core.Execer, plan, stage, run string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO plan_stage_split_runs(plan_id,stage_id,run_id) VALUES($1,$2,$3)`, plan, stage, run)
	return err
}

func readOwner(ctx context.Context, q core.QueryDB, plan string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT test_id,editing_session_id FROM plans WHERE id=$1`, plan)
}

func lockByID(ctx context.Context, q *sql.Tx, plan string) (*Plan, error) {
	return scanPlan(q.QueryRowContext(ctx, `SELECT `+planColumns+` FROM plans WHERE id=$1 FOR UPDATE`, plan))
}

func readPlanOperation(ctx context.Context, q core.QueryDB, plan, operation string, revision int) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT result FROM plan_operations WHERE plan_id=$1 AND operation=$2 AND request_revision=$3`, plan, operation, revision)
}

func insertPlanOperation(ctx context.Context, q core.Execer, plan, operation string, revision int, result string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO plan_operations(plan_id,operation,request_revision,result) VALUES($1,$2,$3,$4)`, plan, operation, revision, result)
	return err
}

func startPlan(ctx context.Context, q core.Execer, plan string, revision int, through *string) error {
	_, err := q.ExecContext(ctx, `UPDATE plans SET status='running',revision=$2,through_stage_id=$3 WHERE id=$1`, plan, revision, through)
	return err
}

func readModuleValidation(ctx context.Context, q core.QueryDB, source string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT validation_run_id FROM module_validation_requests WHERE source_run_id=$1`, source)
}

func listActiveSummaryRuns(ctx context.Context, q core.QueryDB, plan string) (*sql.Rows, error) {
	return q.QueryContext(ctx, `SELECT ps.run_id FROM plan_summaries ps JOIN runs r ON r.id=ps.run_id WHERE ps.plan_id=$1 AND r.status IN ('queued','dispatched','running','collecting')`, plan)
}

func cancelPlan(ctx context.Context, q core.QueryDB, plan string) (*Plan, error) {
	return scanPlan(q.QueryRowContext(ctx, `UPDATE plans SET status='stopped',revision=revision+1,error='cancelled' WHERE id=$1 RETURNING `+planColumns, plan))
}

func refreshOutcomes(ctx context.Context, q core.Execer, test string) error {
	_, err := q.ExecContext(ctx, `UPDATE plans p SET status='stopped',revision=p.revision+1,
 error=CASE WHEN r.error='workspace_archiving' THEN r.error ELSE 'Use Case validation did not succeed' END
 FROM runs r WHERE p.test_id=$1 AND p.validation_run_id=r.id AND p.status='composed' AND r.status IN ('failed','cancelled','timed_out','interrupted')`, test)
	return err
}

func readScriptOrigin(ctx context.Context, q core.QueryDB, plan string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT script_origin FROM plans WHERE id=$1`, plan)
}

func saveComposition(ctx context.Context, q core.QueryDB, plan string, revision int, stages []PlanStage, run string) (*Plan, error) {
	return scanPlan(q.QueryRowContext(ctx, `UPDATE plans SET revision=revision+1,base_revision=$2,status='composed',stages=$3,validation_run_id=$4,error=NULL WHERE id=$1 RETURNING `+planColumns, plan, revision, core.JSONText(stages), run))
}

func stopPlan(ctx context.Context, q core.Execer, plan, message string, revision int, stages []PlanStage) error {
	_, err := q.ExecContext(ctx, `UPDATE plans SET status='stopped',error=$2,revision=$3,stages=$4 WHERE id=$1`, plan, message, revision, core.JSONText(stages))
	return err
}

func pauseAtBoundary(ctx context.Context, q core.Execer, plan string, revision int, stages []PlanStage) error {
	_, err := q.ExecContext(ctx, `UPDATE plans SET status='confirmed',revision=$2,stages=$3 WHERE id=$1`, plan, revision, core.JSONText(stages))
	return err
}

func startStageDispatch(ctx context.Context, q *sql.Tx) error {
	_, err := q.ExecContext(ctx, "SAVEPOINT stage_dispatch")
	return err
}

func rollbackStageDispatch(ctx context.Context, q *sql.Tx) error {
	_, err := q.ExecContext(ctx, "ROLLBACK TO SAVEPOINT stage_dispatch")
	return err
}

func readCandidateValidation(ctx context.Context, q core.QueryDB, run, plan, stage string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT c.id,c.revision,q.validation_run_id,q.resolved FROM plan_module_candidates c JOIN module_validation_requests q ON q.source_run_id=c.source_run_id WHERE c.source_run_id=$1 AND c.plan_id=$2 AND c.stage_id=$3`, run, plan, stage)
}

func readCandidateRevision(ctx context.Context, q core.QueryDB, candidate string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT revision,context_revision FROM plan_module_candidates WHERE id=$1`, candidate)
}

func startComposition(ctx context.Context, q *sql.Tx) error {
	_, err := q.ExecContext(ctx, "SAVEPOINT compose_candidate")
	return err
}

func rollbackComposition(ctx context.Context, q *sql.Tx) error {
	_, err := q.ExecContext(ctx, "ROLLBACK TO SAVEPOINT compose_candidate")
	return err
}

func listPlanWork(ctx context.Context, q core.QueryDB, runIDs []string) (*sql.Rows, error) {
	return q.QueryContext(ctx, `SELECT r.id,q.test_id,q.editing_session_id,
 COALESCE(r.author_payload->'platform'->>'planId',c.plan_id::text,p.id::text)
 FROM runs r
 LEFT JOIN plans p ON p.validation_run_id=r.id AND p.status='composed'
 LEFT JOIN module_validation_requests q ON q.source_run_id=r.id AND NOT q.resolved AND r.slot_released AND r.status='succeeded'
 LEFT JOIN module_validation_requests v ON v.validation_run_id=r.id
 LEFT JOIN plan_module_candidates c ON c.source_run_id=v.source_run_id
 WHERE r.id=ANY($1::uuid[]) AND r.kind IN ('author','validation')
 AND (r.status IN ('failed','cancelled','timed_out','interrupted') OR (r.status='succeeded' AND r.slot_released))
 ORDER BY r.id`, pq.Array(runIDs))
}

func stopOrphanedPlan(ctx context.Context, q core.Execer, plan string) error {
	_, err := q.ExecContext(ctx, `WITH stopped AS (
 UPDATE plans SET status='stopped',revision=revision+1,error='Owning editing session changed'
 WHERE id=$1 AND status='running' RETURNING id::text AS id
 ) UPDATE runs r SET status=CASE WHEN status='queued' THEN 'cancelled' ELSE 'cancelling' END
 FROM stopped s WHERE r.status IN ('queued','dispatched','running','collecting')
 AND (r.author_payload->'platform'->>'planId'=s.id OR r.id IN (
 SELECT q.validation_run_id FROM module_validation_requests q JOIN runs source ON source.id=q.source_run_id
 WHERE source.author_payload->'platform'->>'planId'=s.id))`, plan)
	return err
}

func listRecoveryWork(ctx context.Context, q core.QueryDB, id string, kind, limit int) (*sql.Rows, error) {
	return q.QueryContext(ctx, `WITH cursor_key AS (
 SELECT COALESCE(NULLIF($1,'')::uuid,'00000000-0000-0000-0000-000000000000') AS id,
 CASE WHEN $1='' THEN -1 ELSE $2::integer END AS kind
 ) SELECT id,kind FROM (
 (SELECT p.id,0 AS kind FROM plans p CROSS JOIN cursor_key k
  WHERE (p.status='running' OR (p.status='composed' AND p.through_stage_id IS NULL
    AND EXISTS (SELECT 1 FROM runs r WHERE r.id=p.validation_run_id AND r.status='succeeded' AND r.slot_released)
    AND NOT EXISTS (SELECT 1 FROM plan_summaries ps JOIN runs sr ON sr.id=ps.run_id
      WHERE ps.plan_id=p.id AND sr.author_payload->'batch'->>'planRevision'=p.revision::text)))
    AND NOT EXISTS (SELECT 1 FROM interactive_execution e WHERE e.plan_id=p.id AND e.state IN ('waiting_module','waiting_approval','waiting_summary'))
    AND p.id>=k.id AND (p.id,0)>(k.id,k.kind) ORDER BY p.id LIMIT $3)
 UNION ALL
 (SELECT q.source_run_id,1 AS kind FROM module_validation_requests q CROSS JOIN cursor_key k
  WHERE NOT q.resolved AND q.source_run_id>=k.id AND (q.source_run_id,1)>(k.id,k.kind) ORDER BY q.source_run_id LIMIT $3)
 ) AS pending ORDER BY id,kind LIMIT $3`, id, kind, limit)
}

func readTestID(ctx context.Context, q core.QueryDB, plan string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT test_id FROM plans WHERE id=$1`, plan)
}

func readPublication(ctx context.Context, q core.QueryDB, plan string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT request_revision,summary_run_id,result FROM plan_publications WHERE plan_id=$1`, plan)
}

func lockPublicationSummary(ctx context.Context, q *sql.Tx, summary, plan string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT ps.output,ps.batch_hash,r.status,r.slot_released,r.author_payload FROM plan_summaries ps JOIN runs r ON r.id=ps.run_id WHERE ps.run_id=$1 AND ps.plan_id=$2
 AND NOT EXISTS (SELECT 1 FROM plan_summaries x JOIN runs newer ON newer.id=x.run_id
                 WHERE x.plan_id=ps.plan_id AND newer.queue_seq>r.queue_seq)
 FOR UPDATE OF r,ps`, summary, plan)
}

func finishPublication(ctx context.Context, q core.Execer, plan string) error {
	_, err := q.ExecContext(ctx, `UPDATE plans SET status='done',revision=revision+1 WHERE id=$1`, plan)
	return err
}

func insertPublication(ctx context.Context, q core.Execer, plan string, revision int, summary, result string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO plan_publications(plan_id,request_revision,summary_run_id,result) VALUES($1,$2,$3,$4)`, plan, revision, summary, result)
	return err
}

func checkPlanCancellation(ctx context.Context, q core.QueryDB, plan string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM plan_operations WHERE plan_id=$1 AND operation='cancel' AND request_revision >= COALESCE((SELECT MAX(request_revision) FROM plan_operations WHERE plan_id=$1 AND operation='confirm'),0))`, plan)
}

func readRetryCandidate(ctx context.Context, q core.QueryDB, candidate, plan, stage, run, test, session, validation string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT c.revision,c.context_revision,c.bundle_hash,r.status,r.slot_released,r.cancel_requested FROM plan_module_candidates c JOIN module_validation_requests q ON q.source_run_id=c.source_run_id JOIN runs r ON r.id=q.validation_run_id WHERE c.id=$1 AND c.plan_id=$2 AND c.stage_id=$3 AND c.source_run_id=$4 AND c.test_id=$5 AND c.editing_session_id=$6 AND r.id=$7 AND r.test_id=c.test_id AND r.editing_session_id=c.editing_session_id AND r.draft_revision=c.revision AND q.revision=c.revision AND q.context_revision=c.context_revision AND q.resolved`, candidate, plan, stage, run, test, session, validation)
}

func readPriorCandidate(ctx context.Context, q core.QueryDB, candidate, plan, stage, test, run, workspace string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT c.editing_session_id,c.revision,c.context_revision,c.bundle_hash FROM plan_module_candidates c JOIN tests t ON t.id=c.test_id WHERE c.id=$1 AND c.plan_id=$2 AND c.stage_id=$3 AND c.test_id=$4 AND c.source_run_id=$5 AND t.workspace_id=$6`, candidate, plan, stage, test, run, workspace)
}

func readRetry(ctx context.Context, q core.QueryDB, plan string, revision int) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT stage_id,request,result FROM plan_stage_retries WHERE plan_id=$1 AND request_plan_revision=$2`, plan, revision)
}

func restartPlan(ctx context.Context, q core.Execer, plan string, revision int, stages []PlanStage) error {
	_, err := q.ExecContext(ctx, `UPDATE plans SET status='running',revision=$2,error=NULL,stages=$3,validation_run_id=NULL WHERE id=$1`, plan, revision, core.JSONText(stages))
	return err
}

func insertRetry(ctx context.Context, q core.Execer, plan string, revision int, stage, request, source string, validation *string, run, result string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO plan_stage_retries(plan_id,request_plan_revision,stage_id,request,source_author_run_id,source_validation_run_id,new_author_run_id,result) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, plan, revision, stage, request, source, validation, run, result)
	return err
}

func checkStageSplits(ctx context.Context, q core.QueryDB, plan string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM plan_stage_splits WHERE plan_id=$1)`, plan)
}

func readSplitPolicy(ctx context.Context, q core.QueryDB, plan, stage string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT policy,source_stage FROM plan_stage_splits WHERE plan_id=$1 AND policy->'allocations' ? $2`, plan, stage)
}

func readSplitOperation(ctx context.Context, q core.QueryDB, plan string, revision int) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT source_stage_id,request,result FROM plan_stage_splits WHERE plan_id=$1 AND request_revision=$2`, plan, revision)
}

func updateSplitPlan(ctx context.Context, q core.Execer, plan string, revision int, contextRevision int64, stages []PlanStage) error {
	_, err := q.ExecContext(ctx, `UPDATE plans SET revision=$2,context_revision=$3,stages=$4,through_stage_id=NULL,error=NULL WHERE id=$1`, plan, revision, contextRevision, core.JSONText(stages))
	return err
}

func insertSplit(ctx context.Context, q core.Execer, plan, stage string, revision int, request, source, policy, result string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO plan_stage_splits(plan_id,source_stage_id,request_revision,request,source_stage,policy,result) VALUES($1,$2,$3,$4,$5,$6,$7)`, plan, stage, revision, request, source, policy, result)
	return err
}

func checkSplitRun(ctx context.Context, q core.QueryDB, plan, stage string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM plan_stage_split_runs WHERE plan_id=$1 AND stage_id=$2)`, plan, stage)
}

func insertSummary(ctx context.Context, q core.Execer, run, plan, hash string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO plan_summaries(run_id,plan_id,batch_hash) VALUES($1,$2,$3)`, run, plan, hash)
	return err
}

func lockForSummary(ctx context.Context, q *sql.Tx, plan, test string) (*Plan, error) {
	return scanPlan(q.QueryRowContext(ctx, `SELECT `+planColumns+` FROM plans WHERE id=$1 AND test_id=$2 FOR UPDATE`, plan, test))
}

func saveSummaryOutput(ctx context.Context, q core.Execer, run, output, plan, hash string) (sql.Result, error) {
	return q.ExecContext(ctx, `UPDATE plan_summaries SET output=$2 WHERE run_id=$1 AND plan_id=$3 AND batch_hash=$4 AND output IS NULL`, run, output, plan, hash)
}

func readLatestSummary(ctx context.Context, q core.QueryDB, plan string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT r.id,r.status,r.slot_released,r.author_payload,ps.output FROM plan_summaries ps JOIN runs r ON r.id=ps.run_id WHERE ps.plan_id=$1 ORDER BY r.queue_seq DESC LIMIT 1`, plan)
}

func countCandidates(ctx context.Context, q core.QueryDB, run, attempt string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT count(*) FROM plan_candidates WHERE run_id=$1 AND attempt_id=$2`, run, attempt)
}

func readLatestCandidate(ctx context.Context, q core.QueryDB, run, attempt, session string, revision int, contextRevision int64) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT id,content_hash,stages FROM plan_candidates WHERE run_id=$1 AND attempt_id=$2 AND editing_session_id=$3 AND base_revision=$4 AND context_revision=$5 ORDER BY sequence DESC LIMIT 1`, run, attempt, session, revision, contextRevision)
}

func saveAuthoredPlan(ctx context.Context, q core.Execer, id, test, session string, revision, baseRevision int, contextRevision int64, stages string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO plans(id,test_id,editing_session_id,revision,base_revision,context_revision,status,stages,script_origin) VALUES($1,$2,$3,$4,$5,$6,'draft',$7,'ai') ON CONFLICT(editing_session_id) DO UPDATE SET revision=EXCLUDED.revision,base_revision=EXCLUDED.base_revision,context_revision=EXCLUDED.context_revision,status='draft',stages=EXCLUDED.stages,validation_run_id=NULL,error=NULL,through_stage_id=NULL,script_origin='ai'`, id, test, session, revision, baseRevision, contextRevision, stages)
	return err
}

func lockByEditingSession(ctx context.Context, tx *sql.Tx, testID, sessionID string) (*Plan, error) {
	return scanPlan(tx.QueryRowContext(ctx, `SELECT `+planColumns+` FROM plans WHERE test_id=$1 AND editing_session_id=$2 FOR UPDATE`, testID, sessionID))
}

func readCandidateModule(ctx context.Context, q core.QueryDB, version, test, workspaceID string) ([]byte, error) {
	var raw []byte
	err := q.QueryRowContext(ctx, `SELECT r.module FROM plan_module_candidates c JOIN draft_revisions r ON r.test_id=c.test_id AND r.revision=c.revision JOIN tests t ON t.id=c.test_id WHERE c.id=$1 AND c.test_id=$2 AND t.workspace_id=$3`, version, test, workspaceID).Scan(&raw)
	return raw, err
}

func resolveWorkspaceModuleRequests(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := tx.ExecContext(ctx, `WITH skipped AS (
 UPDATE module_validation_requests q SET resolved=true FROM runs r
 WHERE r.id=q.source_run_id AND r.workspace_id=$1 AND NOT q.resolved
 RETURNING r.id,r.attempt_id
 )
 INSERT INTO run_events(run_id,event_id,attempt_id,kind,message)
 SELECT id,$2,attempt_id,'log','workspace_archiving' FROM skipped WHERE attempt_id IS NOT NULL ON CONFLICT DO NOTHING`, id, core.ArchiveProgressEventID)
	return err
}

func stopWorkspacePlans(ctx context.Context, tx *sql.Tx, id string) (*sql.Rows, error) {
	return tx.QueryContext(ctx, `UPDATE plans p SET status='stopped',revision=p.revision+1,error='workspace_archiving'
 FROM tests t WHERE p.test_id=t.id AND t.workspace_id=$1 AND p.status='running' RETURNING p.stages`, id)
}

func hasPendingModuleValidation(ctx context.Context, q core.QueryDB, test string, revision int) (bool, error) {
	var pending bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM module_validation_requests q JOIN runs r ON r.id=q.source_run_id WHERE q.test_id=$1 AND q.revision=$2 AND NOT q.resolved AND NOT r.slot_released)`, test, revision).Scan(&pending)
	return pending, err
}

func bindModuleValidation(ctx context.Context, q core.Execer, test string, revision int, run string) error {
	_, err := q.ExecContext(ctx, `UPDATE module_validation_requests SET resolved=true,validation_run_id=$3 WHERE test_id=$1 AND revision=$2 AND NOT resolved`, test, revision, run)
	return err
}

// Custom reports belong only to standalone Tests. Never silently drop
// conflicting report state when closing a Use Case or candidate session.
func checkBatchReports(ctx context.Context, tx *sql.Tx, batch *author.AuthorBatch) error {
	ids := []string{batch.UseCase.EditingSessionID}
	for _, m := range batch.Modules {
		if m.EditingSessionID != nil {
			ids = append(ids, *m.EditingSessionID)
		}
	}
	var conflict bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS (
        SELECT 1 FROM editing_sessions e
        LEFT JOIN test_versions v ON v.id=e.source_version_id
        WHERE e.id=ANY($1::uuid[]) AND (v.custom_report IS NOT NULL OR
            EXISTS (SELECT 1 FROM custom_report_sessions c WHERE c.editing_session_id=e.id)
            OR EXISTS (SELECT 1 FROM custom_report_previews p WHERE p.editing_session_id=e.id)))`, pq.Array(ids)).Scan(&conflict)
	if err != nil {
		return err
	}
	if conflict {
		return core.ErrConflict
	}
	return nil
}

func settledValidationScope(ctx context.Context, tx *sql.Tx, id string, revision int64, offline bool) (bool, error) {
	var valid bool
	err := tx.QueryRowContext(ctx, `SELECT r.kind='validation' AND r.status='succeeded' AND r.slot_released AND r.scope_proposal_id IS NULL AND
        r.authorization_revision IS NOT DISTINCT FROM CASE WHEN $3 AND r.script_origin='manual' THEN NULL ELSE $2::bigint END
        AND (SELECT count(*) FROM artifacts WHERE run_id=r.id AND attempt_id=r.attempt_id AND name IN ('report.html','results.json'))=2
        FROM runs r WHERE r.id=$1`, id, revision, offline).Scan(&valid)
	return valid, err
}

// delegatedValidationSettled reports whether the Run was an Agent-delegated formal validation and, if so, whether
// it ended succeeded and released for the same authorization the Use Case is published under.
func delegatedValidationSettled(ctx context.Context, tx *sql.Tx, id string, revision int64, offline bool) (delegated, ok bool, err error) {
	err = tx.QueryRowContext(ctx, `SELECT true, r.kind='validation' AND r.status='succeeded' AND r.slot_released AND r.scope_proposal_id IS NULL AND
 r.authorization_revision IS NOT DISTINCT FROM CASE WHEN $3 AND r.script_origin='manual' THEN NULL ELSE $2::bigint END
 AND EXISTS(SELECT 1 FROM validation_jobs j WHERE j.run_id=r.id AND j.consumed_at IS NOT NULL)
 FROM runs r WHERE r.id=$1 AND EXISTS(SELECT 1 FROM agent_dispatches d WHERE d.run_id=r.id AND d.execution='delegated')`, id, revision, offline).Scan(&delegated, &ok)
	if err == sql.ErrNoRows {
		return false, false, nil
	}
	return delegated, ok, err
}
