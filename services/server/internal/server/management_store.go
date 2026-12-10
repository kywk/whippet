package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/node"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

type managementError = core.ManagementError

const (
	errManagementStale                       = node.ErrManagementStale
	errManagementArchiving                   = workspacedomain.ErrManagementArchiving
	errManagementArchived                    = workspacedomain.ErrManagementArchived
	errManagementBusy                        = node.ErrManagementBusy
	errManagementAction                      = node.ErrManagementAction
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
