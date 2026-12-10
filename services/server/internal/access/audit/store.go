package audit

import (
	"context"

	"github.com/whippet/whippet/services/server/internal/core"
)

type Entry struct {
	ActorKind   string
	ActorID     string
	Action      string
	TargetType  string
	TargetID    string
	WorkspaceID *string
	RequestID   *string
}

func ForActor(actor core.Actor, action, targetType, targetID string, workspace *string) Entry {
	kind, id := "user", actor.User.ID
	if actor.Bootstrap {
		kind = "bootstrap"
	} else if id == "" {
		kind, id = "system", "server"
	}
	return Entry{ActorKind: kind, ActorID: id, Action: action, TargetType: targetType, TargetID: targetID, WorkspaceID: workspace}
}

type Store struct{}

// Append uses the caller's executor so an audit entry can commit with its action.
func (Store) Append(ctx context.Context, exec core.Execer, entry Entry, outcome string, code *string) error {
	_, err := exec.ExecContext(ctx, `INSERT INTO site_management_audit(actor_kind,actor_id,action,target_type,target_id,workspace_id,outcome,code,request_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, entry.ActorKind, entry.ActorID, entry.Action, entry.TargetType, entry.TargetID, entry.WorkspaceID, outcome, code, entry.RequestID)
	return err
}
