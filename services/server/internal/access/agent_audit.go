package access

import (
	"context"
	"encoding/base64"
	"strings"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
)

type AgentToolAudit struct {
	ID          string    `json:"id"`
	TokenID     string    `json:"tokenId"`
	WorkspaceID string    `json:"workspaceId"`
	ToolName    string    `json:"toolName"`
	Decision    string    `json:"decision"`
	OccurredAt  time.Time `json:"occurredAt"`
}

func (s *Service) RecordAgentToolAudit(ctx context.Context, token core.AgentToken, name, decision string) error {
	if name != "catalog_search" && name != "catalog_get" {
		name = "unknown"
	}
	switch decision {
	case "allowed", "denied", "failed", "rate_limited":
	default:
		return core.ErrInvalid
	}
	return s.store.recordAgentToolAudit(ctx, token, name, decision)
}

func (s *Service) AgentToolAudits(ctx context.Context, workspace string, limit int, before string) ([]AgentToolAudit, *string, error) {
	if !core.ValidID(workspace) || limit < 1 || limit > 100 {
		return nil, nil, core.ErrInvalid
	}
	var beforeID string
	if before != "" {
		decoded, err := base64.RawURLEncoding.DecodeString(before)
		parts := strings.Split(string(decoded), ":")
		if err != nil || len(parts) != 2 || parts[0] != workspace || !core.ValidID(parts[1]) {
			return nil, nil, core.ErrInvalid
		}
		beforeID = parts[1]
	}
	items, err := s.store.agentToolAudits(ctx, workspace, limit+1, beforeID)
	if err != nil {
		return nil, nil, err
	}
	var next *string
	if len(items) > limit {
		items = items[:limit]
		cursor := base64.RawURLEncoding.EncodeToString([]byte(workspace + ":" + items[len(items)-1].ID))
		next = &cursor
	}
	return items, next, nil
}
