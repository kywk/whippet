package testcase

import (
	"context"
	"errors"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/notice"
)

var ErrTestArchived = notice.Wrap(core.ErrConflict, notice.TestArchived)

func (s *Service) ArchiveTest(ctx context.Context, id string) error {
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = LockEditingTest(ctx, tx, id); errors.Is(err, ErrTestArchived) {
		return nil
	} else if err != nil {
		return err
	}

	deleted, draftOpen, err := readArchiveState(ctx, tx, id)
	if err != nil {
		return err
	}
	if deleted {
		return core.ErrNotFound
	}
	if draftOpen {
		return notice.Wrap(core.ErrConflict, notice.TestDraftOpen)
	}
	if err := markTestArchived(ctx, tx, id); err != nil {
		return err
	}
	return tx.Commit()
}
