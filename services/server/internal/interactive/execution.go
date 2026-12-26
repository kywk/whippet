package interactive

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/identity"
	"github.com/whippet/whippet/services/server/internal/plan"
)

var expired = errors.New("expired")
var approvalRequired = errors.New("approval_required")

func allowsScope(tool string, propose, execute bool) bool {
	if identity.Executes(tool) {
		return execute
	}
	return propose || !slices.Contains(identity.WriteTools, tool)
}

type execution struct {
	state, assignment, stage, candidate, validation, bundle, hash string
	revision                                                      int
	deadline                                                      *time.Time
	expired                                                       bool
	policy                                                        int64
}

func (v *Reviews) execution(ctx context.Context, tx *sql.Tx, user, w, profile, id string) (execution, error) {
	var x execution
	err := tx.QueryRowContext(ctx, `SELECT state,COALESCE(assignment_id::text,''),COALESCE(stage_id,''),COALESCE(candidate_id::text,''),
 COALESCE(validation_run_id::text,''),COALESCE(bundle_hash,''),snapshot_hash,plan_revision,expires_at,COALESCE(expires_at<=now(),false),policy_revision
 FROM interactive_execution WHERE plan_id=$1 AND user_id=$2 AND workspace_id=$3 AND profile_id=$4 AND tool_version=$5`, id, user, w, profile, v.Version).Scan(&x.state, &x.assignment, &x.stage, &x.candidate, &x.validation, &x.bundle, &x.hash, &x.revision, &x.deadline, &x.expired, &x.policy)
	return x, err
}

func (x execution) project(out fields) {
	if x.deadline != nil {
		out["expiresAt"] = x.deadline.UTC()
	}
	for k, v := range map[string]string{"stageId": x.stage, "candidateId": x.candidate, "validationRunId": x.validation, "assignmentId": x.assignment, "bundleHash": x.bundle} {
		if v != "" {
			out[k] = v
		}
	}
}

func (v *Reviews) projectExecution(r *request, w *workspace, out fields) error {
	id, ok := out["planId"].(string)
	if !ok {
		return nil
	}
	x, err := v.execution(r.ctx, r.tx, r.user, w.ID, r.profile, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if x.policy != w.Policy || x.revision != out["planRevision"] || x.expired || x.state == "cancelled" || out["status"] == "stopped" {
		out["nextAction"] = "review"
		return nil
	}
	x.project(out)
	out["nextAction"] = map[string]string{"waiting_module": "module_propose", "waiting_approval": "review", "validating": "wait", "waiting_summary": "summary_propose", "completed": "review"}[x.state]
	return nil
}

type submission struct {
	proposal
	plan.ExternalModule
	AssignmentID, StageID, CandidateID, ApprovalID, VersionID, ValidationRunID, BundleHash string
	Summary                                                                                json.RawMessage
}

func published(ctx context.Context, tx *sql.Tx, w, test, version string) error {
	var match string
	return tx.QueryRowContext(ctx, `SELECT t.id FROM tests t JOIN test_versions v ON v.test_id=t.id AND v.id=t.published_version_id
 WHERE t.workspace_id=$1 AND t.id=$2 AND v.id=$3 AND t.deleted_at IS NULL AND t.archived_at IS NULL FOR UPDATE OF t FOR SHARE OF v`, w, test, version).Scan(&match)
}

// Reserve the operation key before consuming an approval. A losing transaction
// sees the committed reference at READ COMMITTED and never enqueues again.
func (v *Reviews) execute(r *request, w *workspace, raw []byte) (fields, error) {
	var a submission
	if json.Unmarshal(raw, &a) != nil || strings.EqualFold(a.RequestID, a.ApprovalID) {
		return nil, core.ErrInvalid
	}
	if err := lockGrants(r, w); err != nil {
		return nil, err
	}
	ctx, tx := r.ctx, r.tx
	var current fields
	var err error
	if r.tool == "run_request" {
		err = published(ctx, tx, w.ID, a.TestID, a.VersionID)
	} else {
		current, err = snapshot(ctx, tx, r.user, w.ID, a.TestID, a.EditingSessionID)
		if err == nil && current["profileId"] != r.profile {
			return nil, core.ErrNotFound
		}
	}
	if err != nil {
		return nil, err
	}
	key := []any{r.user, w.ID, r.profile, r.tool, a.RequestID}
	hash := core.ScriptHash(string(raw))
	var prior string
	var data []byte
	err = tx.QueryRowContext(ctx, `INSERT INTO interactive_execution_receipt(user_id,workspace_id,profile_id,tool,request_id,input_hash)
 VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(user_id,workspace_id,profile_id,tool,request_id)
 DO UPDATE SET input_hash=interactive_execution_receipt.input_hash RETURNING input_hash,result`, append(key, hash)...).Scan(&prior, &data)
	if err != nil {
		return nil, err
	}
	if prior != hash {
		return nil, conflict
	}
	if data != nil {
		var result fields
		err = json.Unmarshal(data, &result)
		return result, err
	}
	result, err := v.apply(r, w, a, current)
	if err != nil {
		return nil, err
	}
	result["testId"] = a.TestID
	_, err = tx.ExecContext(ctx, `UPDATE interactive_execution_receipt SET result=$6 WHERE user_id=$1 AND workspace_id=$2 AND profile_id=$3 AND tool=$4 AND request_id=$5`, append(key, core.JSONText(result))...)
	return result, err
}

func (v *Reviews) consume(r *request, w *workspace, a submission, target, hash string) error {
	var old bool
	err := r.tx.QueryRowContext(r.ctx, `UPDATE interactive_approval SET consumed_at=now() WHERE id=$1 AND user_id=$2 AND workspace_id=$3
 AND profile_id=$4 AND tool=$5 AND test_id=$6 AND target_id=$7 AND snapshot_hash=$8 AND tool_version=$9 AND policy_revision=$10
 AND consumed_at IS NULL RETURNING expires_at<=now()`, a.ApprovalID, r.user, w.ID, r.profile, r.tool, a.TestID, target, hash, v.Version, w.Policy).Scan(&old)
	if errors.Is(err, sql.ErrNoRows) {
		return approvalRequired
	}
	if old {
		return expired
	}
	return err
}
func (v *Reviews) apply(r *request, w *workspace, a submission, current fields) (fields, error) {
	ctx, tx := r.ctx, r.tx
	if r.tool == "run_request" {
		if err := v.consume(r, w, a, a.VersionID, core.ScriptHash(a.VersionID)); err != nil {
			return nil, err
		}
		run, err := v.runs.QueueApproved(ctx, tx, a.TestID, a.VersionID)
		return fields{"runId": run.ID, "versionId": a.VersionID}, err
	}
	id, ok := current["planId"].(string)
	if !ok {
		return nil, core.ErrConflict
	}
	pl, d, s, err := v.plans.LockPlan(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if pl.Revision != a.PlanRevision || pl.BaseRevision != a.Revision || pl.ContextRevision != a.ContextRevision || d.Revision != a.Revision || s.ContextRevision != a.ContextRevision || s.WorkspaceID != w.ID {
		return nil, core.ErrConflict
	}
	x, err := v.execution(ctx, tx, r.user, w.ID, r.profile, id)
	if err != nil {
		return nil, err
	}
	if x.revision != pl.Revision || x.policy != w.Policy {
		return nil, core.ErrConflict
	}
	if x.expired {
		return nil, expired
	}
	switch r.tool {
	case "module_propose":
		if x.state != "waiting_module" || x.assignment != a.AssignmentID || x.stage != a.StageID {
			return nil, core.ErrConflict
		}
		candidate, err := v.plans.SubmitModule(ctx, tx, pl, w.ID, x.stage, x.hash, a.ExternalModule)
		return fields{"candidateId": candidate, "status": "waiting_approval"}, err
	case "validation_request":
		if x.state != "waiting_approval" || x.candidate != a.CandidateID {
			return nil, approvalRequired
		}
		if err = v.consume(r, w, a, x.candidate, x.hash); err != nil {
			return nil, err
		}
		run, err := v.plans.ValidateCandidate(ctx, tx, pl, w.ID, x.candidate, x.hash)
		return fields{"validationRunId": run}, err
	case "summary_propose":
		if x.state != "waiting_summary" || x.assignment != a.AssignmentID || x.bundle != a.BundleHash || x.validation != a.ValidationRunID {
			return nil, core.ErrConflict
		}
		run, err := v.plans.SubmitSummary(ctx, tx, pl, d, s, a.ValidationRunID, a.BundleHash, a.Summary)
		return fields{"summaryRunId": run, "status": "succeeded"}, err
	}
	return nil, core.ErrInvalid
}
