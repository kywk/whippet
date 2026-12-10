package testcase

import (
	"context"

	"github.com/whippet/whippet/services/server/internal/core"
)

func (s *Service) ReplaceDraftWithNewTest(ctx context.Context, testID, sessionID string, revision int, replyID string) (TestReplacement, error) {
	var result TestReplacement
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	if _, err = LockEditingTest(ctx, tx, testID); err != nil {
		return result, err
	}
	source, err := ReadEditing(ctx, tx, testID, sessionID)
	if err != nil {
		return result, err
	}
	replacementID, err := readReplacement(ctx, tx, source.ID)
	if err != nil {
		return result, err
	}
	prompt, err := s.author.ReplacementPrompt(ctx, tx, source, replyID, revision)
	if err != nil {
		return result, err
	}
	if replacementID == nil {
		if source.Status != "active" {
			return result, core.ErrConflict
		}
		if err := s.discardEditingInTx(ctx, tx, source, revision); err != nil {
			return result, err
		}
		newTest, err := InsertPlatformTest(ctx, tx, source.WorkspaceID, "", "", "usecase", nil)
		if err != nil {
			return result, err
		}
		session, _, err := s.StartEditingSessionInTx(ctx, tx, newTest.ID)
		if err != nil {
			return result, err
		}
		draft, err := ReadDraftState(ctx, tx, newTest.ID)
		if err != nil {
			return result, err
		}
		if err = s.author.StartReplacementAuthor(ctx, tx, draft, session, prompt); err != nil {
			return result, err
		}
		if err = bindReplacement(ctx, tx, source.ID, newTest.ID); err != nil {
			return result, err
		}
		replacementID = &newTest.ID
	}
	result.SourceTest, err = ReadTest(ctx, tx, testID)
	if err != nil {
		return result, err
	}
	result.Test, err = ReadTest(ctx, tx, *replacementID)
	if err != nil {
		return result, err
	}
	return result, tx.Commit()
}
