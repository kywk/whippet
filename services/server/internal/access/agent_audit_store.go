package access

import (
	"context"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
)

func (s store) recordAgentToolAudit(ctx context.Context, token core.AgentToken, name, decision string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO agent_tool_audit(id,token_id,workspace_id,tool_name,decision) VALUES($1,$2,$3,$4,$5)`, core.NewID(), token.ID, token.WorkspaceID, name, decision)
	return err
}

func (s store) agentToolAudits(ctx context.Context, workspace string, limit int, before string) ([]AgentToolAudit, error) {
	var beforeTime any
	var beforeID any
	if before != "" {
		var t time.Time
		if err := s.db.QueryRowContext(ctx, `SELECT occurred_at FROM agent_tool_audit WHERE id=$1 AND workspace_id=$2`, before, workspace).Scan(&t); err != nil {
			return nil, core.ErrInvalid
		}
		beforeTime, beforeID = t, before
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,token_id,workspace_id,tool_name,decision,occurred_at FROM agent_tool_audit
		WHERE workspace_id=$1 AND ($2::timestamptz IS NULL OR (occurred_at,id)<($2::timestamptz,$3::uuid)) ORDER BY occurred_at DESC,id DESC LIMIT $4`, workspace, beforeTime, beforeID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []AgentToolAudit{}
	for rows.Next() {
		var item AgentToolAudit
		if err := rows.Scan(&item.ID, &item.TokenID, &item.WorkspaceID, &item.ToolName, &item.Decision, &item.OccurredAt); err != nil {
			return nil, err
		}
		item.OccurredAt = item.OccurredAt.UTC()
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return items, nil
}
