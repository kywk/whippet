package httpapi

import (
	"github.com/whippet/whippet/services/server/internal/core"
)

const (
	errManagementIdempotency core.ManagementError = "idempotency_conflict"
	errManagementUnsupported core.ManagementError = "unsupported_combination"
	errManagementDisabled    core.ManagementError = "disabled"
	errManagementTransport   core.ManagementError = "protected_transport_required"
)
