package gateway

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
)

type apiError struct {
	status  int
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *apiError) Error() string { return e.Code }

var (
	errUnauthenticated = &apiError{401, "unauthenticated", "Authentication required"}
	errForbidden       = &apiError{403, "forbidden", "Access denied"}
	errPolicy          = &apiError{403, "policy_denied", "Project policy denies this operation"}
	errNotFound        = &apiError{404, "not_found", "Resource not found"}
	errConflict        = &apiError{409, "idempotency_conflict", "Idempotency key is already in use"}
	errState           = &apiError{409, "invalid_state", "Resource is in an incompatible state"}
	errStale           = &apiError{409, "stale_lease", "Lease expired or version differs"}
	errVersion         = &apiError{409, "version_conflict", "Policy version differs"}
	errCapacity        = &apiError{409, "capacity_exhausted", "Resource capacity is unavailable"}
	errBudget          = &apiError{409, "model_budget_exhausted", "Model request budget exhausted"}
	errInternal        = &apiError{500, "internal_error", "Gateway operation failed"}
)

func invalid(message string) *apiError { return &apiError{400, "invalid_request", message} }

type reply struct {
	status int
	body   any
	cookie *http.Cookie
}

func respond(status int, body any) reply { return reply{status: status, body: body} }

type operation struct {
	ctx     context.Context
	tx      *sql.Tx
	now     time.Time
	request *http.Request
	gateway *Gateway
	host    Identity
	actor   principal
	event   AuditEvent
}

type endpoint func(*operation) (reply, error)

func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost, http.MethodPut, http.MethodPatch:
		// Read the network body before acquiring the database's scheduling lock.
		if r.Body != nil && r.Body != http.NoBody {
			original := r.Body
			defer original.Close()
			body, err := io.ReadAll(http.MaxBytesReader(w, original, requestLimit))
			if err != nil {
				writeError(w, invalid("Could not read JSON body or body exceeds 1 MiB"))
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
		}
	}
	g.mux.ServeHTTP(w, r)
}

func (g *Gateway) routes() {
	g.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := g.db.PingContext(r.Context()); err != nil {
			writeReply(w, respond(503, map[string]string{"status": "unavailable"}))
			return
		}
		writeReply(w, respond(200, map[string]string{"status": "ok"}))
	})
	g.mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { writeError(w, errNotFound) })
	g.route("POST /v1/admin/session", "", "session.login", login)
	g.route("GET /v1/admin/session", RoleProjectAdmin, "", session)
	g.route("DELETE /v1/admin/session", RoleProjectAdmin, "session.logout", logout)
	g.projectRoutes()
	g.taskRoutes()
	g.nodeRoutes()
	g.resourceRoutes()
	g.mux.HandleFunc("POST /v1/nodes/{node_id}/attempts/{attempt_id}/model", g.handleModel)
}

func (g *Gateway) route(pattern string, role Role, action string, handle endpoint) {
	g.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		out, err := g.execute(r, role, action, handle)
		if err != nil {
			var fault *apiError
			if !errors.As(err, &fault) {
				log.Printf("gateway: %s failed (%T)", pattern, err)
				fault = errInternal
			}
			writeError(w, fault)
			return
		}
		writeReply(w, out)
	})
}

func (g *Gateway) execute(r *http.Request, role Role, action string, handle endpoint) (reply, error) {
	ctx := r.Context()
	host, err := g.hostIdentity(r, role)
	if err != nil {
		return reply{}, err
	}
	tx, now, err := g.transaction(ctx)
	if err != nil {
		return reply{}, err
	}
	defer tx.Rollback()
	op := operation{ctx: ctx, tx: tx, now: now, request: r, gateway: g, host: host}
	if role != "" {
		op.actor, err = op.authenticate(role)
		if err != nil {
			return reply{}, err
		}
	}
	if err := op.expire(); err != nil {
		return reply{}, err
	}
	op.event = AuditEvent{
		At: now, Action: action, Outcome: "ok",
		ProjectID: op.actor.ProjectID, UserID: op.actor.UserID, NodeID: op.actor.nodeID,
	}
	if action != "" {
		if _, err := op.exec("SAVEPOINT gateway_operation"); err != nil {
			return reply{}, err
		}
	}
	out, err := handle(&op)
	if action != "" {
		if err != nil {
			var fault *apiError
			if !errors.As(err, &fault) {
				return reply{}, err
			}
			if _, rollbackErr := op.exec("ROLLBACK TO SAVEPOINT gateway_operation"); rollbackErr != nil {
				return reply{}, rollbackErr
			}
			op.event.Outcome = fault.Code
		}
		if op.event.Action != "" {
			if auditErr := op.audit(op.event); auditErr != nil {
				return reply{}, auditErr
			}
		}
	} else if err != nil {
		return reply{}, err
	}
	if commitErr := tx.Commit(); commitErr != nil {
		return reply{}, commitErr
	}
	return out, err
}

func (op *operation) exec(query string, args ...any) (sql.Result, error) {
	return op.tx.ExecContext(op.ctx, query, args...)
}

func (op *operation) row(query string, args ...any) *sql.Row {
	return op.tx.QueryRowContext(op.ctx, query, args...)
}

func (op *operation) rows(query string, args ...any) (*sql.Rows, error) {
	return op.tx.QueryContext(op.ctx, query, args...)
}

func writeReply(w http.ResponseWriter, out reply) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if out.cookie != nil {
		http.SetCookie(w, out.cookie)
	}
	if out.body != nil {
		w.Header().Set("Content-Type", "application/json")
	}
	w.WriteHeader(out.status)
	if out.body != nil {
		_ = json.NewEncoder(w).Encode(out.body)
	}
}

func writeError(w http.ResponseWriter, err *apiError) {
	if err.status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", "Bearer")
	}
	writeReply(w, respond(err.status, map[string]*apiError{"error": err}))
}

const requestLimit = 1 << 20

func decode(r *http.Request, value any, optional bool) error {
	var body []byte
	if r.Body != nil {
		var err error
		body, err = io.ReadAll(r.Body)
		if err != nil {
			return invalid("Could not read JSON body")
		}
	}
	body = bytes.TrimSpace(body)
	if optional && len(body) == 0 {
		return nil
	}
	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || contentType != "application/json" || len(body) == 0 || body[0] != '{' {
		return invalid("Expected a JSON object")
	}
	d := json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if err := d.Decode(value); err != nil || d.Decode(new(any)) != io.EOF {
		return invalid("Invalid JSON object or fields")
	}
	return nil
}

var identifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
var resultRef = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,511}$`)

func validID(value string) bool { return identifier.MatchString(value) }

func validLabel(value string, max int) bool {
	return len(value) <= max && strings.TrimSpace(value) != "" && !strings.ContainsRune(value, 0)
}

func ids(values []string) ([]string, error) {
	out := append([]string{}, values...)
	for _, value := range out {
		if !validID(value) {
			return nil, invalid("Invalid identifier in list")
		}
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

func subset(values, allowed []string) bool {
	for _, value := range values {
		if !slices.Contains(allowed, value) {
			return false
		}
	}
	return true
}

func intersection(values, allowed []string) []string {
	out := []string{}
	for _, value := range values {
		if slices.Contains(allowed, value) {
			out = append(out, value)
		}
	}
	return out
}

func randomID(prefix string) (string, error) {
	var value [32]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	return prefix + base64.RawURLEncoding.EncodeToString(value[:]), nil
}

func tokenHash(value string) []byte {
	hash := sha256.Sum256([]byte(value))
	return hash[:]
}

func canonicalJSON(raw json.RawMessage) (json.RawMessage, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var value any
	if err := d.Decode(&value); err != nil {
		return nil, invalid("Expected a JSON value")
	}
	return json.Marshal(value)
}

func jsonHash(value any) []byte {
	// Callers supply typed input whose raw JSON has already been decoded.
	body, _ := json.Marshal(value)
	hash := sha256.Sum256(body)
	return hash[:]
}

type scanner interface{ Scan(...any) error }

func collect[T any](rows *sql.Rows, scan func(scanner) (T, error)) ([]T, error) {
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		value, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, value)
	}
	return out, rows.Err()
}

func missing(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return errNotFound
	}
	return err
}

func asUTC(value *time.Time) {
	if value != nil {
		*value = value.UTC()
	}
}
