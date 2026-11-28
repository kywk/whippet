package server

import (
	"context"
	"database/sql"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/lib/pq"
)

type TeamAssignment struct {
	SupervisorID      string `json:"supervisorId"`
	WorkerID          string `json:"workerId"`
	WorkspaceID       string `json:"workspaceId"`
	AssignmentVersion int    `json:"assignmentVersion"`
}

type teamAttempt struct {
	TeamAssignment
	AttemptID string  `json:"attemptId"`
	NodeID    *string `json:"nodeId"`
	LeaseID   *string `json:"leaseId"`
}

type runTeam struct {
	Mode           string            `json:"mode"`
	DispatchID     *string           `json:"dispatchId"`
	OfferExpiresAt *time.Time        `json:"offerExpiresAt"`
	Attempt        *teamAttempt      `json:"attempt"`
	Reclaimed      *bool             `json:"reclaimed"`
	Cancellation   *teamCancellation `json:"cancellation"`
	Reason         *string           `json:"reason"`
}

type teamCancellation struct {
	RequestID   string     `json:"requestId"`
	State       string     `json:"state"`
	RequestedAt time.Time  `json:"requestedAt"`
	ResolvedAt  *time.Time `json:"resolvedAt"`
}

type teamRouting struct {
	WorkspaceID string   `json:"workspaceId"`
	Revision    int      `json:"revision"`
	RunKinds    []string `json:"runKinds"`
}

func readTeamRouting(ctx context.Context, tx *sql.Tx, id string, lock bool) (teamRouting, error) {
	query := `SELECT team_routing_revision,team_run_kinds FROM workspaces WHERE id=$1`
	if lock {
		query += ` FOR NO KEY UPDATE`
	}
	r := teamRouting{WorkspaceID: id}
	var kinds pq.StringArray
	err := tx.QueryRowContext(ctx, query, id).Scan(&r.Revision, &kinds)
	r.RunKinds = kinds
	return r, dbError(err)
}

func (a *API) teamRoutingHTTP(w http.ResponseWriter, r *http.Request, p *Postgres, actor platformActor) {
	id := strings.ToLower(r.PathValue("workspaceId"))
	if !ValidID(id) {
		a.failTeamAdmin(w, r, actor, ErrInvalid)
		return
	}
	update := r.Method == http.MethodPut
	var args struct {
		Revision int      `json:"revision"`
		RunKinds []string `json:"runKinds"`
	}
	if update && (readTeamBody(w, r, &args, nil, "revision", "runKinds") != nil ||
		!validTeamVersion(args.Revision) || !validTeamEnum(args.RunKinds, teamRunKinds)) {
		a.failTeamAdmin(w, r, actor, ErrInvalid)
		return
	}
	ctx := r.Context()
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		a.failTeamAdmin(w, r, actor, err)
		return
	}
	defer tx.Rollback()
	if err = lockSiteAISuperAdmin(ctx, tx, actor); err != nil {
		a.failTeamAdmin(w, r, actor, err)
		return
	}
	routing, err := readTeamRouting(ctx, tx, id, update)
	if err == nil && update {
		err = changeTeamRouting(ctx, tx, actor, &routing, args.Revision, args.RunKinds)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		a.failTeamAdmin(w, r, actor, err)
		return
	}
	writeJSON(w, 200, routing)
}

func changeTeamRouting(ctx context.Context, tx *sql.Tx, actor platformActor, current *teamRouting, expected int, kinds []string) error {
	if current.Revision != expected {
		return errSiteAIStale
	}
	status, err := lockWorkspaceWorkStatus(ctx, tx, current.WorkspaceID)
	if err != nil {
		return err
	}
	if err = status.workError(); err != nil {
		return err
	}
	if slices.Equal(kinds, current.RunKinds) || (len(kinds) == len(current.RunKinds) && allTeamKinds(kinds, current.RunKinds)) {
		return nil
	}
	_, err = tx.ExecContext(ctx, `UPDATE workspaces SET team_run_kinds=$2,team_routing_revision=team_routing_revision+1 WHERE id=$1`,
		current.WorkspaceID, pq.Array(kinds))
	if err != nil {
		return err
	}
	current.Revision, current.RunKinds = expected+1, kinds
	return recordSiteAIAction(ctx, tx, actor, "set_routing", "routing", current.WorkspaceID, &current.WorkspaceID, nil)
}

func allTeamKinds(kinds, available []string) bool {
	for _, kind := range kinds {
		if !slices.Contains(available, kind) {
			return false
		}
	}
	return true
}

func setQueuedTeamAuthorRoute(ctx context.Context, tx *sql.Tx, id string, selected *siteAIRunBinding) error {
	if selected != nil {
		return nil
	}
	_, err := tx.ExecContext(ctx, `UPDATE runs SET team_mode=whippet_team_route(workspace_id,kind,author_engine) WHERE id=$1`, id)
	return err
}
