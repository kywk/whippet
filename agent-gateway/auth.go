package gateway

import (
	"crypto/subtle"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/lib/pq"
)

const adminCookie = "gateway_admin_session"

type principal struct {
	Identity
	keyID       string
	nodeID      string
	sessionHash []byte
}

func (g *Gateway) hostIdentity(r *http.Request, required Role) (Identity, error) {
	if required == "" || required == roleNode || g.identity == nil || r.Header.Get("Authorization") != "" {
		return Identity{}, nil
	}
	if required == RoleProjectAdmin || required == RolePlatformAdmin {
		if _, err := r.Cookie(adminCookie); err == nil {
			return Identity{}, nil
		}
	}
	identity, err := g.identity(r)
	if err != nil {
		return Identity{}, errUnauthenticated
	}
	return identity, nil
}

func (op *operation) authenticate(required Role) (principal, error) {
	r := op.request
	var actor principal
	var err error
	if header := r.Header.Get("Authorization"); header != "" {
		scheme, token, ok := strings.Cut(header, " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" || strings.ContainsAny(token, " \t") {
			return principal{}, errUnauthenticated
		}
		actor, err = op.bearer(token)
	} else {
		if required == RoleProjectAdmin || required == RolePlatformAdmin {
			if cookie, cookieErr := r.Cookie(adminCookie); cookieErr == nil {
				if !op.validAdminOrigin() {
					return principal{}, errForbidden
				}
				actor, err = op.sessionActor(cookie.Value)
			}
		}
		if actor.Role == "" && err == nil {
			actor.Identity = op.host
		}
	}
	if err != nil {
		return principal{}, err
	}
	if actor.Role == "" {
		return principal{}, errUnauthenticated
	}
	if actor.Role != required && !(required == RoleProjectAdmin && actor.Role == RolePlatformAdmin) {
		return principal{}, errForbidden
	}
	if actor.Role == RoleProject && !validID(actor.UserID) {
		return principal{}, errUnauthenticated
	}
	if actor.Role == roleNode && actor.nodeID != r.PathValue("node_id") {
		return principal{}, errNotFound
	}
	return actor, nil
}

func (op *operation) bearer(token string) (principal, error) {
	hash := tokenHash(token)
	if op.gateway.adminBearer && subtle.ConstantTimeCompare(hash, op.gateway.adminHash[:]) == 1 {
		return principal{Identity: Identity{Role: RolePlatformAdmin}}, nil
	}
	actor := principal{}
	switch {
	case strings.HasPrefix(token, "gw_project_"):
		err := op.row(`SELECT id, project_id, role, workspace_ids FROM gateway_keys
			WHERE token_hash=$1 AND revoked_at IS NULL`, hash).
			Scan(&actor.keyID, &actor.ProjectID, &actor.Role, pq.Array(&actor.WorkspaceIDs))
		if err != nil {
			return principal{}, authFailure(err)
		}
		if actor.Role == RoleProject {
			actor.UserID = op.request.Header.Get("X-Gateway-User-ID")
		}
	case strings.HasPrefix(token, "gw_node_"):
		if err := op.row(`SELECT id FROM gateway_nodes WHERE token_hash=$1`, hash).Scan(&actor.nodeID); err != nil {
			return principal{}, authFailure(err)
		}
		actor.Role = roleNode
	default:
		return principal{}, errUnauthenticated
	}
	return actor, nil
}

func authFailure(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return errUnauthenticated
	}
	return err
}

func (op *operation) sessionActor(token string) (principal, error) {
	hash := tokenHash(token)
	var found bool
	err := op.row(`SELECT EXISTS (SELECT 1 FROM gateway_sessions
		WHERE token_hash=$1 AND bootstrap_hash=$2 AND expires_at>$3)`,
		hash, op.gateway.adminHash[:], op.now).Scan(&found)
	if err == nil && (!found || !op.gateway.adminBearer) {
		err = errUnauthenticated
	}
	return principal{Identity: Identity{Role: RolePlatformAdmin}, sessionHash: hash}, err
}

func (op *operation) validAdminOrigin() bool {
	origin := op.request.Header.Get("Origin")
	if origin == "" {
		return true
	}
	expected := op.gateway.adminOrigin
	if expected == "" {
		scheme := "http"
		if op.request.TLS != nil {
			scheme = "https"
		}
		expected = scheme + "://" + op.request.Host
	}
	return origin == expected
}

func (op *operation) cookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name: adminCookie, Value: value, Path: "/v1/admin", MaxAge: maxAge,
		HttpOnly: true, SameSite: http.SameSiteStrictMode,
		Secure: op.request.TLS != nil || strings.HasPrefix(op.gateway.adminOrigin, "https://"),
	}
}

func login(op *operation) (reply, error) {
	if !op.validAdminOrigin() {
		return reply{}, errForbidden
	}
	var body struct {
		Token string `json:"admin_token"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if !op.gateway.adminBearer || subtle.ConstantTimeCompare(tokenHash(body.Token), op.gateway.adminHash[:]) != 1 {
		return reply{}, errUnauthenticated
	}
	token, err := randomID("gw_session_")
	if err != nil {
		return reply{}, err
	}
	const duration = 8 * 60 * 60
	if _, err := op.exec(`DELETE FROM gateway_sessions WHERE expires_at <= $1`, op.now); err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`INSERT INTO gateway_sessions (token_hash,bootstrap_hash,expires_at)
		VALUES ($1,$2,$3)`, tokenHash(token), op.gateway.adminHash[:], op.now.Add(duration*time.Second)); err != nil {
		return reply{}, err
	}
	return reply{status: 200, body: map[string]Role{"role": RolePlatformAdmin}, cookie: op.cookie(token, duration)}, nil
}

func session(op *operation) (reply, error) {
	return respond(200, map[string]Role{"role": op.actor.Role}), nil
}

func logout(op *operation) (reply, error) {
	if op.actor.sessionHash != nil {
		if _, err := op.exec(`DELETE FROM gateway_sessions WHERE token_hash = $1`, op.actor.sessionHash); err != nil {
			return reply{}, err
		}
	}
	return reply{status: 204, cookie: op.cookie("", -1)}, nil
}
