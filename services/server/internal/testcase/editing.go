package testcase

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/whippet/whippet/services/server/internal/core"
)

func (s *Service) fillEditing(ctx context.Context, q core.QueryDB, session EditingSession) (EditingSession, error) {
	if session.Status == "active" || session.Status == "discarding" {
		d, err := ReadDraftState(ctx, q, session.TestID)
		if err != nil {
			return session, err
		}
		if d.EditingSessionID != session.ID {
			return session, core.ErrConflict
		}
		session.Draft = &d.Draft
		session.Summary, err = s.author.ReadEditingSummary(ctx, q, session, d)
		if err != nil {
			return session, err
		}
	}
	ids, occupied, err := s.runs.PendingEditingRuns(ctx, q, session.ID)
	session.PendingRunIDs = append(session.PendingRunIDs, ids...)
	session.ReclaimPending = session.ReclaimPending || occupied
	return session, err
}

func (s *Service) EditingSession(ctx context.Context, testID, id string) (*EditingSession, error) {
	tx, err := s.store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if id == "" {
		if err := requireUnremovedTest(ctx, tx, testID); err != nil {
			return nil, err
		}
	}
	session, err := ReadEditing(ctx, tx, testID, id)
	if id == "" && errors.Is(err, core.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	session, err = s.fillEditing(ctx, tx, session)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &session, nil
}

func (s *Service) StartEditingSession(ctx context.Context, testID string) (EditingSession, bool, error) {
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return EditingSession{}, false, err
	}
	defer tx.Rollback()
	session, created, err := s.StartEditingSessionInTx(ctx, tx, testID)
	if err != nil {
		return session, false, err
	}
	if err := tx.Commit(); err != nil {
		return session, false, err
	}
	return session, created, nil
}

func (s *Service) StartEditingSessionInTx(ctx context.Context, tx *sql.Tx, testID string, initialOrigin ...string) (EditingSession, bool, error) {
	settings, err := LockEditingTest(ctx, tx, testID)
	if err != nil {
		return EditingSession{}, false, err
	}
	session, err := ReadEditing(ctx, tx, testID, "")
	created := false
	if errors.Is(err, core.ErrNotFound) {
		created = true
		id, conversationID := core.NewID(), core.NewID()
		id, err = insertEditingSession(ctx, tx, testID, id, conversationID)
		if err != nil {
			return session, false, err
		}
		if err = s.author.CreateEditingConversation(ctx, tx, testID, id, conversationID); err != nil {
			return session, false, err
		}
		seed, seedErr := readEditingSeed(ctx, tx, testID)
		if seedErr != nil {
			return session, false, seedErr
		}
		if len(initialOrigin) != 0 {
			seed.origin = initialOrigin[0]
		}
		workspaceContext, contextErr := s.workspaces.ContextForTest(ctx, tx, testID)
		if contextErr != nil {
			return session, false, contextErr
		}
		if err = insertInitialDraft(ctx, tx, testID, id, seed, settings, workspaceContext); err != nil {
			return session, false, err
		}
		session, err = ReadEditing(ctx, tx, testID, id)
	}
	if err != nil {
		return session, false, err
	}
	if session.Status != "active" {
		return session, false, fmt.Errorf("%w: editing session is closing", core.ErrConflict)
	}
	session, err = s.fillEditing(ctx, tx, session)
	if err != nil {
		return session, false, err
	}
	return session, created, nil
}

func (s *Service) finishDiscard(ctx context.Context, tx *sql.Tx, testID, id string) error {
	pending, err := s.runs.HasPendingEditingRuns(ctx, tx, id)
	if err != nil {
		return err
	}
	if pending {
		return nil
	}
	return closeDiscardedSession(ctx, tx, testID, id)
}

func (s *Service) DiscardEditingSession(ctx context.Context, testID, id string, revision int) (EditingSession, error) {
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return EditingSession{}, err
	}
	defer tx.Rollback()
	if _, err = LockEditingTest(ctx, tx, testID, ExistingWorkspaceWork); err != nil {
		return EditingSession{}, err
	}
	session, err := ReadEditing(ctx, tx, testID, id)
	if err != nil {
		return session, err
	}
	if err = s.discardEditingInTx(ctx, tx, session, revision); err != nil {
		return session, err
	}
	session, err = ReadEditing(ctx, tx, testID, id)
	if err != nil {
		return session, err
	}
	session, err = s.fillEditing(ctx, tx, session)
	if err != nil {
		return session, err
	}
	if err = tx.Commit(); err != nil {
		return session, err
	}
	return session, nil
}

func (s *Service) discardEditingInTx(ctx context.Context, tx *sql.Tx, session EditingSession, revision int) error {
	if session.Status == "published" {
		return core.ErrConflict
	}
	if session.Status == "active" {
		d, err := ReadDraftState(ctx, tx, session.TestID)
		if err != nil {
			return err
		}
		if err = core.CheckRevision(revision, d.Revision); err != nil {
			return err
		}
		if err = markEditingDiscarding(ctx, tx, session.ID); err != nil {
			return err
		}
		if err = s.runs.CancelEditingRuns(ctx, tx, session.ID); err != nil {
			return err
		}
	}
	return s.finishDiscard(ctx, tx, session.TestID, session.ID)
}

// Called independently, after heartbeat/result transactions have committed. It
// must also run without a connected Manager, including after a server restart.
func (s *Service) FinalizeDiscardingSessions(ctx context.Context) error {
	targets, err := s.store.discardingSessions(ctx)
	if err != nil {
		return err
	}
	for _, pair := range targets {
		tx, err := s.store.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err = LockEditingTest(ctx, tx, pair.testID, ExistingWorkspaceWork); err == nil {
			err = s.finishDiscard(ctx, tx, pair.testID, pair.sessionID)
		}
		if err == nil {
			err = tx.Commit()
		} else {
			tx.Rollback()
		}
		if err != nil {
			return err
		}
	}
	return nil
}
