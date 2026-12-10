package author

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/testcase"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

const historyPageBytes = 8192
const historyPageItems = 6

var ErrHistoryUnavailable = core.ErrHistoryUnavailable

// This nonsecret bound is part of the existing immutable author payload.
type AuthorHistory struct {
	MaxSequence string `json:"maxSequence"`
}

type HistoryItem struct {
	Sequence       string `json:"sequence"`
	Role           string `json:"role"`
	Content        string `json:"content"`
	OffsetBytes    int64  `json:"offsetBytes"`
	HasMoreContent bool   `json:"hasMoreContent"`
}

type HistoryPage struct {
	WorkspaceID      string        `json:"workspaceId"`
	TestID           *string       `json:"testId"`
	RunID            string        `json:"runId"`
	AttemptID        string        `json:"attemptId"`
	EditingSessionID *string       `json:"editingSessionId"`
	ConversationID   string        `json:"conversationId"`
	MaxSequence      string        `json:"maxSequence"`
	Items            []HistoryItem `json:"items"`
	NextCursor       *string       `json:"nextCursor"`
}

func ConversationHistorySnapshot(ctx context.Context, q core.QueryDB, conversation string) (*AuthorHistory, error) {
	h := &AuthorHistory{}
	err := readHistoryMaxSequence(ctx, q, conversation).Scan(&h.MaxSequence)
	return h, err
}

func HistorySequence(value string) (int64, error) {
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil || n < 0 || strconv.FormatInt(n, 10) != value {
		return 0, core.ErrInvalid
	}
	return n, nil
}

func historyCursor(cursor *string, max int64) (sequence, offset int64, err error) {
	if cursor == nil {
		return max, 0, nil
	}
	parts := strings.Split(*cursor, ":")
	if len(parts) != 2 || len(*cursor) > 40 {
		return 0, 0, core.ErrInvalid
	}
	sequence, err = HistorySequence(parts[0])
	if err != nil || sequence > max {
		return 0, 0, core.ErrInvalid
	}
	offset, err = HistorySequence(parts[1])
	if err != nil || offset > 9007199254740991 {
		return 0, 0, core.ErrInvalid
	}
	return sequence, offset, nil
}

func historyPosition(sequence, offset int64) *string {
	return core.StringPointer(strconv.FormatInt(sequence, 10) + ":" + strconv.FormatInt(offset, 10))
}

type historyRow struct {
	sequence int64
	role     string
	content  []byte // At most historyPageBytes+4, starting at this row's offset.
	total    int64
}

// Rows are newest first. One look-ahead row distinguishes a full last page from
// a continuation. Offsets refer to UTF-8 bytes, never JS string code units.
func historyFragments(rows []historyRow, sequence, offset int64) ([]HistoryItem, *string, error) {
	items := []HistoryItem{}
	if offset > 0 && (len(rows) == 0 || rows[0].sequence != sequence) {
		return nil, nil, core.ErrInvalid
	}
	remaining := historyPageBytes
	for _, row := range rows {
		start := int64(0)
		if row.sequence == sequence {
			start = offset
		}
		if start > row.total || len(row.content) > 0 && !utf8.RuneStart(row.content[0]) {
			return nil, nil, core.ErrInvalid
		}
		if start > 0 && start == row.total {
			continue
		}
		if len(items) == historyPageItems || remaining == 0 {
			return items, historyPosition(row.sequence, start), nil
		}
		n := min(len(row.content), remaining)
		for n > 0 && !utf8.Valid(row.content[:n]) {
			n--
		}
		if n == 0 && row.total > start {
			return items, historyPosition(row.sequence, start), nil
		}
		more := start+int64(n) < row.total
		items = append(items, HistoryItem{Sequence: strconv.FormatInt(row.sequence, 10), Role: row.role,
			Content: string(row.content[:n]), OffsetBytes: start, HasMoreContent: more})
		remaining -= n
		if more {
			return items, historyPosition(row.sequence, start+int64(n)), nil
		}
	}
	return items, nil, nil
}

func (p *Service[R]) ConversationHistory(ctx context.Context, manager, run, attempt string, cursor *string, request HarnessToolRequest, registry *toolregistry.ToolRegistry) (HistoryPage, error) {
	page := HistoryPage{RunID: run, AttemptID: attempt, Items: []HistoryItem{}}
	tx, err := p.store.db.BeginTx(ctx, nil)
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	var kind string
	var raw []byte
	err = readHarnessInput(ctx, tx, run).
		Scan(&page.WorkspaceID, &page.TestID, &page.EditingSessionID, &kind, &raw)
	if err != nil {
		return page, core.DBError(err)
	}
	var input AuthorInput
	if kind != "author" || json.Unmarshal(raw, &input) != nil || input.History == nil ||
		!core.ValidID(input.ConversationID) || !containsHistoryTool(input.AllowedTools) {
		return page, ErrHistoryUnavailable
	}
	if err := ValidateToolSnapshot(input, registry, request.Name); err != nil {
		return page, err
	}
	max, err := HistorySequence(input.History.MaxSequence)
	if err != nil {
		return page, ErrHistoryUnavailable
	}
	sequence, offset, err := historyCursor(cursor, max)
	if err != nil {
		return page, err
	}
	page.ConversationID, page.MaxSequence = input.ConversationID, input.History.MaxSequence
	// Preserve the existing Workspace -> Test/Conversation -> Draft -> Run lock
	// order. Cancellation cannot change the checked Run while this page is read.
	if page.TestID != nil {
		if page.EditingSessionID == nil || input.EditingSessionID != *page.EditingSessionID {
			return page, ErrHistoryUnavailable
		}
		d, s, err := testcase.RequireEditingDraft(ctx, tx, *page.TestID, *page.EditingSessionID, testcase.ExistingWorkspaceWork)
		if err != nil {
			if errors.Is(err, core.ErrNotFound) || errors.Is(err, core.ErrConflict) {
				return page, ErrHistoryUnavailable
			}
			return page, err
		}
		if s.WorkspaceID != page.WorkspaceID || s.ConversationID != input.ConversationID || d.Revision != input.BaseRevision || s.ContextRevision != input.ContextRevision {
			return page, ErrHistoryUnavailable
		}
	} else {
		if page.EditingSessionID != nil || input.EditingSessionID != "" {
			return page, ErrHistoryUnavailable
		}
		w, _, err := workspacedomain.ReadCore(ctx, tx, page.WorkspaceID, true)
		if err != nil {
			return page, err
		}
		var conversation string
		var revision int64
		if err = lockWorkspaceConversation(ctx, tx, page.WorkspaceID).Scan(&conversation, &revision); err != nil {
			return page, core.DBError(err)
		}
		if conversation != input.ConversationID || w.Revision != input.BaseRevision || revision != input.ContextRevision {
			return page, ErrHistoryUnavailable
		}
	}
	var owned bool
	owner := "test"
	if page.TestID == nil {
		owner = "workspace"
	}
	if err = conversationOwned(ctx, tx, input.ConversationID, page.WorkspaceID, page.TestID, page.EditingSessionID, owner).Scan(&owned); err != nil {
		return page, err
	}
	if !owned {
		return page, ErrHistoryUnavailable
	}
	var assigned, currentAttempt *string
	var status string
	var released bool
	if err = lockHarnessRun(ctx, tx, run).
		Scan(&assigned, &currentAttempt, &status, &released); err != nil {
		return page, core.DBError(err)
	}
	if assigned == nil || *assigned != manager || currentAttempt == nil || *currentAttempt != attempt || released || (status != "dispatched" && status != "running") {
		return page, ErrHistoryUnavailable
	}
	dispatch, err := p.gateway.Callback(ctx, tx, run, attempt, manager)
	if err != nil {
		return page, err
	}
	var priorHash string
	var priorResult []byte
	err = readHistoryReceipt(ctx, tx, run, attempt, request.CallID).Scan(&priorHash, &priorResult)
	if err == nil {
		if priorHash != core.ScriptHash(string(request.Arguments)) {
			return page, core.ErrConflict
		}
		if err = p.gateway.AuthorizeTool(ctx, tx, dispatch, request.CallID, request.Name, priorHash, true); err != nil {
			return page, err
		}
		if err = json.Unmarshal(priorResult, &page); err != nil {
			return page, err
		}
		return page, tx.Commit()
	}
	if err != sql.ErrNoRows {
		return page, err
	}
	var count, other int
	if err = countHarnessCalls(ctx, tx, run, attempt).Scan(&count, &other); err != nil {
		return page, err
	}
	if count >= 4 || count+other >= input.Budget.MaxToolCalls {
		return page, ErrHistoryUnavailable
	}
	if err := p.gateway.AuthorizeTool(ctx, tx, dispatch, request.CallID, request.Name, core.ScriptHash(string(request.Arguments)), false); err != nil {
		return page, err
	}
	// Bound database reads as well as response size. Clamp only the extraction
	// position; historyFragments still rejects an offset beyond the real length.
	rows, err := queryHistoryFragments(ctx, tx, input.ConversationID, sequence, offset, historyPageBytes+4, historyPageItems+2)
	if err != nil {
		return page, err
	}
	var values []historyRow
	for rows.Next() {
		var value historyRow
		if err = rows.Scan(&value.sequence, &value.role, &value.total, &value.content); err != nil {
			rows.Close()
			return page, err
		}
		values = append(values, value)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return page, err
	}
	page.Items, page.NextCursor, err = historyFragments(values, sequence, offset)
	if err != nil {
		return page, err
	}
	raw, marshalErr := json.Marshal(page)
	if marshalErr != nil {
		return page, marshalErr
	}
	tool, ok := registry.Tool(request.Name)
	if !ok || len(raw) > tool.Limits.MaxOutputBytes {
		return page, ErrHistoryUnavailable
	}
	if _, err = insertHistoryReceipt(ctx, tx, run, attempt, request.CallID, core.ScriptHash(string(request.Arguments)), string(raw)); err != nil {
		return page, err
	}
	if err = tx.Commit(); err != nil {
		return page, err
	}
	return page, nil
}

func containsHistoryTool(tools []string) bool {
	for _, name := range tools {
		if name == "read_conversation_history" {
			return true
		}
	}
	return false
}
