package author

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/corgi"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

type MessageRateLimit int

func (MessageRateLimit) Error() string { return "rate_limited" }

type MessageInput struct {
	TargetID, SessionID, Content string
	Revision                     int
	ContextRevision              int64
}

type MessageReceipt struct {
	RequestID      string                 `json:"requestId"`
	Previous       *string                `json:"previousRequestId,omitempty"`
	State          string                 `json:"state"`
	Sequence       int64                  `json:"sequence"`
	ConversationID *string                `json:"conversationId"`
	RunID          *string                `json:"runId"`
	Reason         *string                `json:"reasonCode"`
	Message        string                 `json:"message,omitempty"`
	Actions        []string               `json:"actions"`
	SimilarTest    *SimilarTestSuggestion `json:"similarTest,omitempty"`
}

func (r MessageReceipt) Pending() bool { return r.State == "accepted" || r.State == "classifying" }

func (r *MessageReceipt) present() {
	r.Actions = []string{}
	switch r.State {
	case "accepted", "classifying":
		r.Actions = []string{"cancel"}
	case "similar":
		if r.SimilarTest != nil {
			r.Actions = []string{"edit", "continue"}
		}
	case "needs_input":
		r.Message = "請補充頁面、操作或預期結果。"
		r.Actions = []string{"reply"}
	case "rejected":
		r.Message = "請描述要驗證的測試行為。"
		r.Actions = []string{"reply"}
	case "failed":
		r.Message = "無法確認分類結果，請檢查後再送出。"
		r.Actions = []string{"review"}
		if core.StringValue(r.Reason) == "target_changed" {
			r.Message = "權限、路由或對話版本已變更，請重新載入。"
		}
	}
}

type messageKey struct{ workspace, actor, id string }

func requestKey(ctx context.Context, id string) messageKey {
	return messageKey{core.WorkspaceGrantFromContext(ctx).WorkspaceID, core.ActorFromContext(ctx).User.ID, strings.ToLower(id)}
}

// Only return an actionable suggestion while its original, visible match still exists.
func receipt(ctx context.Context, q core.QueryDB, k messageKey) (MessageReceipt, error) {
	var r MessageReceipt
	var session, review *string
	var settings bool
	err := q.QueryRowContext(ctx, `SELECT request_id,previous_request_id,state,sequence,conversation_id,run_id,reason_code,
 editing_session_id,review_id,target_kind='workspace' FROM message_requests m
 WHERE workspace_id=$1 AND actor_id=$2 AND request_id=$3 AND
 (target_kind='workspace' OR EXISTS(SELECT 1 FROM tests t JOIN editing_sessions e ON e.test_id=t.id
 WHERE t.id=m.target_id AND t.workspace_id=m.workspace_id AND t.deleted_at IS NULL AND e.id=m.editing_session_id))`, k.workspace, k.actor, k.id).
		Scan(&r.RequestID, &r.Previous, &r.State, &r.Sequence, &r.ConversationID, &r.RunID, &r.Reason, &session, &review, &settings)
	if err != nil {
		return MessageReceipt{}, core.DBError(err)
	}
	if settings && !core.WorkspaceGrantFromContext(ctx).Permissions.ManageSettings {
		return MessageReceipt{}, core.ErrNotFound
	}
	if review != nil && session != nil {
		item, err := readNewTestReview(ctx, q, testcase.EditingSession{ID: *session, WorkspaceID: k.workspace})
		if err != nil {
			return MessageReceipt{}, err
		}
		if item != nil && item.ID == *review && item.TestID != "" {
			r.SimilarTest = &item.SimilarTestSuggestion
		}
	}
	r.present()
	return r, nil
}

func (p *Service[R]) LatestMessage(ctx context.Context, target, session string) (*MessageReceipt, error) {
	k := requestKey(ctx, "")
	err := p.store.db.QueryRowContext(ctx, `SELECT request_id FROM message_requests WHERE workspace_id=$1 AND actor_id=$2
 AND target_id=$3 AND editing_session_id IS NOT DISTINCT FROM NULLIF($4,'')::uuid ORDER BY created_at DESC LIMIT 1`, k.workspace, k.actor, target, session).Scan(&k.id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r, err := receipt(ctx, p.store.db, k)
	return &r, err
}

func (p *Service[R]) MessageStatus(ctx context.Context, key string, cancel bool) (MessageReceipt, error) {
	k := requestKey(ctx, key)
	r, err := receipt(ctx, p.store.db, k)
	if err != nil || !cancel || !r.Pending() {
		return r, err
	}
	_, err = p.store.db.ExecContext(ctx, `UPDATE message_requests SET state='cancelled',sequence=sequence+1,content=NULL,
 claim_until=NULL,next_check_at=NULL,updated_at=clock_timestamp() WHERE workspace_id=$1 AND actor_id=$2 AND request_id=$3
 AND state IN ('accepted','classifying')`, k.workspace, k.actor, k.id)
	if err != nil {
		return MessageReceipt{}, err
	}
	return receipt(ctx, p.store.db, k)
}

var sensitiveMessage = regexp.MustCompile(`(?i)(-----BEGIN [A-Z ]*PRIVATE KEY-----|\bBearer\s+[a-z0-9._~-]{8,}|\bsk-[a-z0-9_-]{16,}|(password|api[_-]?key|access[_-]?token|密碼|金鑰)["']?\s*[:=：]\s*["']?[^\s"']+)`)

func (p *Service[R]) AcceptMessage(ctx context.Context, key string, in MessageInput) (MessageReceipt, error) {
	var empty MessageReceipt
	if !core.ValidID(key) || ValidateUserMessage(in.Content) != nil || sensitiveMessage.MatchString(in.Content) || in.Revision < 1 || in.ContextRevision < 0 {
		return empty, core.ErrInvalid
	}
	k := requestKey(ctx, key)
	kind := "workspace"
	if in.SessionID != "" {
		kind = "test"
	}
	hash := core.ScriptHash("POST /api/" + kind + "s/" + in.TargetID + "/messages\n" + core.JSONText(in))
	tx, err := p.store.db.BeginTx(ctx, nil)
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	// Serialize this key even when two requests name different targets.
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, k.workspace+k.actor+k.id); err != nil {
		return empty, err
	}
	var old string
	err = tx.QueryRowContext(ctx, `SELECT payload_hash FROM message_requests WHERE workspace_id=$1 AND actor_id=$2 AND request_id=$3`, k.workspace, k.actor, k.id).Scan(&old)
	if err == nil {
		if old != hash {
			return empty, core.ErrConflict
		}
		return receipt(ctx, tx, k)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return empty, err
	}
	ctx, err = p.messageActor(ctx, tx, k.workspace, k.actor, kind == "workspace")
	if err != nil {
		return empty, err
	}
	if kind == "workspace" {
		if in.TargetID != k.workspace {
			return empty, core.ErrNotFound
		}
		if _, _, err = p.workspaces.OpenInterview(ctx, tx, k.workspace, in.Revision, in.ContextRevision); err != nil {
			return empty, err
		}
	} else {
		d, s, err := p.tests.RequireEditingDraft(ctx, tx, in.TargetID, in.SessionID)
		if err != nil {
			return empty, err
		}
		if s.WorkspaceID != k.workspace || s.TestDeleted {
			return empty, core.ErrNotFound
		}
		if err = core.CheckRevision(in.Revision, d.Revision); err != nil {
			return empty, err
		}
		var active bool
		if err = hasActiveAuthor(ctx, tx, in.TargetID).Scan(&active); err != nil {
			return empty, err
		}
		if active {
			return empty, core.ErrConflict
		}
		in.ContextRevision = s.ContextRevision
	}
	preflightSkill := "test-author"
	if kind == "workspace" {
		preflightSkill = "workspace-author"
	}
	if _, err = p.admitAuthor(ctx, tx, k.workspace, "", preflightSkill); err != nil {
		return empty, err
	}
	scope, err := messageScope(ctx, tx, k.workspace)
	if err != nil {
		return empty, err
	}
	var r MessageReceipt
	err = tx.QueryRowContext(ctx, `INSERT INTO message_requests(workspace_id,actor_id,request_id,target_kind,target_id,editing_session_id,
 revision,context_revision,scope_hash,payload_hash,content,previous_request_id)
 VALUES($1,$2,$3,$4,$5,NULLIF($6,'')::uuid,$7,$8,$9,$10,$11,
 (SELECT request_id FROM message_requests WHERE workspace_id=$1 AND actor_id=$2 AND target_id=$5
 AND editing_session_id IS NOT DISTINCT FROM NULLIF($6,'')::uuid ORDER BY created_at DESC LIMIT 1))
 ON CONFLICT DO NOTHING RETURNING request_id,state,sequence,previous_request_id`, k.workspace, k.actor, k.id, kind, in.TargetID, in.SessionID,
		in.Revision, in.ContextRevision, scope, hash, in.Content).Scan(&r.RequestID, &r.State, &r.Sequence, &r.Previous)
	if errors.Is(err, sql.ErrNoRows) {
		return empty, core.ErrConflict
	}
	if err != nil {
		return empty, err
	}
	r.present()
	return r, tx.Commit()
}

func messageScope(ctx context.Context, tx *sql.Tx, w string) (string, error) {
	var raw string
	var retry int
	err := tx.QueryRowContext(ctx, `SELECT jsonb_build_array(w.authorization_revision,w.current_proposal_id,w.scope_status,w.agent_runtime,
 g.corgi_workspace_id,g.corgi_project_id,g.key_version,g.author_target_type,g.author_target_id,g.external_target_type,g.external_target_id)::text,
 COALESCE((SELECT ceil(extract(epoch FROM max(d.retry_after)-now()))::int
 FROM gateway_author_dispatches d WHERE d.workspace_id=w.id AND d.corgi_project_id=g.corgi_project_id
 AND d.corgi_workspace_id=g.corgi_workspace_id AND d.last_reason_code='rate_limited'
 AND d.retry_after>now() AND d.settled_at IS NULL),0)
 FROM workspaces w LEFT JOIN workspace_gateway_configs g ON g.workspace_id=w.id WHERE w.id=$1
 AND (g.key_expires_at IS NULL OR g.key_expires_at>now()) AND (g.last_health_checked_at IS NULL OR g.last_health_checked_at<=now()-interval '1 minute'
 OR COALESCE(g.last_health_error_code,'') NOT IN ('credential_suspended','unauthenticated','project_suspended'))
 FOR SHARE OF w`, w).Scan(&raw, &retry)
	if retry > 0 {
		return "", MessageRateLimit(retry)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return "", corgi.ErrUnavailable
	}
	return core.ScriptHash(raw), err
}
