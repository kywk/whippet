package workspace

import (
	"context"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/notice"
)

func markProposalStale(ctx context.Context, q core.Execer, proposalID, reason string) error {
	_, err := q.ExecContext(ctx, `UPDATE workspace_proposals SET status='stale',invalidation_reason=$2 WHERE id=$1`, proposalID, reason)
	return err
}

func confirmProposalScope(ctx context.Context, q core.Execer, proposalID string) error {
	_, err := q.ExecContext(ctx, `UPDATE workspace_proposals SET scope_confirmed=true WHERE id=$1`, proposalID)
	return err
}

func confirmWorkspaceScope(ctx context.Context, q core.Execer, id string) error {
	_, err := q.ExecContext(ctx, `UPDATE workspaces SET scope_status='confirmed',authorization_revision=authorization_revision+1 WHERE id=$1 AND canonical_config IS NULL`, id)
	return err
}

func cancelWorkspaceProposal(ctx context.Context, q core.Execer, proposalID string) error {
	_, err := q.ExecContext(ctx, `UPDATE workspace_proposals SET status='cancelled',scope_confirmed=false,invalidation_reason='cancelled' WHERE id=$1`, proposalID)
	return err
}

func clearWorkspaceScope(ctx context.Context, q core.Execer, id string) error {
	_, err := q.ExecContext(ctx, `UPDATE workspaces SET scope_status='unconfirmed',authorization_revision=authorization_revision+1 WHERE id=$1 AND canonical_config IS NULL`, id)
	return err
}

func applyCanonicalConfig(ctx context.Context, q core.Execer, id string, config WorkspaceConfig, projection WorkspaceSettings, formal workspaceLoginState) error {
	_, err := q.ExecContext(ctx, `UPDATE workspaces SET name=$2,settings=$3,canonical_config=$4,lifecycle='active',scope_status='confirmed',
 login_state=$5,authorization_revision=authorization_revision+1 WHERE id=$1`, id, config.Name, SettingsJSON(&projection), core.JSONText(config), core.JSONText(formal))
	return err
}

func applyProposal(ctx context.Context, q core.Execer, proposalID string, revision int, formal workspaceLoginState) error {
	_, err := q.ExecContext(ctx, `UPDATE workspace_proposals SET status='applied',scope_confirmed=true,applied_revision=$2,login_state=$3 WHERE id=$1`, proposalID, revision, core.JSONText(formal))
	return err
}

func appendInterviewRequest(ctx context.Context, q core.Execer, conversationID, content, runID string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO messages(id,conversation_id,role,content,run_id) VALUES($1,$2,'user',$3,$4)`, core.NewID(), conversationID, content, runID)
	return err
}

func advanceInterviewContext(ctx context.Context, q core.Execer, conversationID string) error {
	_, err := q.ExecContext(ctx, `UPDATE conversations SET context_revision=context_revision+1 WHERE id=$1`, conversationID)
	return err
}

func stalePendingProposals(ctx context.Context, q core.Execer, workspaceID string) error {
	_, err := q.ExecContext(ctx, `UPDATE workspace_proposals SET status='stale',invalidation_reason='context_changed' WHERE workspace_id=$1 AND status='pending'`, workspaceID)
	return err
}

func appendInterviewReply(ctx context.Context, q core.Execer, conversationID, message, runID string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO messages(id,conversation_id,role,content,run_id,notices) VALUES($1,$2,'assistant',$3,$4,$5)`, core.NewID(), conversationID, message, runID, notice.Encode(notice.FromWorker(message)))
	return err
}

func updateInterviewContext(ctx context.Context, q core.Execer, conversationID string, nextContext int64, summary *string) error {
	_, err := q.ExecContext(ctx, `UPDATE conversations SET context_revision=$2,conversation_summary=COALESCE($3,conversation_summary) WHERE id=$1`, conversationID, nextContext, summary)
	return err
}

func supersedePendingProposals(ctx context.Context, q core.Execer, workspaceID string) error {
	_, err := q.ExecContext(ctx, `UPDATE workspace_proposals SET status='superseded',invalidation_reason='superseded' WHERE workspace_id=$1 AND status='pending'`, workspaceID)
	return err
}

func insertInterviewProposal(ctx context.Context, q core.Execer, proposal WorkspaceProposal, carried workspaceLoginState) error {
	_, err := q.ExecContext(ctx, `INSERT INTO workspace_proposals(id,workspace_id,conversation_id,source_run_id,base_revision,context_revision,status,content,scope_hash,scope_confirmed,login_state)
 VALUES($1,$2,$3,$4,$5,$6,'pending',$7,$8,$9,$10)`, proposal.ID, proposal.WorkspaceID, proposal.ConversationID, proposal.SourceRunID, proposal.BaseRevision, proposal.ContextRevision, core.JSONText(&proposal.Content), proposal.ScopeHash, proposal.ScopeConfirmed, core.JSONText(carried))
	return err
}

func selectCurrentProposal(ctx context.Context, q core.Execer, workspaceID, proposalID string, confirmed bool) error {
	_, err := q.ExecContext(ctx, `UPDATE workspaces SET current_proposal_id=$2,scope_status=CASE WHEN canonical_config IS NULL THEN $3 ELSE scope_status END WHERE id=$1`, workspaceID, proposalID, map[bool]string{true: "confirmed", false: "unconfirmed"}[confirmed])
	return err
}

func readInterviewRevision(ctx context.Context, q core.QueryDB, workspace, conversation string) (int64, error) {
	var revision int64
	err := q.QueryRowContext(ctx, `SELECT context_revision FROM conversations WHERE id=$1 AND workspace_id=$2 AND owner_type='workspace'`, conversation, workspace).Scan(&revision)
	return revision, err
}

func ReadConversation(ctx context.Context, q core.QueryDB, id string) (WorkspaceConversation, error) {
	c := WorkspaceConversation{WorkspaceID: id, OwnerType: "workspace", Messages: []Message{}}
	err := q.QueryRowContext(ctx, `SELECT c.id,c.context_revision,c.conversation_summary,
 (SELECT r.id FROM runs r WHERE r.workspace_id=c.workspace_id AND r.test_id IS NULL AND r.kind='author' AND r.status IN ('queued','dispatched','running','collecting','cancelling'))
 FROM conversations c WHERE c.workspace_id=$1 AND c.owner_type='workspace'`, id).Scan(&c.ID, &c.ContextRevision, &c.ConversationSummary, &c.ActiveRunID)
	if err != nil {
		return c, core.DBError(err)
	}
	rows, err := q.QueryContext(ctx, `SELECT id,role,content,created_at,run_id,notices FROM messages WHERE conversation_id=$1 ORDER BY sequence`, c.ID)
	if err != nil {
		return c, err
	}
	defer rows.Close()
	for rows.Next() {
		var m Message
		if err := rows.Scan(&m.ID, &m.Role, &m.Content, &m.CreatedAt, &m.RunID, &m.Notices); err != nil {
			return c, err
		}
		m.CreatedAt = m.CreatedAt.UTC()
		c.Messages = append(c.Messages, m)
	}
	return c, rows.Err()
}
