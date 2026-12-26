package interactive

import (
	"context"
	"database/sql"
	"encoding/json"
	"maps"

	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/identity"
	"github.com/whippet/whippet/services/server/internal/plan"
	"github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
	domain "github.com/whippet/whippet/services/server/internal/workspace"
)

type Reviews struct {
	db       *sql.DB
	tests    *testcase.Service
	plans    *plan.Service
	runs     *run.Service
	Profiles []identity.Profile
	Version  string
}

func NewReviews(db *sql.DB, tests *testcase.Service, plans *plan.Service, runs *run.Service) *Reviews {
	return &Reviews{db: db, tests: tests, plans: plans, runs: runs}
}

// An editing session has one external creator. Native sessions do not imply
// delegated editing rights. Never return scripts, literals or author errors.
func snapshot(ctx context.Context, tx *sql.Tx, user, w, test, session string) (fields, error) {
	var name, description, id, profile, pid, status string
	var rev, pr int
	var cr int64
	var raw []byte
	err := tx.QueryRowContext(ctx, `SELECT t.name,COALESCE(t.description,''),d.current_revision,e.context_revision,
 COALESCE(latest.id,c.id),COALESCE(latest.profile_id,c.profile_id),COALESCE(p.id::text,''),COALESCE(p.revision,0),COALESCE(p.status,'draft'),COALESCE(p.stages,'[]')
 FROM tests t JOIN editing_sessions e ON e.test_id=t.id
 JOIN drafts d ON d.test_id=t.id AND d.editing_session_id=e.id
 JOIN draft_revisions dr ON dr.test_id=t.id AND dr.revision=d.current_revision
 JOIN interactive_receipt c ON c.editing_session_id=e.id AND c.test_id=t.id AND c.tool='draft_create'
 LEFT JOIN plans p ON p.test_id=t.id AND p.editing_session_id=e.id
 LEFT JOIN LATERAL (SELECT id,profile_id FROM interactive_receipt
 WHERE editing_session_id=e.id AND tool='plan_propose' AND user_id=c.user_id
 ORDER BY plan_revision DESC LIMIT 1) latest ON true
 WHERE t.id=$1 AND e.id=$2 AND t.workspace_id=$3 AND c.workspace_id=$3 AND c.user_id=$4
 AND t.deleted_at IS NULL AND t.archived_at IS NULL AND t.kind='usecase' AND e.status='active' AND dr.script_origin='ai'`, test, session, w, user).Scan(&name, &description, &rev, &cr, &id, &profile, &pid, &pr, &status, &raw)
	if err != nil {
		return nil, core.DBError(err)
	}
	out := fields{"testId": test, "editingSessionId": session, "revision": rev, "contextRevision": cr, "planRevision": pr, "status": status, "name": name, "description": description, "nextAction": "plan_propose", "profileId": profile, "reviewId": id}
	if pid != "" {
		var stages []plan.PlanStage
		if err = json.Unmarshal(raw, &stages); err != nil {
			return nil, err
		}
		items := []fields{}
		for _, s := range stages {
			items = append(items, fields{"id": safeName(s.ID), "title": safeName(s.Title), "action": s.Action, "status": s.Status})
		}
		out["planId"], out["stages"] = pid, items
		out["nextAction"] = map[string]string{"draft": "review", "stopped": "review", "confirmed": "review", "running": "wait", "composed": "review", "done": "complete"}[status]
	}
	out["reviewUrl"] = reviewURL(w, id)
	return out, nil
}

func reviewURL(w, id string) string { return "/?workspaceId=" + w + "&interactiveReviewId=" + id }

func review(ctx context.Context, tx *sql.Tx, user, w, id, session string) (fields, error) {
	var profile, status, test, editing string
	err := tx.QueryRowContext(ctx, `SELECT id,profile_id,status,COALESCE(test_id::text,''),COALESCE(editing_session_id::text,'')
 FROM interactive_receipt WHERE user_id=$1 AND workspace_id=$2 AND
 (id=NULLIF($3,'')::uuid OR editing_session_id=NULLIF($4,'')::uuid)
 ORDER BY plan_revision DESC NULLS LAST LIMIT 1`, user, w, id, session).Scan(&id, &profile, &status, &test, &editing)
	if err != nil {
		return nil, core.DBError(err)
	}
	out := fields{"workspaceId": w, "userId": user, "status": status}
	var name, description string
	switch status {
	case "review_required":
		var match, title string
		err = tx.QueryRowContext(ctx, `SELECT r.name,r.description,t.id,t.name FROM interactive_review r JOIN tests t ON t.id=r.similar_test_id
 WHERE r.receipt_id=$1 AND t.workspace_id=$2 AND t.deleted_at IS NULL AND t.archived_at IS NULL AND t.published_version_id IS NOT NULL`, id, w).Scan(&name, &description, &match, &title)
		out["name"], out["description"], out["similarTestId"], out["similarName"] = name, description, match, title
	case "reused":
		err = tx.QueryRowContext(ctx, `SELECT name,COALESCE(description,'') FROM tests WHERE id=$1 AND workspace_id=$2 AND deleted_at IS NULL AND archived_at IS NULL AND published_version_id IS NOT NULL`, test, w).Scan(&name, &description)
		out["testId"], out["name"], out["description"] = test, name, description
	default:
		data, e := snapshot(ctx, tx, user, w, test, editing)
		if e != nil {
			return nil, e
		}
		maps.Copy(out, data)
	}
	if err != nil {
		return nil, core.DBError(err)
	}
	out["profileId"], out["reviewId"], out["reviewUrl"] = profile, id, reviewURL(w, id)
	return out, nil
}

func (v *Reviews) Web(ctx context.Context, w, id, session, choice string) (map[string]any, error) {
	user := core.ActorFromContext(ctx).User.ID
	tx, err := v.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if choice != "" {
		if err = v.choose(ctx, tx, user, w, id, choice); err != nil {
			return nil, err
		}
	}
	out, err := review(ctx, tx, user, w, id, session)
	if err != nil {
		return nil, err
	}
	effects, missing, sources := []string{}, []string{}, []fields{}
	if items, ok := out["stages"].([]fields); ok {
		for _, item := range items {
			if item["action"] != "reuse" {
				effects = append(effects, "module-authoring", "module-validation")
				break
			}
		}
		effects = append(effects, "e2e", "acceptance-summary")
		route, e := agentaccess.NewService(v.db).ResolveRoute(ctx, tx, agentaccess.RouteRequest{WorkspaceID: w, Role: agentaccess.RoleQAAuthor})
		if e != nil {
			if agentaccess.CodeOf(e) == "" {
				return nil, e
			}
			missing = append(missing, "qa-author")
		} else {
			var name string
			if err = tx.QueryRowContext(ctx, `SELECT name FROM agent_sources WHERE id=$1`, route.SourceID).Scan(&name); err != nil {
				return nil, err
			}
			sources = append(sources, fields{"role": route.Role, "sourceId": route.SourceID, "kind": route.SourceKind, "name": name})
		}
	}
	out["effects"], out["missing"], out["sources"] = effects, missing, sources
	if err = v.webExecution(ctx, tx, user, w, out); err != nil {
		return nil, err
	}
	return out, tx.Commit()
}

func (v *Reviews) choose(ctx context.Context, tx *sql.Tx, user, w, id, choice string) error {
	if err := domain.RequireActiveWorkspace(ctx, tx, w); err != nil {
		return err
	}
	if err := domain.RequireConfirmedScope(ctx, tx, w); err != nil {
		return err
	}
	var name, description, target string
	err := tx.QueryRowContext(ctx, `SELECT r.name,r.description,t.id FROM interactive_receipt c
 JOIN interactive_review r ON r.receipt_id=c.id JOIN tests t ON t.id=r.similar_test_id AND t.workspace_id=c.workspace_id
 JOIN workspace_memberships m ON m.workspace_id=c.workspace_id AND m.user_id=c.user_id
 WHERE c.id=$1 AND c.workspace_id=$2 AND c.user_id=$3 AND c.status='review_required'
 AND m.role IN ('qa','workspace_admin') AND t.deleted_at IS NULL AND t.archived_at IS NULL AND t.published_version_id IS NOT NULL
 FOR UPDATE OF c FOR SHARE OF m,t`, id, w, user).Scan(&name, &description, &target)
	if err != nil {
		return core.DBError(err)
	}
	switch choice {
	case "reuse":
		_, err = tx.ExecContext(ctx, `UPDATE interactive_receipt SET status='reused',test_id=$2 WHERE id=$1`, id, target)
	case "continue":
		err = v.create(ctx, tx, id, w, name, description)
	default:
		return core.ErrInvalid
	}
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM interactive_review WHERE receipt_id=$1`, id)
	return err
}
