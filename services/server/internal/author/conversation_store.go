package author

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/notice"
)

func readConversationScript(ctx context.Context, q core.QueryDB, conversation string, message string, test string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT base.script,COALESCE(applied.script,m.proposed_script)
 FROM messages m
 LEFT JOIN draft_revisions base ON base.test_id=$3 AND base.revision=m.base_revision
 LEFT JOIN draft_revisions applied ON applied.test_id=$3 AND applied.revision=m.applied_revision
 WHERE m.conversation_id=$1 AND m.id=$2 AND m.role='assistant'
 AND (m.applied_revision IS NOT NULL OR m.proposed_script IS NOT NULL)`, conversation, message, test)
}

func listConversationMessages(ctx context.Context, q core.QueryDB, conversation string, test string) (*sql.Rows, error) {
	return q.QueryContext(ctx, `SELECT m.id,m.role,m.content,m.created_at,m.run_id,m.base_revision,
        m.applied_revision,m.proposed_script,m.validation_run_id,m.new_test_needed,
        CASE WHEN m.role='assistant' THEN dr.script ELSE NULL END,m.notices
        FROM messages m LEFT JOIN draft_revisions dr ON dr.test_id=$2 AND dr.revision=m.base_revision
        WHERE m.conversation_id=$1 ORDER BY m.sequence`, conversation, test)
}

func latestActiveSessionAuthor(ctx context.Context, q core.QueryDB, test string, session string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT id FROM runs WHERE test_id=$1 AND editing_session_id=$2 AND kind='author'
        AND status IN ('queued','dispatched','running','collecting','cancelling')`, test, session)
}

func readVersionConversation(ctx context.Context, q core.QueryDB, test string, version string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT c.id
 FROM test_versions v JOIN tests t ON t.id=v.test_id
 JOIN editing_sessions e ON e.id=v.editing_session_id AND e.test_id=v.test_id
 JOIN conversations c ON c.id=e.conversation_id AND c.editing_session_id=e.id AND c.test_id=t.id AND c.workspace_id=t.workspace_id
 WHERE v.test_id=$1 AND v.id=$2 AND v.script_origin='ai'
 AND e.status='published' AND e.published_version_id=v.id AND c.owner_type='test'`, test, version)
}

func listVersionMessages(ctx context.Context, q core.QueryDB, conversation string, after int64, limit int) (*sql.Rows, error) {
	return q.QueryContext(ctx, `SELECT sequence,id,role,content,created_at,notices FROM messages
 WHERE conversation_id=$1 AND sequence>$2 ORDER BY sequence LIMIT $3`, conversation, after, limit)
}

func hasActiveAuthor(ctx context.Context, q core.QueryDB, test string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM runs WHERE test_id=$1 AND kind='author'
        AND status IN ('queued','dispatched','running','collecting','cancelling'))`, test)
}

func readAuthorTest(ctx context.Context, q core.QueryDB, test string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT kind,slug,name,published_version_id IS NOT NULL FROM tests WHERE id=$1`, test)
}

func listRecentMessages(ctx context.Context, q core.QueryDB, conversation string, limit int) (*sql.Rows, error) {
	return q.QueryContext(ctx, `SELECT role,content FROM messages WHERE conversation_id=$1 ORDER BY sequence DESC LIMIT $2`, conversation, limit)
}

func readValidationStatus(ctx context.Context, q core.QueryDB, run string, test string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT id,status,error FROM runs
            WHERE id=$1 AND test_id=$2 AND kind='validation'`, run, test)
}

func appendUserRequest(ctx context.Context, q core.Execer, message string, conversation string, content string, run string, revision int, notices []notice.Text) (sql.Result, error) {
	return q.ExecContext(ctx, `INSERT INTO messages(id,conversation_id,role,content,run_id,base_revision,notices)
        VALUES($1,$2,'user',$3,$4,$5,$6)`, message, conversation, content, run, revision, notice.Encode(notices))
}

// noteRequest records the platform sentences that open a continuation request.
func noteRequest(ctx context.Context, q core.Execer, run string, notices []notice.Text) error {
	_, err := q.ExecContext(ctx, `UPDATE messages SET notices=$2 WHERE run_id=$1 AND role='user'`, run, notice.Encode(notices))
	return err
}

func advanceEditingContext(ctx context.Context, q core.Execer, session string) (sql.Result, error) {
	return q.ExecContext(ctx, `UPDATE editing_sessions SET context_revision=context_revision+1 WHERE id=$1`, session)
}

func readReplacementPrompt(ctx context.Context, q core.QueryDB, reply string, conversation string, revision int) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT requested.content,reply.new_test_needed
 FROM messages reply JOIN messages requested ON requested.conversation_id=reply.conversation_id
  AND requested.run_id=reply.run_id AND requested.role='user'
 WHERE reply.id=$1 AND reply.conversation_id=$2 AND reply.role='assistant' AND reply.base_revision=$3
  AND reply.applied_revision IS NULL AND reply.proposed_script IS NULL AND reply.validation_run_id IS NULL
  AND reply.sequence=(SELECT MAX(sequence) FROM messages WHERE conversation_id=$2)`, reply, conversation, revision)
}

func insertEditingConversation(ctx context.Context, q core.Execer, conversation string, test string, session string) (sql.Result, error) {
	return q.ExecContext(ctx, `INSERT INTO conversations(id,test_id,editing_session_id,workspace_id) SELECT $1,id,$3,workspace_id FROM tests WHERE id=$2`, conversation, test, session)
}

func queryConversationPage(ctx context.Context, q core.QueryDB, id string, query ConversationPageQuery) (*sql.Rows, error) {
	args := []any{id, ConversationPageSize + 1}
	filter, order := "", "DESC"
	switch query.Direction {
	case "before":
		filter = " AND sequence < $3"
		args = append(args, query.Cursor)
	case "after":
		filter, order = " AND sequence > $3", "ASC"
		args = append(args, query.Cursor)
	}
	return q.QueryContext(ctx, `SELECT sequence,id,role,content,created_at,run_id,base_revision,
 applied_revision,proposed_script IS NOT NULL,validation_run_id,new_test_needed,notices
 FROM messages WHERE conversation_id=$1`+filter+` ORDER BY sequence `+order+` LIMIT $2`, args...)
}
