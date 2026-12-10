package author

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

func ReplacementPrompt(ctx context.Context, tx *sql.Tx, session testcase.EditingSession, replyID string, revision int) (string, error) {
	var prompt string
	var flag bool
	err := readReplacementPrompt(ctx, tx, replyID, session.ConversationID, revision).Scan(&prompt, &flag)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !flag) {
		return "", fmt.Errorf("%w: the recommendation no longer matches the conversation", core.ErrConflict)
	}
	if err != nil {
		return "", err
	}
	return prompt, ValidateUserMessage(prompt)
}

func CreateEditingConversation(ctx context.Context, tx *sql.Tx, testID, sessionID, conversationID string) error {
	_, err := insertEditingConversation(ctx, tx, conversationID, testID, sessionID)
	return err
}

func ReadExternalClaim(ctx context.Context, q core.QueryDB, run, token string) (ExternalClaim, error) {
	if token == "" {
		return scanExternalClaim(findClaimByRun(ctx, q, run))
	}
	return scanExternalClaim(findClaimForToken(ctx, q, run, token))
}

func ReadScopedExternalClaim(ctx context.Context, q core.QueryDB, run, token, workspace string) (ExternalClaim, error) {
	return scanExternalClaim(findScopedClaim(ctx, q, run, token, workspace))
}

func readExternalClaimForRequest(ctx context.Context, q core.QueryDB, run, token, request string) (ExternalClaim, error) {
	return scanExternalClaim(findClaimForRequest(ctx, q, run, token, request))
}
