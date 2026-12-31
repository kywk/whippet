package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/notice"
)

const bodyLimit = 2 << 20

// Handler serves B (/api/agent/v1). Authentication is the instance Bearer only;
// Web sessions, MCP interactive tokens and Manager tokens never reach it.
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	timed := func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
			defer cancel()
			h.ServeHTTP(w, r.WithContext(ctx))
		})
	}
	mux.Handle("POST /api/agent/v1/pair", timed(http.HandlerFunc(s.hPair)))
	auth := func(h func(http.ResponseWriter, *http.Request, Instance)) http.Handler {
		return timed(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token, ok := bearer(r)
			if !ok {
				writeErr(w, errIdentity())
				return
			}
			in, err := s.Authenticate(r.Context(), token)
			if err != nil {
				writeErr(w, err)
				return
			}
			h(w, r, in)
		}))
	}
	mux.Handle("POST /api/agent/v1/rotate", auth(s.hRotate))
	mux.Handle("POST /api/agent/v1/check-in", auth(s.hCheckIn))
	mux.Handle("POST /api/agent/v1/claim", auth(s.hClaim))
	mux.Handle("POST /api/agent/v1/attempts/{id}/heartbeat", auth(s.hHeartbeat))
	mux.Handle("POST /api/agent/v1/attempts/{id}/tool", auth(s.hTool))
	mux.Handle("POST /api/agent/v1/attempts/{id}/submit", auth(s.hSubmit))
	mux.Handle("POST /api/agent/v1/attempts/{id}/release", auth(s.hRelease))
	mux.Handle("POST /api/agent/v1/reconcile", auth(s.hReconcile))
	mux.Handle("POST /api/agent/v1/probes/{id}/result", auth(s.hProbeResult))
	s.registerCredentialRoutes(mux, auth)
	s.registerEvidenceRoutes(mux, auth)
	mux.HandleFunc("/api/agent/v1/", func(w http.ResponseWriter, _ *http.Request) {
		writeErr(w, notFound("route not found"))
	})
	return mux
}

func bearer(r *http.Request) (string, bool) {
	h := r.Header.Values("Authorization")
	if len(h) != 1 {
		return "", false
	}
	scheme, token, ok := strings.Cut(h[0], " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" || strings.ContainsAny(token, " \t") {
		return "", false
	}
	return token, true
}

func readJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, bodyLimit))
	if err != nil || core.StrictJSONNoDuplicates(raw) != nil {
		return errInvalid(notice.BodyNotJSON.Text())
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(dst) != nil {
		return errInvalid(notice.BodyFieldsInvalid.Text())
	}
	return nil
}

type errBody struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	TraceID   string `json:"traceId"`
	Retryable bool   `json:"retryable"`
	// Reason is the code of the sentence in Message.
	Reason notice.Code    `json:"reason,omitempty"`
	Params map[string]any `json:"params,omitempty"`
}

func writeErr(w http.ResponseWriter, err error) {
	trace := core.NewID()
	var ra *RetryAfterError
	if errors.As(err, &ra) {
		secs := int(ra.After.Seconds()) + 1
		if secs < 1 {
			secs = 1
		}
		w.Header().Set("Retry-After", strconv.Itoa(secs))
	}
	var ae *agentaccess.Error
	body, status := errBody{Code: "internal", Message: notice.BridgeInternal.Text().Message, Reason: notice.BridgeInternal, TraceID: trace, Retryable: true}, http.StatusInternalServerError
	if errors.As(err, &ae) {
		body, status = errBody{Code: ae.Code, Message: ae.Reason, Reason: ae.Notice.Code, Params: ae.Notice.Params, TraceID: trace, Retryable: ae.Retryable}, ae.Status
	} else if errors.Is(err, core.ErrInvalid) {
		body, status = errBody{Code: "invalid_request", Message: notice.BridgeRequestInvalid.Text().Message, Reason: notice.BridgeRequestInvalid, TraceID: trace}, http.StatusBadRequest
	} else {
		slog.Error("bridge request failed", "traceId", trace, "error", err.Error())
	}
	writeJSON(w, status, map[string]any{"error": body})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Service) hPair(w http.ResponseWriter, r *http.Request) {
	var req PairRequest
	if err := readJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	res, err := s.Pair(r.Context(), host, req)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, res)
}

func (s *Service) hRotate(w http.ResponseWriter, r *http.Request, in Instance) {
	var req struct {
		RequestID string `json:"requestId"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	res, err := s.Rotate(r.Context(), in, req.RequestID)
	respond(w, http.StatusOK, res, err)
}

func (s *Service) hCheckIn(w http.ResponseWriter, r *http.Request, in Instance) {
	var req CheckInRequest
	if err := readJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	res, err := s.CheckIn(r.Context(), in, req)
	respond(w, http.StatusOK, res, err)
}

func (s *Service) hClaim(w http.ResponseWriter, r *http.Request, in Instance) {
	var req ClaimRequest
	if err := readJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	res, err := s.Claim(r.Context(), in, req)
	if err != nil {
		writeErr(w, err)
		return
	}
	if res.Lease == nil {
		secs := int(res.RetryAfter.Seconds())
		if secs < 1 {
			secs = 1
		}
		w.Header().Set("Retry-After", strconv.Itoa(secs))
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Service) hHeartbeat(w http.ResponseWriter, r *http.Request, in Instance) {
	var req HeartbeatRequest
	if err := readJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	res, err := s.Heartbeat(r.Context(), in, r.PathValue("id"), req)
	respond(w, http.StatusOK, res, err)
}

func (s *Service) hTool(w http.ResponseWriter, r *http.Request, in Instance) {
	var req ToolRequest
	if err := readJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	res, err := s.Tool(r.Context(), in, r.PathValue("id"), req)
	respond(w, http.StatusOK, res, err)
}

func (s *Service) hSubmit(w http.ResponseWriter, r *http.Request, in Instance) {
	var req SubmitRequest
	if err := readJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	res, err := s.Submit(r.Context(), in, r.PathValue("id"), req)
	respond(w, http.StatusOK, res, err)
}

func (s *Service) hRelease(w http.ResponseWriter, r *http.Request, in Instance) {
	var req ReleaseRequest
	if err := readJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	res, err := s.Release(r.Context(), in, r.PathValue("id"), req)
	respond(w, http.StatusOK, res, err)
}

func (s *Service) hReconcile(w http.ResponseWriter, r *http.Request, in Instance) {
	var req ReconcileRequest
	if err := readJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	res, err := s.Reconcile(r.Context(), in, req)
	respond(w, http.StatusOK, res, err)
}

func respond(w http.ResponseWriter, status int, v any, err error) {
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, status, v)
}
