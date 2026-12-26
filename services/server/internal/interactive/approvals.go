package interactive

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/lib/pq"
	"github.com/whippet/whippet/services/server/internal/core"
	domain "github.com/whippet/whippet/services/server/internal/workspace"
)

type RunApproval struct{ ProfileID, TestID, VersionID string }
type ReviewAction struct {
	Action, PlanID, CandidateID string
	Revision, PlanRevision      int
	ContextRevision             int64
}

func (v *Reviews) grant(ctx context.Context, tx *sql.Tx, user, w, profile string, tools ...string) (int64, error) {
	for _, p := range v.Profiles {
		if p.ID != profile {
			continue
		}
		for _, name := range tools {
			if !slices.Contains(p.Tools, name) {
				return 0, nil
			}
		}
		var rev int64
		err := tx.QueryRowContext(ctx, `SELECT pol.revision FROM interactive_policy pol
 JOIN workspaces w ON w.id=pol.workspace_id
 JOIN workspace_memberships m ON m.workspace_id=w.id
 JOIN external_identity i ON i.user_id=m.user_id
 WHERE i.enabled AND i.issuer=$1 AND i.tenant=$2 AND m.user_id=$3 AND m.role IN ('qa','workspace_admin')
 AND w.id=$4 AND w.archive_status='active' AND w.lifecycle='active' AND w.scope_status='confirmed' AND w.canonical_config IS NOT NULL
 AND pol.profile_id=$5 AND pol.enabled AND pol.tools @> $6::text[] AND 'workspace_list'=ANY(pol.tools)
 AND pol.allowed_fields @> ARRAY['workspaceId','name'] FOR SHARE`, p.Issuer, p.Tenant, user, w, profile, pq.Array(tools)).Scan(&rev)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, nil
		}
		return rev, err
	}
	return 0, nil
}

func (v *Reviews) issue(ctx context.Context, tx *sql.Tx, user, w, profile, tool, test, target, hash string, policy int64) (fields, error) {
	id := core.NewID()
	var until time.Time
	err := tx.QueryRowContext(ctx, `INSERT INTO interactive_approval(id,user_id,workspace_id,profile_id,tool_version,policy_revision,tool,test_id,target_id,snapshot_hash)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING expires_at`, id, user, w, profile, v.Version, policy, tool, test, target, hash).Scan(&until)
	return fields{"approvalId": id, "approvalExpiresAt": until.UTC()}, err
}

func (v *Reviews) Approvals(ctx context.Context, w string, a *RunApproval) (map[string]any, error) {
	user := core.ActorFromContext(ctx).User.ID
	tx, err := v.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if a != nil {
		if !core.ValidID(a.TestID) || !core.ValidID(a.VersionID) || a.ProfileID == "" {
			return nil, core.ErrInvalid
		}
		policy, err := v.grant(ctx, tx, user, w, a.ProfileID, "run_request")
		if err != nil {
			return nil, err
		}
		if policy == 0 {
			return nil, core.ErrForbidden
		}
		if err = published(ctx, tx, w, a.TestID, a.VersionID); err != nil {
			return nil, core.DBError(err)
		}
		// published locks the test, serializing approval issuance across Web tabs.
		var id string
		var until time.Time
		err = tx.QueryRowContext(ctx, `SELECT id,expires_at FROM interactive_approval
 WHERE user_id=$1 AND workspace_id=$2 AND profile_id=$3 AND tool_version=$4 AND policy_revision=$5
 AND tool='run_request' AND test_id=$6 AND target_id=$7 AND consumed_at IS NULL AND expires_at>now()
 ORDER BY expires_at DESC LIMIT 1`, user, w, a.ProfileID, v.Version, policy, a.TestID, a.VersionID).Scan(&id, &until)
		if err == nil {
			return fields{"approvalId": id, "approvalExpiresAt": until.UTC()}, tx.Commit()
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		out, err := v.issue(ctx, tx, user, w, a.ProfileID, "run_request", a.TestID, a.VersionID, core.ScriptHash(a.VersionID), policy)
		if err != nil {
			return nil, err
		}
		return out, tx.Commit()
	}
	profiles := []string{}
	items := []fields{}
	for _, p := range v.Profiles {
		for _, tool := range []string{"run_request", "validation_request"} {
			policy, err := v.grant(ctx, tx, user, w, p.ID, tool)
			if err != nil {
				return nil, err
			}
			if policy == 0 {
				continue
			}
			if tool == "run_request" {
				profiles = append(profiles, p.ID)
			}
			rows, err := tx.QueryContext(ctx, `SELECT a.id,a.test_id,a.target_id,a.expires_at FROM interactive_approval a JOIN tests t ON t.id=a.test_id AND t.workspace_id=a.workspace_id
 WHERE a.user_id=$1 AND a.workspace_id=$2 AND a.profile_id=$3 AND a.tool=$4 AND a.policy_revision=$5 AND a.tool_version=$6
 AND a.consumed_at IS NULL AND a.expires_at>now() AND t.deleted_at IS NULL AND t.archived_at IS NULL
 AND ((a.tool='run_request' AND t.published_version_id=a.target_id) OR (a.tool='validation_request' AND EXISTS(
 SELECT 1 FROM interactive_execution e JOIN plans pl ON pl.id=e.plan_id AND pl.revision=e.plan_revision
 WHERE pl.test_id=t.id AND pl.status='running' AND e.state='waiting_approval' AND e.candidate_id=a.target_id AND e.expires_at>now())))
 ORDER BY a.expires_at`, user, w, p.ID, tool, policy, v.Version)
			if err != nil {
				return nil, err
			}
			for rows.Next() {
				var id, test, target string
				var until time.Time
				if err = rows.Scan(&id, &test, &target, &until); err != nil {
					rows.Close()
					return nil, err
				}
				item := fields{"approvalId": id, "approvalExpiresAt": until.UTC(), "testId": test, "profileId": p.ID, "tool": tool}
				if tool == "run_request" {
					item["versionId"] = target
				} else {
					item["candidateId"] = target
				}
				items = append(items, item)
			}
			rows.Close()
			if err = rows.Err(); err != nil {
				return nil, err
			}
		}
	}
	return fields{"items": items, "runProfiles": profiles}, tx.Commit()
}

func (v *Reviews) webExecution(ctx context.Context, tx *sql.Tx, user, w string, out fields) error {
	id, ok := out["planId"].(string)
	if !ok {
		return nil
	}
	profile := out["profileId"].(string)
	actions := []string{}
	out["externalActions"] = actions
	policy, err := v.grant(ctx, tx, user, w, profile, "plan_get", "module_propose", "validation_request", "summary_propose")
	if err != nil {
		return err
	}
	if out["status"] == "draft" {
		if policy != 0 {
			out["externalActions"] = []string{"confirm"}
		}
		return nil
	}
	x, err := v.execution(ctx, tx, user, w, profile, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if x.state == "cancelled" {
		out["externalStatus"] = "cancelled"
		return nil
	}
	if out["status"] == "stopped" {
		out["externalStatus"] = "stopped"
		out["externalActions"] = []string{"cancel"}
		if x.state == "validating" && policy == x.policy && x.validation != "" {
			var failed bool
			if err := tx.QueryRowContext(ctx, "SELECT status IN ('failed','timed_out') AND slot_released AND NOT cancel_requested FROM runs WHERE id=$1", x.validation).Scan(&failed); err != nil {
				return err
			}
			if failed {
				out["externalActions"] = []string{"confirm", "cancel"}
			}
		}
		return nil
	}
	if x.revision != out["planRevision"] {
		return nil
	}
	out["externalStatus"] = x.state
	if x.state == "completed" {
		return nil
	}
	actions = append(actions, "cancel")
	if x.state == "waiting_summary" || x.state == "waiting_module" {
		actions = append(actions, "background")
	}
	if x.expired {
		out["externalStatus"] = "expired"
	}
	if policy == x.policy {
		x.project(out)
		delete(out, "assignmentId")
		if !x.expired && x.state == "waiting_approval" {
			var aid string
			var until time.Time
			err = tx.QueryRowContext(ctx, `SELECT id,expires_at FROM interactive_approval WHERE user_id=$1 AND workspace_id=$2 AND profile_id=$3 AND tool_version=$4
 AND policy_revision=$5 AND tool='validation_request' AND target_id=$6 AND consumed_at IS NULL AND expires_at>now() ORDER BY expires_at DESC LIMIT 1`, user, w, profile, v.Version, policy, x.candidate).Scan(&aid, &until)
			if errors.Is(err, sql.ErrNoRows) {
				actions = append(actions, "approve_validation")
			} else if err != nil {
				return err
			} else {
				out["approvalId"] = aid
				out["approvalExpiresAt"] = until.UTC()
			}
		}
	}
	out["externalActions"] = actions
	return nil
}

func (v *Reviews) Act(ctx context.Context, w, id string, a ReviewAction) (map[string]any, error) {
	if !core.ValidID(id) || !core.ValidID(a.PlanID) || a.PlanRevision < 1 || a.Revision < 1 || a.ContextRevision < 0 || (a.Action == "approve_validation") != (a.CandidateID != "") {
		return nil, core.ErrInvalid
	}
	user := core.ActorFromContext(ctx).User.ID
	tx, err := v.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = domain.RequireActiveWorkspace(ctx, tx, w); err != nil {
		return nil, err
	}
	out, err := review(ctx, tx, user, w, id, "")
	if err != nil {
		return nil, err
	}
	if out["planId"] != a.PlanID || out["planRevision"] != a.PlanRevision || out["revision"] != a.Revision || out["contextRevision"] != a.ContextRevision {
		return nil, core.ErrConflict
	}
	profile := out["profileId"].(string)
	pl, d, s, err := v.plans.LockPlan(ctx, tx, a.PlanID)
	if err != nil {
		return nil, err
	}
	if pl.BaseRevision != d.Revision || pl.ContextRevision != s.ContextRevision || pl.Revision != a.PlanRevision || d.Revision != a.Revision || s.ContextRevision != a.ContextRevision || s.WorkspaceID != w {
		return nil, core.ErrConflict
	}
	if err = v.webExecution(ctx, tx, user, w, out); err != nil {
		return nil, err
	}
	actions, _ := out["externalActions"].([]string)
	if !slices.Contains(actions, a.Action) {
		return nil, core.ErrConflict
	}
	switch a.Action {
	case "confirm":
		if pl.Status == "stopped" {
			err = v.plans.ReopenExternal(ctx, tx, pl)
			break
		}
		var original bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM interactive_receipt WHERE user_id=$1 AND profile_id=$2 AND workspace_id=$3 AND plan_id=$4 AND plan_revision=$5 AND tool='plan_propose')`, user, profile, w, pl.ID, pl.Revision).Scan(&original)
		if err != nil {
			return nil, err
		}
		if !original {
			return nil, core.ErrConflict
		}
		policy, e := v.grant(ctx, tx, user, w, profile, "plan_get", "module_propose", "validation_request", "summary_propose")
		if e != nil {
			return nil, e
		}
		if policy == 0 {
			return nil, core.ErrForbidden
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO interactive_execution(plan_id,user_id,workspace_id,profile_id,tool_version,policy_revision,plan_revision,state,snapshot_hash)
 VALUES($1,$2,$3,$4,$5,$6,$7,'validating',$8)`, pl.ID, user, w, profile, v.Version, policy, pl.Revision+1, core.ScriptHash(core.JSONText(pl.Stages)))
		if err == nil {
			_, err = v.plans.ConfirmLocked(ctx, tx, pl, d, s, pl.Revision, "")
		}
	case "approve_validation":
		x, e := v.execution(ctx, tx, user, w, profile, pl.ID)
		if e != nil {
			return nil, e
		}
		if x.candidate != a.CandidateID {
			return nil, core.ErrConflict
		}
		_, err = v.issue(ctx, tx, user, w, profile, "validation_request", pl.TestID, x.candidate, x.hash, x.policy)
	case "cancel":
		_, err = v.plans.CancelLocked(ctx, tx, pl)
	case "background":
		_, err = tx.ExecContext(ctx, "DELETE FROM interactive_execution WHERE plan_id=$1", pl.ID)
		if err == nil {
			err = v.plans.ResumeBackground(ctx, tx, pl, d, s)
		}
	default:
		return nil, core.ErrInvalid
	}
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return v.Web(ctx, w, id, "", "")
}
