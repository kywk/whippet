package testcase

import (
	"context"
	"errors"
	"fmt"

	"github.com/whippet/whippet/services/server/internal/core"
)

var ErrTestArchived = fmt.Errorf("%w: 此測試資產已封存", core.ErrConflict)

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
		return fmt.Errorf("%w: 請先完成發佈或放棄草稿，再封存測試資產", core.ErrConflict)
	}
	if err := markTestArchived(ctx, tx, id); err != nil {
		return err
	}
	return tx.Commit()
}
