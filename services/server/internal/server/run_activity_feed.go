package server

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/lib/pq"
)

type activityCursor struct {
	WorkspaceID string `json:"workspace"`
	Since       string `json:"since"`
	Through     string `json:"through,omitempty"`
	XID         string `json:"xid,omitempty"`
	Sequence    int64  `json:"seq,omitempty"`
}

func (c activityCursor) encode() string {
	data, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(data)
}

func parseActivityCursor(value, workspaceID string) (activityCursor, error) {
	var cursor activityCursor
	if len(value) > 256*1024 {
		return cursor, ErrInvalid
	}
	data, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil || json.Unmarshal(data, &cursor) != nil || cursor.WorkspaceID != workspaceID || cursor.Since == "" {
		return cursor, ErrInvalid
	}
	if cursor.Through == "" {
		if cursor.XID != "" || cursor.Sequence != 0 {
			return cursor, ErrInvalid
		}
	} else if xid, err := strconv.ParseUint(cursor.XID, 10, 64); err != nil || xid == 0 || cursor.Sequence <= 0 {
		return cursor, ErrInvalid
	}
	return cursor, nil
}

type runActivitySnapshot struct {
	historyPage[runActivityItem]
	TestIDs []string `json:"testIds"`
	Cursor  *string  `json:"cursor"`
}

type runActivityNamedItem struct {
	runActivityItem
	TestName string `json:"testName"`
}

type runActivityChanges struct {
	Items         []runActivityItem      `json:"items"`
	TestIDs       []string               `json:"testIds"`
	Completed     []runActivityNamedItem `json:"completed"`
	FormalChanged bool                   `json:"formalChanged"`
	Cursor        string                 `json:"cursor"`
	HasMore       bool                   `json:"hasMore"`
}

type workspaceFormalRunStats struct {
	Total        int `json:"total"`
	Passed       int `json:"passed"`
	Unsuccessful int `json:"unsuccessful"`
}

type workspaceFormalRunPage struct {
	historyPage[runActivityNamedItem]
	Weekly workspaceFormalRunStats `json:"weekly"`
}

func (p *Postgres) beginRunActivityRead(ctx context.Context, workspaceID string) (*sql.Tx, error) {
	if err := authorizeWorkspace(ctx, workspaceID); err != nil {
		return nil, err
	}
	return p.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
}

func (p *Postgres) workspaceRunActivitySnapshot(ctx context.Context, workspaceID string, options historyPageQuery) (runActivitySnapshot, error) {
	var page runActivitySnapshot
	tx, err := p.beginRunActivityRead(ctx, workspaceID)
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	if options.after == "" {
		var snapshot string
		if err := tx.QueryRowContext(ctx, `SELECT pg_current_snapshot()::text`).Scan(&snapshot); err != nil {
			return page, err
		}
		cursor := (activityCursor{WorkspaceID: workspaceID, Since: snapshot}).encode()
		page.Cursor = &cursor
	} else {
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM tests WHERE workspace_id=$1 AND id=$2)`,
			workspaceID, options.after).Scan(&exists); err != nil {
			return page, err
		}
		if !exists {
			return page, ErrInvalid
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT id FROM tests WHERE workspace_id=$1 AND deleted_at IS NULL
	    AND ($2::uuid IS NULL OR id>$2::uuid) ORDER BY id LIMIT $3`,
		workspaceID, nullableCursorID(options.after), options.limit+1)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	page.TestIDs = []string{}
	for rows.Next() {
		if len(page.TestIDs) == options.limit {
			page.NextAfter = &page.TestIDs[options.limit-1]
			break
		}
		var id string
		if err := rows.Scan(&id); err != nil {
			return page, err
		}
		page.TestIDs = append(page.TestIDs, id)
	}
	if err := rows.Close(); err != nil {
		return page, err
	}
	if err := rows.Err(); err != nil {
		return page, err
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

func readRunActivitySummary(ctx context.Context, db queryDB, workspaceID string, testIDs []string) ([]runActivityItem, error) {
	if len(testIDs) == 0 {
		return []runActivityItem{}, nil
	}
	query := `SELECT ` + runActivityColumns(activeRunProgress(boundedRunProgress)) + `
    FROM tests t
    LEFT JOIN drafts d ON d.test_id=t.id
    LEFT JOIN editing_sessions s ON s.id=d.editing_session_id AND s.status IN ('active','discarding')
    CROSS JOIN LATERAL (
        (SELECT id FROM runs WHERE test_id=t.id AND kind='run' ORDER BY queue_seq DESC LIMIT 1)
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

func (p *Postgres) workspaceRunActivityChanges(ctx context.Context, workspaceID string, cursor activityCursor, limit int) (runActivityChanges, error) {
	result := runActivityChanges{
		Items: []runActivityItem{}, TestIDs: []string{}, Completed: []runActivityNamedItem{},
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
		cursor = activityCursor{WorkspaceID: workspaceID, Since: cursor.Through}
	}
	result.Cursor = cursor.encode()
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
			result.Completed = append(result.Completed, runActivityNamedItem{runActivityItem: item, TestName: completed[item.ID]})
		}
	}
	return result, tx.Commit()
}

func readRunActivityPositions(ctx context.Context, tx *sql.Tx, cursor activityCursor, limit int) ([]runActivityPosition, error) {
	query := activityChangeSelection("r.activity_xid", "false", " AND r.activity_xid IS DISTINCT FROM r.activity_completion_xid") +
		` UNION ALL ` + activityChangeSelection("r.activity_completion_xid", "true", "") +
		` ORDER BY xid,queue_seq LIMIT $6`
	rows, err := tx.QueryContext(ctx, query, cursor.WorkspaceID, cursor.Since, cursor.Through, cursor.XID, cursor.Sequence, limit)
	if err != nil {
		var postgres *pq.Error
		if errors.As(err, &postgres) && postgres.Code.Class() == "22" {
			return nil, ErrInvalid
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

func (p *Postgres) workspaceFormalRuns(ctx context.Context, workspaceID string, options historyPageQuery) (workspaceFormalRunPage, error) {
	var page workspaceFormalRunPage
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
	args := []any{workspaceID, options.limit + 1}
	if options.after != "" {
		var created time.Time
		var position int64
		if err := tx.QueryRowContext(ctx, `SELECT created_at,queue_seq FROM runs WHERE workspace_id=$1 AND id=$2 AND kind='run' AND test_id IS NOT NULL`,
			workspaceID, options.after).Scan(&created, &position); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return page, ErrInvalid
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
	page.Items = make([]runActivityNamedItem, 0, options.limit)
	for rows.Next() {
		if len(page.Items) == options.limit {
			page.NextAfter = &page.Items[options.limit-1].ID
			break
		}
		var item runActivityNamedItem
		item.runActivityItem, err = scanRunActivityItem(rows, &item.TestName)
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
