package agentaccess

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/notice"
)

// Error carries the contracts/agent-access-v1.md §4 code. It unwraps to the
// matching core sentinel so existing HTTP mapping keeps working.
type Error struct {
	Code      string
	Reason    string
	Status    int
	Retryable bool
	// Notice names the sentence in Reason. It is empty for plain diagnostics.
	Notice notice.Text
	base   error
}

func (e *Error) Error() string {
	if e.Reason != "" {
		return e.Code + ": " + e.Reason
	}
	return e.Code
}
func (e *Error) Unwrap() error { return e.base }

func newErr(code string, status int, base error, format string, args ...any) *Error {
	return &Error{Code: code, Status: status, base: base, Reason: fmt.Sprintf(format, args...)}
}

// Noticed builds an error whose reason is a coded sentence.
func Noticed(status int, code string, text notice.Text) *Error {
	return &Error{Code: code, Status: status, Reason: text.Message, Notice: text}
}

func errInvalid(format string, args ...any) error {
	return newErr("invalid_request", http.StatusBadRequest, core.ErrInvalid, format, args...)
}
func errNotFound(what string) error {
	return newErr("not_found", http.StatusNotFound, core.ErrNotFound, "%s", what)
}
func errForbidden(format string, args ...any) error {
	return newErr("forbidden", http.StatusForbidden, core.ErrForbidden, format, args...)
}
func errGrantRevoked(format string, args ...any) error {
	return newErr("grant_revoked", http.StatusForbidden, core.ErrForbidden, format, args...)
}
func errRevision(format string, args ...any) error {
	return newErr("revision_conflict", http.StatusConflict, core.ErrConflict, format, args...)
}
func errNotConfigured(format string, args ...any) error {
	return newErr("not_configured", http.StatusConflict, core.ErrConflict, format, args...)
}
func errIdempotency(format string, args ...any) error {
	return newErr("idempotency_conflict", http.StatusConflict, core.ErrConflict, format, args...)
}
func errInstance(code string, format string, args ...any) error {
	return newErr(code, http.StatusConflict, core.ErrConflict, format, args...)
}

// CodeOf returns the contract code of err, or "" for other errors.
func CodeOf(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}
