package run

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/lib/pq"
	"github.com/whippet/whippet/services/server/internal/core"
)

const MaxRunActivityTestIDs = 100

type RunActivityItem struct {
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
	Error             string              `json:"error,omitempty"`
	ProgressEvents    []string            `json:"progressEvents,omitempty"`
}

type runActivityPartial struct {
	Reason string `json:"reason"`
}

func runActivityColumns(progress string) string {
	return `r.id,r.test_id,r.status,r.kind,r.created_at,r.started_at,r.finished_at,r.editing_session_id,r.draft_revision,` +
		runReportURL + `,` + runAuthorMode + `,CASE WHEN EXISTS(SELECT FROM agent_dispatches ad WHERE ad.run_id=r.id AND ad.source_kind IN ('external','corgi')) THEN 'external' ELSE 'builtin' END,
    CASE WHEN r.author_partial IS NOT NULL THEN COALESCE(r.author_partial->>'reason','') END,` + runAuthorRepliedOnly + `,CASE WHEN r.status='cancelling' AND r.error ~ '^corgi_(stop_|release_|cancel_)' THEN r.error ELSE '' END,` + progress
}

const runActivityActive = `('queued','dispatched','running','collecting','cancelling')`
const runActivityTerminal = `('succeeded','failed','cancelled','timed_out','interrupted')`

func activeRunProgress(events string) string {
	return `CASE WHEN r.kind='author' AND r.attempt_id IS NOT NULL AND r.status IN ` + runActivityActive + ` THEN ` + events + ` END`
}

func (p *store) WorkspaceRunActivity(ctx context.Context, workspaceID string, testIDs []string) ([]RunActivityItem, error) {
	if err := core.AuthorizeWorkspace(ctx, workspaceID); err != nil {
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
	return readRunActivityItems(ctx, p.db, query+` ORDER BY r.queue_seq DESC`, args...)
}

func readRunActivityItems(ctx context.Context, db core.QueryDB, query string, args ...any) ([]RunActivityItem, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []RunActivityItem{}
	for rows.Next() {
		item, err := scanRunActivityItem(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func scanRunActivityItem(row core.Scanner, extra ...any) (RunActivityItem, error) {
	var item RunActivityItem
	var partialReason *string
	var events []byte
	fields := []any{&item.ID, &item.TestID, &item.Status, &item.Kind, &item.CreatedAt, &item.StartedAt, &item.FinishedAt,
		&item.EditingSessionID, &item.DraftRevision, &item.ReportURL, &item.AuthorMode, &item.AuthorEngine,
		&partialReason, &item.AuthorRepliedOnly, &item.Error, &events}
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

type ActivityCursor struct {
	WorkspaceID string `json:"workspace"`
	Since       string `json:"since"`
	Through     string `json:"through,omitempty"`
	XID         string `json:"xid,omitempty"`
	Sequence    int64  `json:"seq,omitempty"`
}

func (c ActivityCursor) Encode() string {
	data, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(data)
}

func ParseActivityCursor(value, workspaceID string) (ActivityCursor, error) {
	var cursor ActivityCursor
	if len(value) > 256*1024 {
		return cursor, core.ErrInvalid
	}
	data, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil || json.Unmarshal(data, &cursor) != nil || cursor.WorkspaceID != workspaceID || cursor.Since == "" {
		return cursor, core.ErrInvalid
	}
	if cursor.Through == "" {
		if cursor.XID != "" || cursor.Sequence != 0 {
			return cursor, core.ErrInvalid
		}
	} else if xid, err := strconv.ParseUint(cursor.XID, 10, 64); err != nil || xid == 0 || cursor.Sequence <= 0 {
		return cursor, core.ErrInvalid
	}
	return cursor, nil
}

type RunActivitySnapshot struct {
	HistoryPage[RunActivityItem]
	TestIDs []string `json:"testIds"`
	Cursor  *string  `json:"cursor"`
}

type runActivityNamedItem struct {
	RunActivityItem
	TestName string `json:"testName"`
}

type RunActivityChanges struct {
	Items         []RunActivityItem      `json:"items"`
	TestIDs       []string               `json:"testIds"`
	Completed     []runActivityNamedItem `json:"completed"`
	FormalChanged bool                   `json:"formalChanged"`
	Cursor        string                 `json:"cursor"`
	HasMore       bool                   `json:"hasMore"`
}

type WorkspaceFormalRunStats struct {
	Total        int `json:"total"`
	Passed       int `json:"passed"`
	Unsuccessful int `json:"unsuccessful"`
}

type WorkspaceFormalRunPage struct {
	HistoryPage[runActivityNamedItem]
	Weekly WorkspaceFormalRunStats `json:"weekly"`
}

func (p *store) beginRunActivityRead(ctx context.Context, workspaceID string) (*sql.Tx, error) {
	if err := core.AuthorizeWorkspace(ctx, workspaceID); err != nil {
		return nil, err
	}
	return p.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
}

func (p *store) WorkspaceRunActivitySnapshot(ctx context.Context, workspaceID string, options HistoryQuery) (RunActivitySnapshot, error) {
	var page RunActivitySnapshot
	tx, err := p.beginRunActivityRead(ctx, workspaceID)
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	// Fetch the cursor (first page) or validate its anchor (later pages)
	// together with the page IDs, even when the page is empty.
	var snapshot string
	var valid bool
	err = tx.QueryRowContext(ctx, `SELECT
	    CASE WHEN $2::uuid IS NULL THEN pg_current_snapshot()::text ELSE '' END,
	    $2::uuid IS NULL OR EXISTS (SELECT 1 FROM tests WHERE workspace_id=$1 AND id=$2),
	    ARRAY(SELECT id FROM tests WHERE workspace_id=$1 AND deleted_at IS NULL
	        AND ($2::uuid IS NULL OR id>$2) ORDER BY id LIMIT $3)`,
		workspaceID, nullableCursorID(options.After), options.Limit+1).Scan(&snapshot, &valid, pq.Array(&page.TestIDs))
	if err != nil {
		return page, err
	}
	if !valid {
		return page, core.ErrInvalid
	}
	if options.After == "" {
		cursor := (ActivityCursor{WorkspaceID: workspaceID, Since: snapshot}).Encode()
		page.Cursor = &cursor
	}
	if len(page.TestIDs) > options.Limit {
		page.TestIDs = page.TestIDs[:options.Limit]
		page.NextAfter = &page.TestIDs[options.Limit-1]
	}
	page.Items, err = readRunActivitySummary(ctx, tx, workspaceID, page.TestIDs)
	if err != nil {
		return page, err
	}
	return page, tx.Commit()
}

func nullableCursorID(id string) *string {
	if id == "" {
		return nil
	}
	return &id
}

// A bounded Workspace projection keeps UI progress for the active draft and
// independent anchors for the most recent formal, terminal and AI results.
const boundedRunProgress = `(SELECT jsonb_agg(e.message ORDER BY e.created_at,e.event_id) FROM (
    SELECT message,created_at,event_id FROM run_events
    WHERE run_id=r.id AND attempt_id=r.attempt_id AND kind='log' AND octet_length(message)<=128
      AND message ~ '^author:(model|tool):[0-9]+:([a-z_]+:)?(started|succeeded|failed)$'
    ORDER BY created_at DESC,event_id DESC LIMIT 64
) e)`

func readRunActivitySummary(ctx context.Context, db core.QueryDB, workspaceID string, testIDs []string) ([]RunActivityItem, error) {
	if len(testIDs) == 0 {
		return []RunActivityItem{}, nil
	}
	query := `SELECT ` + runActivityColumns(activeRunProgress(boundedRunProgress)) + `
    FROM tests t
    LEFT JOIN drafts d ON d.test_id=t.id
    LEFT JOIN editing_sessions s ON s.id=d.editing_session_id AND s.status IN ('active','discarding')
    CROSS JOIN LATERAL (
        -- Keep both index keys in the ordering. With equality PostgreSQL can
        -- drop test_id from the sort and scan the global queue backwards
        -- for every empty test when one test owns most of the history.
        (SELECT id FROM runs WHERE test_id BETWEEN t.id AND t.id AND kind='run'
         ORDER BY test_id,queue_seq DESC LIMIT 1)
        UNION
        (SELECT id FROM runs WHERE test_id=t.id AND status IN ` + runActivityTerminal + `
         ORDER BY COALESCE(finished_at,created_at) DESC,queue_seq DESC LIMIT 1)
        UNION
        (SELECT id FROM runs WHERE test_id=t.id AND kind='author' AND status IN ` + runActivityTerminal + `
         ORDER BY COALESCE(finished_at,created_at) DESC,queue_seq DESC LIMIT 1)
        UNION
        (SELECT id FROM runs WHERE test_id=t.id AND status IN ` + runActivityActive + ` ORDER BY queue_seq DESC LIMIT 25)
        UNION
        (SELECT id FROM runs WHERE test_id=t.id AND editing_session_id=s.id
         AND kind='author' AND COALESCE(author_payload->>'skillId','')<>'acceptance-summary' ORDER BY queue_seq DESC LIMIT 1)
        UNION
        (SELECT id FROM runs WHERE test_id=t.id AND editing_session_id=s.id
         AND kind='validation' AND draft_revision=d.current_revision ORDER BY queue_seq DESC LIMIT 1)
        UNION
        (SELECT id FROM runs WHERE test_id=t.id AND editing_session_id=s.id
         AND kind='author' AND author_payload->>'skillId'='acceptance-summary' ORDER BY queue_seq DESC LIMIT 1)
    ) picked
    JOIN runs r ON r.id=picked.id AND r.workspace_id=t.workspace_id
    WHERE t.workspace_id=$1 AND t.deleted_at IS NULL AND t.id=ANY($2::uuid[])
    ORDER BY r.queue_seq DESC`
	return readRunActivityItems(ctx, db, query, workspaceID, pq.Array(testIDs))
}

type runActivityPosition struct {
	runID, testID, testName, kind string
	xid                           string
	sequence                      int64
	completed                     bool
}

// Both branches use an indexed XID range. Snapshot visibility handles
// overlapping write transactions that commit in a different order from their
// XIDs. The completion position survives subsequent report/progress writes.
func activityChangeSelection(column, completion, extraFilter string) string {
	return `(SELECT r.id,r.test_id,t.name,r.kind,` + column + ` AS xid,r.queue_seq,` + completion + ` AS completed
    FROM runs r JOIN tests t ON t.id=r.test_id AND t.workspace_id=r.workspace_id AND t.deleted_at IS NULL
    WHERE r.workspace_id=$1 AND ` + column + `>=pg_snapshot_xmin($2::pg_snapshot)
      AND ` + column + `<pg_snapshot_xmax($3::pg_snapshot)
      AND NOT pg_visible_in_snapshot(` + column + `,$2::pg_snapshot)
      AND pg_visible_in_snapshot(` + column + `,$3::pg_snapshot)
      AND (` + column + `,r.queue_seq)>($4::xid8,$5::bigint)` + extraFilter + `
    ORDER BY xid,r.queue_seq LIMIT $6)`
}

func (p *store) WorkspaceRunActivityChanges(ctx context.Context, workspaceID string, cursor ActivityCursor, limit int) (RunActivityChanges, error) {
	result := RunActivityChanges{
		Items: []RunActivityItem{}, TestIDs: []string{}, Completed: []runActivityNamedItem{},
	}
	tx, err := p.beginRunActivityRead(ctx, workspaceID)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	if cursor.Through == "" {
		if err := tx.QueryRowContext(ctx, `SELECT pg_current_snapshot()::text`).Scan(&cursor.Through); err != nil {
			return result, err
		}
		// Only compare against a fresh server snapshot, never a continuation
		// supplied by the client. Equal snapshots have no newly visible XIDs.
		if cursor.Through == cursor.Since {
			result.Cursor = (ActivityCursor{WorkspaceID: workspaceID, Since: cursor.Since}).Encode()
			return result, tx.Commit()
		}
		cursor.XID = "0"
	}
	positions, err := readRunActivityPositions(ctx, tx, cursor, limit+1)
	if err != nil {
		return result, err
	}
	if len(positions) > limit {
		positions = positions[:limit]
		last := positions[limit-1]
		cursor.XID, cursor.Sequence = last.xid, last.sequence
		result.HasMore = true
	} else {
		cursor = ActivityCursor{WorkspaceID: workspaceID, Since: cursor.Through}
	}
	result.Cursor = cursor.Encode()
	tests := make(map[string]bool)
	completed := make(map[string]string)
	completedIDs := []string{}
	for _, position := range positions {
		if !tests[position.testID] {
			tests[position.testID] = true
			result.TestIDs = append(result.TestIDs, position.testID)
		}
		if position.completed {
			completed[position.runID] = position.testName
			completedIDs = append(completedIDs, position.runID)
		}
		result.FormalChanged = result.FormalChanged || position.kind == "run"
	}
	result.Items, err = readRunActivitySummary(ctx, tx, workspaceID, result.TestIDs)
	if err != nil {
		return result, err
	}
	if len(completedIDs) > 0 {
		items, err := readRunActivityItems(ctx, tx, `SELECT `+runActivityColumns("NULL::jsonb")+` FROM runs r
            WHERE r.workspace_id=$1 AND r.id=ANY($2::uuid[]) ORDER BY r.activity_completion_xid,r.queue_seq`, workspaceID, pq.Array(completedIDs))
		if err != nil {
			return result, err
		}
		for _, item := range items {
			result.Completed = append(result.Completed, runActivityNamedItem{RunActivityItem: item, TestName: completed[item.ID]})
		}
	}
	return result, tx.Commit()
}

func readRunActivityPositions(ctx context.Context, tx *sql.Tx, cursor ActivityCursor, limit int) ([]runActivityPosition, error) {
	query := activityChangeSelection("r.activity_xid", "false", " AND r.activity_xid IS DISTINCT FROM r.activity_completion_xid") +
		` UNION ALL ` + activityChangeSelection("r.activity_completion_xid", "true", "") +
		` ORDER BY xid,queue_seq LIMIT $6`
	rows, err := tx.QueryContext(ctx, query, cursor.WorkspaceID, cursor.Since, cursor.Through, cursor.XID, cursor.Sequence, limit)
	if err != nil {
		var postgres *pq.Error
		if errors.As(err, &postgres) && postgres.Code.Class() == "22" {
			return nil, core.ErrInvalid
		}
		return nil, err
	}
	defer rows.Close()
	var positions []runActivityPosition
	for rows.Next() {
		var entry runActivityPosition
		if err := rows.Scan(&entry.runID, &entry.testID, &entry.testName, &entry.kind, &entry.xid, &entry.sequence, &entry.completed); err != nil {
			return nil, err
		}
		positions = append(positions, entry)
	}
	return positions, rows.Err()
}

func (p *store) WorkspaceFormalRuns(ctx context.Context, workspaceID string, options HistoryQuery) (WorkspaceFormalRunPage, error) {
	var page WorkspaceFormalRunPage
	tx, err := p.beginRunActivityRead(ctx, workspaceID)
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	filter := ` FROM runs r JOIN tests t ON t.id=r.test_id AND t.workspace_id=r.workspace_id
        WHERE r.workspace_id=$1 AND r.kind='run' AND t.deleted_at IS NULL`
	if err := tx.QueryRowContext(ctx, `SELECT count(*),count(*) FILTER (WHERE r.status='succeeded'),
	    count(*) FILTER (WHERE r.status IN ('failed','timed_out','interrupted'))`+filter+
		` AND r.created_at BETWEEN now()-interval '168 hours' AND now()`, workspaceID).Scan(
		&page.Weekly.Total, &page.Weekly.Passed, &page.Weekly.Unsuccessful); err != nil {
		return page, err
	}
	query := `SELECT ` + runActivityColumns("NULL::jsonb") + `,t.name` + filter
	args := []any{workspaceID, options.Limit + 1}
	if options.After != "" {
		var created time.Time
		var position int64
		if err := tx.QueryRowContext(ctx, `SELECT created_at,queue_seq FROM runs WHERE workspace_id=$1 AND id=$2 AND kind='run' AND test_id IS NOT NULL`,
			workspaceID, options.After).Scan(&created, &position); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return page, core.ErrInvalid
			}
			return page, err
		}
		query += ` AND (r.created_at,r.queue_seq)<($3,$4)`
		args = append(args, created, position)
	}
	rows, err := tx.QueryContext(ctx, query+` ORDER BY r.created_at DESC,r.queue_seq DESC LIMIT $2`, args...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	page.Items = make([]runActivityNamedItem, 0, options.Limit)
	for rows.Next() {
		if len(page.Items) == options.Limit {
			page.NextAfter = &page.Items[options.Limit-1].ID
			break
		}
		var item runActivityNamedItem
		item.RunActivityItem, err = scanRunActivityItem(rows, &item.TestName)
		if err != nil {
			return page, err
		}
		page.Items = append(page.Items, item)
	}
	if err := rows.Close(); err != nil {
		return page, err
	}
	if err := rows.Err(); err != nil {
		return page, err
	}
	return page, tx.Commit()
}
