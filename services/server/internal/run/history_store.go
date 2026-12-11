package run

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/lib/pq"
	"github.com/whippet/whippet/services/server/internal/core"
)

type HistoryQuery struct {
	Limit int
	After string
}

type HistoryPage[T any] struct {
	Items     []T     `json:"items"`
	NextAfter *string `json:"nextAfter"`
}

type SummaryQuery struct {
	HistoryQuery
	Active           bool
	IDs              []string
	Scope            string
	EditingSessionID string
}

func (p store) historyPosition(ctx context.Context, query string, args ...any) (int64, error) {
	var position int64
	err := p.db.QueryRowContext(ctx, query, args...).Scan(&position)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, core.ErrInvalid
	}
	return position, err
}

func (p store) runSummaries(ctx context.Context, testID string, options SummaryQuery) (HistoryPage[Run], error) {
	var page HistoryPage[Run]
	args := []any{testID, options.Limit + 1}
	filter := ""
	switch options.Scope {
	case "formal":
		filter = ` AND r.kind='run'`
	case "editing":
		filter = ` AND r.kind IN ('author','validation')`
	}
	if options.EditingSessionID != "" {
		filter += ` AND r.editing_session_id=$3`
		args = append(args, options.EditingSessionID)
	}
	query := `SELECT ` + runSummaryColumns + `,COALESCE(r.author_partial->>'reason','') FROM runs r WHERE r.test_id=$1` + filter
	if len(options.IDs) > 0 {
		query += ` AND r.id=ANY($3::uuid[])`
		args = append(args, pq.Array(options.IDs))
	} else if options.After != "" {
		cursorArgs := append([]any{testID, options.After}, args[2:]...)
		position, err := p.historyPosition(ctx, `SELECT r.queue_seq FROM runs r WHERE r.test_id=$1 AND r.id=$2`+filter, cursorArgs...)
		if err != nil {
			return page, err
		}
		query += fmt.Sprintf(" AND r.queue_seq < $%d", len(args)+1)
		args = append(args, position)
	}
	if options.Active {
		query += ` AND r.status IN ('queued','dispatched','running','collecting','cancelling')`
	}
	rows, err := p.db.QueryContext(ctx, query+` ORDER BY r.queue_seq DESC LIMIT $2`, args...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	page.Items = make([]Run, 0, options.Limit)
	for rows.Next() {
		if len(page.Items) == options.Limit {
			page.NextAfter = &page.Items[options.Limit-1].ID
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
