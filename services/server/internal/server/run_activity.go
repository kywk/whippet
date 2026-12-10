package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"time"

	"github.com/lib/pq"
)

const maxRunActivityTestIDs = 100

type runActivityItem struct {
	ID                string              `json:"id"`
	TestID            string              `json:"testId"`
	Status            string              `json:"status"`
	Kind              string              `json:"kind"`
	CreatedAt         time.Time           `json:"createdAt"`
	StartedAt         *time.Time          `json:"startedAt,omitempty"`
	FinishedAt        *time.Time          `json:"finishedAt,omitempty"`
	EditingSessionID  *string             `json:"editingSessionId"`
	DraftRevision     *int                `json:"draftRevision,omitempty"`
	ReportURL         string              `json:"reportUrl,omitempty"`
	AuthorMode        string              `json:"authorMode,omitempty"`
	AuthorEngine      string              `json:"authorEngine"`
	AuthorPartial     *runActivityPartial `json:"authorPartial,omitempty"`
	AuthorRepliedOnly bool                `json:"authorRepliedOnly,omitempty"`
	ProgressEvents    []string            `json:"progressEvents,omitempty"`
}

type runActivityPartial struct {
	Reason string `json:"reason"`
}

type runActivityStore interface {
	workspaceRunActivity(context.Context, string, []string) ([]runActivityItem, error)
	workspaceRunActivitySnapshot(context.Context, string, historyPageQuery) (runActivitySnapshot, error)
	workspaceRunActivityChanges(context.Context, string, activityCursor, int) (runActivityChanges, error)
	workspaceFormalRuns(context.Context, string, historyPageQuery) (workspaceFormalRunPage, error)
}

func (a *API) runActivity(w http.ResponseWriter, r *http.Request) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	testIDs := query["testId"]
	if err != nil || len(testIDs) > maxRunActivityTestIDs {
		a.fail(w, ErrInvalid)
		return
	}
	for _, id := range testIDs {
		if !ValidID(id) {
			a.fail(w, ErrInvalid)
			return
		}
	}
	store, ok := a.store.(runActivityStore)
	if !ok {
		a.fail(w, ErrConflict)
		return
	}
	ctx := r.Context()
	workspaceID := workspaceGrantFromContext(ctx).workspaceID
	if query.Has("view") {
		if len(query["view"]) != 1 || len(testIDs) > 0 {
			a.fail(w, ErrInvalid)
			return
		}
		a.boundedRunActivity(w, r, store, workspaceID, query)
		return
	}
	items, err := store.workspaceRunActivity(ctx, workspaceID, testIDs)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (a *API) boundedRunActivity(w http.ResponseWriter, r *http.Request, store runActivityStore, workspaceID string, query url.Values) {
	options, err := parseHistoryPageQuery(query)
	if err != nil || query.Get("view") != "changes" && query.Has("cursor") {
		a.fail(w, ErrInvalid)
		return
	}
	ctx := r.Context()
	var result any
	switch query.Get("view") {
	case "summary":
		result, err = store.workspaceRunActivitySnapshot(ctx, workspaceID, options)
	case "changes":
		cursor, parseErr := parseActivityCursor(query.Get("cursor"), workspaceID)
		if parseErr != nil || len(query["cursor"]) != 1 || options.after != "" {
			a.fail(w, ErrInvalid)
			return
		}
		result, err = store.workspaceRunActivityChanges(ctx, workspaceID, cursor, options.limit)
	case "formal":
		result, err = store.workspaceFormalRuns(ctx, workspaceID, options)
	default:
		err = ErrInvalid
	}
	if err != nil {
		a.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}

func runActivityColumns(progress string) string {
	return `r.id,r.test_id,r.status,r.kind,r.created_at,r.started_at,r.finished_at,r.editing_session_id,r.draft_revision,` +
		runReportURL + `,` + runAuthorMode + `,CASE WHEN EXISTS(SELECT FROM gateway_author_dispatches route WHERE route.run_id=r.id AND route.capability='whippet.author.external') THEN 'external' ELSE 'builtin' END,
    CASE WHEN r.author_partial IS NOT NULL THEN COALESCE(r.author_partial->>'reason','') END,` + runAuthorRepliedOnly + `,` + progress
}

const runActivityActive = `('queued','dispatched','running','collecting','cancelling')`
const runActivityTerminal = `('succeeded','failed','cancelled','timed_out','interrupted')`

func activeRunProgress(events string) string {
	return `CASE WHEN r.kind='author' AND r.attempt_id IS NOT NULL AND r.status IN ` + runActivityActive + ` THEN ` + events + ` END`
}

func (p *Postgres) workspaceRunActivity(ctx context.Context, workspaceID string, testIDs []string) ([]runActivityItem, error) {
	if err := authorizeWorkspace(ctx, workspaceID); err != nil {
		return nil, err
	}
	query := `SELECT ` + runActivityColumns(activeRunProgress(runProgressEvents)) + `
    FROM runs r JOIN tests t ON t.id=r.test_id AND t.workspace_id=r.workspace_id
    WHERE r.workspace_id=$1 AND t.deleted_at IS NULL`
	args := []any{workspaceID}
	if len(testIDs) > 0 {
		query += ` AND r.test_id=ANY($2::uuid[])`
		args = append(args, pq.Array(testIDs))
	}
	return readRunActivityItems(ctx, p.DB, query+` ORDER BY r.queue_seq DESC`, args...)
}

func readRunActivityItems(ctx context.Context, db queryDB, query string, args ...any) ([]runActivityItem, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []runActivityItem{}
	for rows.Next() {
		item, err := scanRunActivityItem(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func scanRunActivityItem(row scanner, extra ...any) (runActivityItem, error) {
	var item runActivityItem
	var partialReason *string
	var events []byte
	fields := []any{&item.ID, &item.TestID, &item.Status, &item.Kind, &item.CreatedAt, &item.StartedAt, &item.FinishedAt,
		&item.EditingSessionID, &item.DraftRevision, &item.ReportURL, &item.AuthorMode, &item.AuthorEngine,
		&partialReason, &item.AuthorRepliedOnly, &events}
	if err := row.Scan(append(fields, extra...)...); err != nil {
		return item, err
	}
	if partialReason != nil {
		item.AuthorPartial = &runActivityPartial{Reason: *partialReason}
	}
	if len(events) > 0 {
		if err := json.Unmarshal(events, &item.ProgressEvents); err != nil {
			return item, err
		}
	}
	item.CreatedAt = item.CreatedAt.UTC()
	return item, nil
}
