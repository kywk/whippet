package server

import (
	"context"
	"database/sql"
	"slices"
	"strconv"
)

const conversationPageSize = 40

type conversationPageStore interface {
	conversationPage(context.Context, string, string, conversationPageQuery) (ConversationPage, error)
	conversationScript(context.Context, string, string, string) (ConversationScript, error)
}

type conversationPageQuery struct {
	direction string
	cursor    int64
}

type ConversationPage struct {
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

func (p *Postgres) conversationPage(ctx context.Context, testID, sessionID string, query conversationPageQuery) (ConversationPage, error) {
	tx, err := p.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return ConversationPage{}, err
	}
	defer tx.Rollback()
	session, err := readConversationSession(ctx, tx, testID, sessionID)
	if err != nil {
		return ConversationPage{}, err
	}
	page := ConversationPage{ID: session.ConversationID, TestID: testID, EditingSessionID: session.ID}
	page.Messages, page.NextCursor, err = readConversationPage(ctx, tx, page.ID, query)
	if err != nil {
		return ConversationPage{}, err
	}
	if query.direction != "before" {
		page.ActiveRunID, page.SimilarTest, err = readConversationActivity(ctx, tx, session)
		if err != nil {
			return ConversationPage{}, err
		}
	}
	return page, tx.Commit()
}

func readConversationPage(ctx context.Context, tx *sql.Tx, id string, query conversationPageQuery) ([]ConversationPageMessage, *string, error) {
	args := []any{id, conversationPageSize + 1}
	filter, order := "", "DESC"
	switch query.direction {
	case "before":
		filter = " AND sequence < $3"
		args = append(args, query.cursor)
	case "after":
		filter, order = " AND sequence > $3", "ASC"
		args = append(args, query.cursor)
	}
	rows, err := tx.QueryContext(ctx, `SELECT sequence,id,role,content,created_at,run_id,base_revision,
 applied_revision,proposed_script IS NOT NULL,validation_run_id,new_test_needed
 FROM messages WHERE conversation_id=$1`+filter+` ORDER BY sequence `+order+` LIMIT $2`, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	messages := make([]ConversationPageMessage, 0, conversationPageSize)
	var nextCursor *string
	for rows.Next() {
		if len(messages) == conversationPageSize {
			nextCursor = stringPointer(messages[len(messages)-1].Sequence)
			break
		}
		var m ConversationPageMessage
		var sequence int64
		if err := rows.Scan(&sequence, &m.ID, &m.Role, &m.Content, &m.CreatedAt, &m.RunID, &m.BaseRevision,
			&m.AppliedRevision, &m.HasProposedScript, &m.ValidationRunID, &m.NewTestNeeded); err != nil {
			return nil, nil, err
		}
		m.Sequence = strconv.FormatInt(sequence, 10)
		m.CreatedAt = m.CreatedAt.UTC()
		if m.Role == "assistant" && m.RunID != nil && m.BaseRevision != nil && m.AppliedRevision == nil && !m.HasProposedScript && m.ValidationRunID == nil {
			m.NewTestNeeded = isNewTestRecommendation(m.NewTestNeeded, m.Content)
		}
		messages = append(messages, m)
	}
	if order == "DESC" {
		slices.Reverse(messages)
	}
	return messages, nextCursor, rows.Err()
}

func (p *Postgres) conversationScript(ctx context.Context, testID, sessionID, messageID string) (ConversationScript, error) {
	tx, err := p.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return ConversationScript{}, err
	}
	defer tx.Rollback()
	session, err := readConversationSession(ctx, tx, testID, sessionID)
	if err != nil {
		return ConversationScript{}, err
	}
	detail := ConversationScript{ConversationID: session.ConversationID, TestID: testID, EditingSessionID: session.ID, MessageID: messageID}
	err = tx.QueryRowContext(ctx, `SELECT base.script,COALESCE(applied.script,m.proposed_script)
 FROM messages m
 LEFT JOIN draft_revisions base ON base.test_id=$3 AND base.revision=m.base_revision
 LEFT JOIN draft_revisions applied ON applied.test_id=$3 AND applied.revision=m.applied_revision
 WHERE m.conversation_id=$1 AND m.id=$2 AND m.role='assistant'
 AND (m.applied_revision IS NOT NULL OR m.proposed_script IS NOT NULL)`,
		detail.ConversationID, messageID, testID).Scan(&detail.BaseScript, &detail.ResultScript)
	if err != nil {
		return ConversationScript{}, dbError(err)
	}
	return detail, tx.Commit()
}
