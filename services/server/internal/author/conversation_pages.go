package author

import (
	"context"
	"database/sql"
	"slices"
	"strconv"

	"github.com/whippet/whippet/services/server/internal/core"
)

const ConversationPageSize = 40

type ConversationPageQuery struct {
	Direction string
	Cursor    int64
}

type ConversationPage struct {
	MessageRequest   *MessageReceipt           `json:"messageRequest,omitempty"`
	ID               string                    `json:"id"`
	TestID           string                    `json:"testId"`
	EditingSessionID string                    `json:"editingSessionId"`
	Messages         []ConversationPageMessage `json:"messages"`
	NextCursor       *string                   `json:"nextCursor"`
	ActiveRunID      *string                   `json:"activeRunId,omitempty"`
	SimilarTest      *SimilarTestSuggestion    `json:"similarTest,omitempty"`
}

type ConversationPageMessage struct {
	VersionConversationMessage
	Sequence          string  `json:"sequence"`
	RunID             *string `json:"runId,omitempty"`
	BaseRevision      *int    `json:"baseRevision,omitempty"`
	AppliedRevision   *int    `json:"appliedRevision,omitempty"`
	HasProposedScript bool    `json:"hasProposedScript"`
	ValidationRunID   *string `json:"validationRunId,omitempty"`
	NewTestNeeded     bool    `json:"newTestNeeded,omitempty"`
}

type ConversationScript struct {
	ConversationID   string  `json:"conversationId"`
	TestID           string  `json:"testId"`
	EditingSessionID string  `json:"editingSessionId"`
	MessageID        string  `json:"messageId"`
	BaseScript       *string `json:"baseScript,omitempty"`
	ResultScript     *string `json:"resultScript,omitempty"`
}

func (p *Service[R]) ConversationPage(ctx context.Context, testID, sessionID string, query ConversationPageQuery) (ConversationPage, error) {
	tx, err := p.store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return ConversationPage{}, err
	}
	defer tx.Rollback()
	session, err := p.readConversationSession(ctx, tx, testID, sessionID)
	if err != nil {
		return ConversationPage{}, err
	}
	page := ConversationPage{ID: session.ConversationID, TestID: testID, EditingSessionID: session.ID}
	page.Messages, page.NextCursor, err = readConversationPage(ctx, tx, page.ID, query)
	if err != nil {
		return ConversationPage{}, err
	}
	if query.Direction != "before" {
		page.ActiveRunID, page.SimilarTest, err = readConversationActivity(ctx, tx, session)
		if err != nil {
			return ConversationPage{}, err
		}
	}
	return page, tx.Commit()
}

func readConversationPage(ctx context.Context, tx *sql.Tx, id string, query ConversationPageQuery) ([]ConversationPageMessage, *string, error) {
	rows, err := queryConversationPage(ctx, tx, id, query)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	messages := make([]ConversationPageMessage, 0, ConversationPageSize)
	var nextCursor *string
	for rows.Next() {
		if len(messages) == ConversationPageSize {
			nextCursor = core.StringPointer(messages[len(messages)-1].Sequence)
			break
		}
		var m ConversationPageMessage
		var sequence int64
		if err := rows.Scan(&sequence, &m.ID, &m.Role, &m.Content, &m.CreatedAt, &m.RunID, &m.BaseRevision,
			&m.AppliedRevision, &m.HasProposedScript, &m.ValidationRunID, &m.NewTestNeeded, &m.Notices); err != nil {
			return nil, nil, err
		}
		m.Sequence = strconv.FormatInt(sequence, 10)
		m.CreatedAt = m.CreatedAt.UTC()
		messages = append(messages, m)
	}
	if query.Direction != "after" {
		slices.Reverse(messages)
	}
	return messages, nextCursor, rows.Err()
}

func (p *Service[R]) ConversationScript(ctx context.Context, testID, sessionID, messageID string) (ConversationScript, error) {
	tx, err := p.store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return ConversationScript{}, err
	}
	defer tx.Rollback()
	session, err := p.readConversationSession(ctx, tx, testID, sessionID)
	if err != nil {
		return ConversationScript{}, err
	}
	detail := ConversationScript{ConversationID: session.ConversationID, TestID: testID, EditingSessionID: session.ID, MessageID: messageID}
	err = readConversationScript(ctx, tx, detail.ConversationID, messageID, testID).Scan(&detail.BaseScript, &detail.ResultScript)
	if err != nil {
		return ConversationScript{}, core.DBError(err)
	}
	return detail, tx.Commit()
}
