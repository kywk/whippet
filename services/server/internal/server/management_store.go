package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"strings"
)

type managementError string

func (e managementError) Error() string { return string(e) }

const (
	errManagementStale       managementError = "stale_revision"
	errManagementArchiving   managementError = "workspace_archiving"
	errManagementArchived    managementError = "workspace_archived"
	errManagementBusy        managementError = "resource_busy"
	errManagementAction      managementError = "action_unavailable"
	errManagementNotReady    managementError = "agent_not_ready"
	errManagementIdempotency managementError = "idempotency_conflict"
	errManagementUnsupported managementError = "unsupported_combination"
	errManagementDisabled    managementError = "disabled"
	errManagementTransport   managementError = "protected_transport_required"
	errManagementClaimPaused managementError = "claim_paused"
)

const (
	managementManaged     = "managed"
	managementSelfManaged = "self_managed"
	managementWaiting     = "waiting_connection"
	managementVerifying   = "verifying"
	managementReady       = "ready"
	managementFailed      = "failed"
	managementUnavailable = "disabled"
)

var managementPrimarySkills = []string{"acceptance-summary", "module-authoring", "test-author", "usecase-planner", "workspace-author"}

func validManagementEngine(engine string) bool {
	return engine == "builtin" || engine == "pi" || engine == "vercel"
}

func validManagementProvider(provider string) bool {
	return provider == "opencode" || provider == "openai-responses"
}

func validManagementModel(model string) bool {
	return modelName.MatchString(model) && !strings.HasPrefix(model, "opencode-go/")
}

func validManagementKey(key string) bool {
	if len(key) < 1 || len(key) > 4096 {
		return false
	}
	for i := range len(key) {
		if key[i] < 0x21 || key[i] > 0x7e {
			return false
		}
	}
	return true
}

func lockManagementSuperAdmin(ctx context.Context, tx *sql.Tx, actor platformActor) error {
	role, err := lockActorSiteRole(ctx, tx, actor)
	if err != nil {
		return err
	}
	if role != superAdmin {
		return errForbidden
	}
	return nil
}

func managementWorkspaceStatus(ctx context.Context, q queryDB, workspaceID string, lock bool) (state, mode string, err error) {
	query := `SELECT archive_status,COALESCE(archive_mode,'') FROM workspaces WHERE id=$1`
	if lock {
		query += ` FOR NO KEY UPDATE`
	}
	err = q.QueryRowContext(ctx, query, workspaceID).Scan(&state, &mode)
	return state, mode, dbError(err)
}

func managementWorkspaceError(state string) error {
	switch state {
	case "active":
		return nil
	case "archiving":
		return errManagementArchiving
	case "archived":
		return errManagementArchived
	default:
		return ErrConflict
	}
}

func activeManagementWorkspace(ctx context.Context, tx *sql.Tx, workspaceID string) error {
	state, _, err := managementWorkspaceStatus(ctx, tx, workspaceID, true)
	if err != nil {
		return err
	}
	return managementWorkspaceError(state)
}

func managementActorKind(actor platformActor) string {
	if actor.bootstrap {
		return "bootstrap"
	}
	return "user"
}

type managementExecer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func recordManagementAudit(ctx context.Context, q managementExecer, kind, actor, action, targetType, target string, workspace, requestID *string, result string, code *string) error {
	return (managementAudit{actorKind: kind, actorID: actor, action: action, target: targetType, targetID: target,
		workspace: workspace, requestID: requestID}).record(ctx, q, result, code)
}

func recordManagementAction(ctx context.Context, q managementExecer, actor platformActor, action, targetType, target string, workspace, requestID *string) error {
	entry := platformAudit(actor, action, targetType, target, workspace)
	entry.requestID = requestID
	return entry.record(ctx, q, "succeeded", nil)
}

func managementRequestDigest(value any, key []byte) ([]byte, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, ErrInvalid
	}
	defer clear(raw)
	if key == nil {
		digest := sha256.Sum256(raw)
		return digest[:], nil
	}
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write(raw)
	return mac.Sum(nil), nil
}

type managementPage[T any] struct {
	Items     []T     `json:"items"`
	NextAfter *string `json:"nextAfter"`
}

func paginateManagement[T any](items []T, limit int, id func(T) string) managementPage[T] {
	page := managementPage[T]{Items: items}
	if len(items) > limit {
		page.Items = items[:limit]
		page.NextAfter = stringPointer(id(items[limit-1]))
	}
	return page
}
