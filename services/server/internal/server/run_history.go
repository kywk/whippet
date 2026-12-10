package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/lib/pq"
)

type historyPageQuery struct {
	limit int
	after string
}

type historyPage[T any] struct {
	Items     []T     `json:"items"`
	NextAfter *string `json:"nextAfter"`
}

type runSummaryQuery struct {
	historyPageQuery
	active           bool
	ids              []string
	scope            string
	editingSessionID string
}

func (p *Postgres) historyPosition(ctx context.Context, query string, args ...any) (int64, error) {
	var position int64
	err := p.DB.QueryRowContext(ctx, query, args...).Scan(&position)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrInvalid
	}
	return position, err
}

func (p *Postgres) RunSummaries(ctx context.Context, testID string, options runSummaryQuery) (historyPage[Run], error) {
	var page historyPage[Run]
	if err := p.RequireHistoryTest(ctx, testID); err != nil {
		return page, err
	}
	args := []any{testID, options.limit + 1}
	filter := ""
	switch options.scope {
	case "formal":
		filter = ` AND r.kind='run'`
	case "editing":
		filter = ` AND r.kind IN ('author','validation')`
	}
	if options.editingSessionID != "" {
		if err := p.CheckHistoryEditingSession(ctx, testID, options.editingSessionID); err != nil {
			return page, err
		}
		filter += ` AND r.editing_session_id=$3`
		args = append(args, options.editingSessionID)
	}
	query := `SELECT ` + runSummaryColumns + `,COALESCE(r.author_partial->>'reason','') FROM runs r WHERE r.test_id=$1` + filter
	if len(options.ids) > 0 {
		query += ` AND r.id=ANY($3::uuid[])`
		args = append(args, pq.Array(options.ids))
	} else if options.after != "" {
		cursorArgs := append([]any{testID, options.after}, args[2:]...)
		position, err := p.historyPosition(ctx, `SELECT r.queue_seq FROM runs r WHERE r.test_id=$1 AND r.id=$2`+filter, cursorArgs...)
		if err != nil {
			return page, err
		}
		query += fmt.Sprintf(" AND r.queue_seq < $%d", len(args)+1)
		args = append(args, position)
	}
	if options.active {
		query += ` AND r.status IN ('queued','dispatched','running','collecting','cancelling')`
	}
	rows, err := p.DB.QueryContext(ctx, query+` ORDER BY r.queue_seq DESC LIMIT $2`, args...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	page.Items = make([]Run, 0, options.limit)
	for rows.Next() {
		if len(page.Items) == options.limit {
			page.NextAfter = &page.Items[options.limit-1].ID
			break
		}
		var item Run
		if err := scanRunFields(rows, &item, &item.AuthorPartialReason); err != nil {
			return page, err
		}
		switch item.AuthorPartialReason {
		case "budget_exhausted", "checkpoint_saved":
		default:
			item.AuthorPartialReason = ""
		}
		page.Items = append(page.Items, item)
	}
	return page, rows.Err()
}
