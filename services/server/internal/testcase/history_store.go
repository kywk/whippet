package testcase

import (
	"context"
	"database/sql"
	"errors"

	"github.com/whippet/whippet/services/server/internal/core"
)

func (s *Service) RequireHistoryTest(ctx context.Context, testID string) error {
	workspaceID, err := s.store.historyWorkspace(ctx, testID)
	if err != nil {
		return err
	}
	return core.AuthorizeWorkspace(ctx, workspaceID)
}

func (s store) historyWorkspace(ctx context.Context, testID string) (string, error) {
	var workspaceID string
	err := s.db.QueryRowContext(ctx, `SELECT workspace_id FROM tests
        WHERE id=$1 AND (deleted_at IS NULL OR archived_at IS NOT NULL)`, testID).Scan(&workspaceID)
	return workspaceID, core.DBError(err)
}

func (s store) historyPosition(ctx context.Context, query string, args ...any) (int64, error) {
	var position int64
	err := s.db.QueryRowContext(ctx, query, args...).Scan(&position)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, core.ErrInvalid
	}
	return position, err
}

func (s *Service) VersionSummaries(ctx context.Context, testID string, options HistoryQuery) (HistoryPage[VersionSummary], error) {
	if err := s.RequireHistoryTest(ctx, testID); err != nil {
		return HistoryPage[VersionSummary]{}, err
	}
	return s.store.versionSummaries(ctx, testID, options)
}

func (s store) versionSummaries(ctx context.Context, testID string, options HistoryQuery) (HistoryPage[VersionSummary], error) {
	var page HistoryPage[VersionSummary]
	query := `SELECT v.id,v.test_id,v.source_revision,v.created_at,v.validation_run_id,v.script_origin,v.custom_report IS NOT NULL,
        rtrim(split_part(COALESCE(n.description_override,v.description),E'\n',1),E'\r'),
        (SELECT prior.id FROM test_versions prior WHERE prior.test_id=v.test_id AND prior.version < v.version
         ORDER BY prior.version DESC LIMIT 1)` + versionHistoryFrom + ` WHERE v.test_id=$1`
	args := []any{testID, options.Limit + 1}
	if options.After != "" {
		position, err := s.historyPosition(ctx, `SELECT version FROM test_versions WHERE test_id=$1 AND id=$2`, testID, options.After)
		if err != nil {
			return page, err
		}
		query += ` AND v.version < $3`
		args = append(args, position)
	}
	rows, err := s.db.QueryContext(ctx, query+` ORDER BY v.version DESC LIMIT $2`, args...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	page.Items = make([]VersionSummary, 0, options.Limit)
	for rows.Next() {
		if len(page.Items) == options.Limit {
			page.NextAfter = &page.Items[options.Limit-1].ID
			break
		}
		var item VersionSummary
		if err := rows.Scan(&item.ID, &item.TestID, &item.Revision, &item.CreatedAt, &item.ValidationRunID, &item.ScriptOrigin, &item.HasCustomReport, &item.Description, &item.PreviousVersionID); err != nil {
			return page, err
		}
		item.CreatedAt = item.CreatedAt.UTC()
		page.Items = append(page.Items, item)
	}
	return page, rows.Err()
}

func (s *Service) Version(ctx context.Context, testID, versionID string) (Version, error) {
	if err := s.RequireHistoryTest(ctx, testID); err != nil {
		return Version{}, err
	}
	return s.store.versionOverview(ctx, testID, versionID)
}

func (s store) versionOverview(ctx context.Context, testID, versionID string) (Version, error) {
	return scanVersion(s.db.QueryRowContext(ctx, `SELECT `+versionOverviewColumns+versionHistoryFrom+` WHERE v.test_id=$1 AND v.id=$2`, testID, versionID))
}

func (s *Service) CheckHistoryEditingSession(ctx context.Context, testID, sessionID string) error {
	exists, err := s.store.hasHistoryEditingSession(ctx, testID, sessionID)
	if err != nil {
		return err
	}
	if !exists {
		return core.ErrInvalid
	}
	return nil
}

func (s store) hasHistoryEditingSession(ctx context.Context, testID, sessionID string) (bool, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM editing_sessions WHERE test_id=$1 AND id=$2)`, testID, sessionID).Scan(&exists)
	return exists, err
}
