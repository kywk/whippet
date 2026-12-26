package interactive

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/lib/pq"
	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/plan"
	"github.com/whippet/whippet/services/server/internal/testcase"
	domain "github.com/whippet/whippet/services/server/internal/workspace"
)

type proposal struct {
	WorkspaceID, RequestID, TestID, EditingSessionID, Name, Description string
	Revision, PlanRevision                                              int
	ContextRevision                                                     int64
	Stages                                                              []plan.PlanStageInput
}

var conflict = errors.New("request_conflict")

func proposalError(err error) string {
	switch {
	case errors.Is(err, expired), errors.Is(err, approvalRequired):
		return err.Error()
	case err == nil:
		return ""
	case errors.Is(err, conflict):
		return "request_conflict"
	case errors.Is(err, core.ErrConflict):
		return "stale_revision"
	case errors.Is(err, core.ErrInvalid):
		return "invalid_input"
	case errors.Is(err, core.ErrNotFound), errors.Is(err, sql.ErrNoRows), errors.Is(err, testcase.ErrTestArchived):
		return "not_found"
	case errors.Is(err, core.ErrForbidden), errors.Is(err, domain.ErrScopeConfirmation):
		return "forbidden"
	default:
		return "temporarily_unavailable"
	}
}

func (s *service) proposal(r *request, raw []byte, write bool) (any, []resource, string) {
	var a proposal
	if json.Unmarshal(raw, &a) != nil {
		return nil, nil, "invalid_input"
	}
	for _, w := range r.visible {
		if !strings.EqualFold(w.ID, a.WorkspaceID) || !slices.Contains(w.tools, r.tool) {
			continue
		}
		var result fields
		var err error
		if write && r.tool != "draft_create" && r.tool != "plan_propose" {
			result, err = s.reviews.execute(r, &w, raw)
		} else if write {
			result, err = s.reviews.submit(r, &w, a, core.ScriptHash(string(raw)))
		} else {
			result, err = snapshot(r.ctx, r.tx, r.user, w.ID, a.TestID, a.EditingSessionID)
			if err == nil && r.tool == "plan_get" && result["profileId"] == r.profile {
				err = s.reviews.projectExecution(r, &w, result)
			}
		}
		ref := w.resource
		if err != nil {
			return nil, []resource{ref}, proposalError(err)
		}
		ref.ObjectID, _ = result["testId"].(string)
		if ref.ObjectID == "" {
			ref.ObjectID, _ = result["reviewId"].(string)
		}
		ref.VersionID, _ = result["versionId"].(string)
		ref.DraftRevision, _ = result["revision"].(int)
		ref.PlanID, _ = result["planId"].(string)
		ref.PlanRevision, _ = result["planRevision"].(int)
		if r.tool != "plan_get" {
			delete(result, "stages")
		}
		if r.tool == "plan_propose" && result["status"] == "draft" {
			result["status"] = "awaiting_confirmation"
		}
		for _, key := range []string{"name", "description"} {
			if text, ok := result[key].(string); ok {
				result[key] = safeName(text)
			}
		}
		if r.tool == "plan_propose" || r.tool == "draft_create" {
			delete(result, "name")
			delete(result, "description")
		}
		out := w.project(result)
		if !fits(out) {
			delete(out, "stages")
		}
		return out, []resource{ref}, ""
	}
	return nil, nil, "not_found"
}

// Write transactions run at READ COMMITTED so a concurrent INSERT ... ON
// CONFLICT can see the winner on the next statement. Lock the live grants first.
func lockGrants(r *request, w *workspace) error {
	if err := domain.RequireConfirmedScope(r.ctx, r.tx, w.ID); err != nil {
		return err
	}
	return r.tx.QueryRowContext(r.ctx, `SELECT pol.revision,pol.allowed_fields FROM external_identity i
 JOIN workspace_memberships m ON m.user_id=i.user_id
 JOIN workspaces w ON w.id=m.workspace_id
 JOIN interactive_policy pol ON pol.workspace_id=w.id
 WHERE i.issuer=$1 AND i.tenant=$2 AND i.subject=$3 AND i.user_id=$4 AND i.enabled
 AND w.id=$5 AND w.archive_status='active' AND m.role IN ('qa','workspace_admin')
 AND pol.profile_id=$6 AND pol.enabled AND $7=ANY(pol.tools) AND 'workspace_list'=ANY(pol.tools)
 AND pol.allowed_fields @> ARRAY['workspaceId','name'] FOR SHARE`,
		r.issuer, r.tenant, r.subject, r.user, w.ID, r.profile, r.tool).Scan(&w.Policy, pq.Array(&w.fields))
}

func (v *Reviews) submit(r *request, w *workspace, a proposal, hash string) (fields, error) {
	if err := lockGrants(r, w); err != nil {
		return nil, err
	}
	ctx, tx := r.ctx, r.tx
	id := core.NewID()
	key := []any{r.user, r.profile, w.ID, r.tool, a.RequestID}
	res, err := tx.ExecContext(ctx, `INSERT INTO interactive_receipt(user_id,profile_id,workspace_id,tool,request_id,id,input_hash)
 VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT (user_id,profile_id,workspace_id,tool,request_id) DO NOTHING`, append(key, id, hash)...)
	if err != nil {
		return nil, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return nil, err
	}
	if n == 0 {
		var prior string
		var originalID sql.NullString
		var originalRevision sql.NullInt64
		err = tx.QueryRowContext(ctx, `SELECT id,input_hash,plan_id,plan_revision FROM interactive_receipt WHERE user_id=$1 AND profile_id=$2 AND workspace_id=$3 AND tool=$4 AND request_id=$5`, key...).Scan(&id, &prior, &originalID, &originalRevision)
		if err != nil {
			return nil, err
		}
		if prior != hash {
			return nil, conflict
		}
		// A replay must never attribute a newer Plan to the original request.
		current, e := review(ctx, tx, r.user, w.ID, id, "")
		if e != nil {
			return nil, e
		}
		if r.tool == "plan_propose" && (current["planId"] != originalID.String || current["planRevision"] != int(originalRevision.Int64) || current["revision"] != a.Revision || current["contextRevision"] != a.ContextRevision+1) {
			return fields{"testId": a.TestID, "editingSessionId": a.EditingSessionID, "revision": a.Revision, "contextRevision": a.ContextRevision + 1, "planId": originalID.String, "planRevision": int(originalRevision.Int64), "status": "superseded", "nextAction": "plan_get"}, nil
		}
		return current, nil
	}
	if r.tool == "draft_create" {
		a.Name = strings.TrimSpace(a.Name)
		if !core.ValidOutputText(a.Name, 200) || !core.ValidOutputText(a.Description, 16384) {
			return nil, core.ErrInvalid
		}
		match, e := author.SimilarPublishedTest(ctx, tx, w.ID, a.Name, a.Description)
		if e != nil {
			return nil, e
		}
		if match != "" {
			if _, err = tx.ExecContext(ctx, `INSERT INTO interactive_review(receipt_id,similar_test_id,name,description) VALUES($1,$2,$3,$4)`, id, match, a.Name, a.Description); err != nil {
				return nil, err
			}
			_, err = tx.ExecContext(ctx, `UPDATE interactive_receipt SET status='review_required' WHERE id=$1`, id)
		} else {
			err = v.create(ctx, tx, id, w.ID, a.Name, a.Description)
		}
	} else {
		if _, err = snapshot(ctx, tx, r.user, w.ID, a.TestID, a.EditingSessionID); err != nil {
			return nil, err
		}
		p, e := v.plans.ProposeInTx(ctx, tx, a.TestID, a.EditingSessionID, a.Revision, a.PlanRevision, a.ContextRevision, a.Stages)
		if e != nil {
			return nil, e
		}
		_, err = tx.ExecContext(ctx, `UPDATE interactive_receipt SET status='proposed',test_id=$2,editing_session_id=$3,plan_id=$4,plan_revision=$5 WHERE id=$1`, id, p.TestID, p.EditingSessionID, p.ID, p.Revision)
	}
	if err != nil {
		return nil, err
	}
	return review(ctx, tx, r.user, w.ID, id, "")
}

func (v *Reviews) create(ctx context.Context, tx *sql.Tx, id, workspaceID, name, description string) error {
	test, err := testcase.InsertPlatformTest(ctx, tx, workspaceID, name, description, "usecase", nil)
	if err != nil {
		return err
	}
	session, _, err := v.tests.StartEditingSessionInTx(ctx, tx, test.ID, "ai")
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE interactive_receipt SET status='created',test_id=$2,editing_session_id=$3 WHERE id=$1`, id, test.ID, session.ID)
	return err
}
