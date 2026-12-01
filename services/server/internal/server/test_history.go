package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/lib/pq"
)

type historyPageQuery struct {
	limit int
	after string
}

type runSummaryQuery struct {
	historyPageQuery
	active           bool
	ids              []string
	scope            string
	editingSessionID string
}

type historyPage[T any] struct {
	Items     []T     `json:"items"`
	NextAfter *string `json:"nextAfter"`
}

type versionSummary struct {
	ID                string    `json:"id"`
	TestID            string    `json:"testId"`
	Revision          int       `json:"revision"`
	CreatedAt         time.Time `json:"createdAt"`
	ValidationRunID   *string   `json:"validationRunId"`
	ScriptOrigin      string    `json:"scriptOrigin"`
	Description       *string   `json:"description"`
	PreviousVersionID *string   `json:"previousVersionId"`
	HasCustomReport   bool      `json:"hasCustomReport"`
}

func (p *Postgres) requireHistoryTest(ctx context.Context, testID string) error {
	var workspaceID string
	err := p.DB.QueryRowContext(ctx, `SELECT workspace_id FROM tests
        WHERE id=$1 AND (deleted_at IS NULL OR archived_at IS NOT NULL)`, testID).Scan(&workspaceID)
	if err != nil {
		return dbError(err)
	}
	return authorizeWorkspace(ctx, workspaceID)
}

// Resolve the cursor within this Test to keep database ordering keys private.
// A Run remains a valid cursor after it reaches a terminal state.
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
	if err := p.requireHistoryTest(ctx, testID); err != nil {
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
		var exists bool
		if err := p.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM editing_sessions WHERE test_id=$1 AND id=$2)`,
			testID, options.editingSessionID).Scan(&exists); err != nil {
			return page, err
		}
		if !exists {
			return page, ErrInvalid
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

func (p *Postgres) VersionSummaries(ctx context.Context, testID string, options historyPageQuery) (historyPage[versionSummary], error) {
	var page historyPage[versionSummary]
	if err := p.requireHistoryTest(ctx, testID); err != nil {
		return page, err
	}
	query := `SELECT v.id,v.test_id,v.source_revision,v.created_at,v.validation_run_id,v.script_origin,v.custom_report IS NOT NULL,
        rtrim(split_part(COALESCE(n.description_override,v.description),E'\n',1),E'\r'),
        (SELECT prior.id FROM test_versions prior WHERE prior.test_id=v.test_id AND prior.version < v.version
         ORDER BY prior.version DESC LIMIT 1)` + versionHistoryFrom + ` WHERE v.test_id=$1`
	args := []any{testID, options.limit + 1}
	if options.after != "" {
		position, err := p.historyPosition(ctx, `SELECT version FROM test_versions WHERE test_id=$1 AND id=$2`, testID, options.after)
		if err != nil {
			return page, err
		}
		query += ` AND v.version < $3`
		args = append(args, position)
	}
	rows, err := p.DB.QueryContext(ctx, query+` ORDER BY v.version DESC LIMIT $2`, args...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	page.Items = make([]versionSummary, 0, options.limit)
	for rows.Next() {
		if len(page.Items) == options.limit {
			page.NextAfter = &page.Items[options.limit-1].ID
			break
		}
		var item versionSummary
		if err := rows.Scan(&item.ID, &item.TestID, &item.Revision, &item.CreatedAt, &item.ValidationRunID, &item.ScriptOrigin, &item.HasCustomReport, &item.Description, &item.PreviousVersionID); err != nil {
			return page, err
		}
		item.CreatedAt = item.CreatedAt.UTC()
		page.Items = append(page.Items, item)
	}
	return page, rows.Err()
}

func (p *Postgres) Version(ctx context.Context, testID, versionID string) (Version, error) {
	if err := p.requireHistoryTest(ctx, testID); err != nil {
		return Version{}, err
	}
	return scanVersion(p.DB.QueryRowContext(ctx, `SELECT `+versionOverviewColumns+versionHistoryFrom+` WHERE v.test_id=$1 AND v.id=$2`, testID, versionID))
}
