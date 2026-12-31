package httpapi

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/notice"
)

const requestTimeout = 30 * time.Second

type siteAccess int

const (
	signedIn siteAccess = iota
	createWorkspaces
	manageDirectory
	manageSiteRoles
	manageSiteWorkspaces
	manageExecutionNodes
)

func allowsSite(p core.SitePermissions, operation siteAccess) bool {
	switch operation {
	case signedIn:
		return true
	case createWorkspaces:
		return p.CreateWorkspace
	case manageDirectory:
		return p.ManageUsers
	case manageSiteRoles:
		return p.ManageSiteRoles
	case manageSiteWorkspaces:
		return p.ManageSiteWorkspaces
	case manageExecutionNodes:
		return p.ManageExecutionNodes
	default:
		return false
	}
}

type workspaceResource string

const (
	workspaceByID           workspaceResource = "workspaces"
	workspaceByTest         workspaceResource = "tests"
	workspaceByPlan         workspaceResource = "plans"
	workspaceByRun          workspaceResource = "runs"
	workspaceByBrowserLease workspaceResource = "browser-lease"
)

type platformUserLookup interface {
	PlatformUser(context.Context, string) (core.PlatformUser, error)
}

type accessDirectory interface {
	platformUserLookup
	PlatformUsers(context.Context, string) ([]core.PlatformUser, error)
	SetSiteRole(context.Context, core.Actor, string, core.SiteRole) (core.PlatformUser, error)
	WorkspaceMembers(context.Context, string) ([]access.WorkspaceMember, error)
	SetWorkspaceMember(context.Context, core.Actor, string, string, access.MemberRole) (access.WorkspaceMember, error)
}

type workspaceAccessReader interface {
	MemberRole(context.Context, string, string) (access.MemberRole, error)
}

type workspaceScopeResolver interface {
	ResolveWorkspace(context.Context, string, string) (string, bool, error)
}

func adminCookie(r *http.Request) (string, bool) {
	cookies := r.CookiesNamed(access.AdminCookieName)
	if len(cookies) == 0 {
		return "", false
	}
	if len(cookies) != 1 || len(cookies[0].Value) > 128 {
		return "", true
	}
	return cookies[0].Value, true
}

func (a *API) adminHeaderValid(r *http.Request) bool {
	values := r.Header.Values("X-Whippet-Admin-Token")
	return a.adminToken != "" && len(values) == 1 &&
		subtle.ConstantTimeCompare([]byte(values[0]), []byte(a.adminToken)) == 1
}

func (a *API) platformOriginAllowed(r *http.Request, required bool) bool {
	origins := r.Header.Values("Origin")
	if len(origins) == 0 {
		return !required
	}
	origin := a.publicOrigin
	if origin == "" {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		origin = scheme + "://" + r.Host
	}
	return len(origins) == 1 && origins[0] == origin
}

func browserWrite(method string) bool {
	return method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions
}

func (a *API) authenticatePlatform(w http.ResponseWriter, r *http.Request, viewer bool) (core.Actor, access.Session, bool) {
	w.Header().Set("Cache-Control", "no-store")
	if len(r.Header.Values("Authorization")) != 0 {
		writeNotice(w, http.StatusForbidden, "forbidden", notice.PlatformSignInOnly.Text())
		return core.Actor{}, access.Session{}, false
	}
	cookie, presented := adminCookie(r)
	bootstrap := !presented && a.adminHeaderValid(r)
	session, valid := a.adminSessions.Lookup(cookie, time.Now())
	if !valid && !bootstrap {
		writeNotice(w, http.StatusUnauthorized, "unauthorized", notice.SignInRequired.Text())
		return core.Actor{}, access.Session{}, false
	}
	if !a.platformOriginAllowed(r, viewer || !bootstrap && browserWrite(r.Method)) {
		writeError(w, http.StatusForbidden, "forbidden", "origin not allowed")
		return core.Actor{}, access.Session{}, false
	}
	if bootstrap {
		user := access.PresentUser(access.DevelopmentAdmin, "Super Admin", core.SuperAdmin)
		return core.Actor{User: user, Bootstrap: true}, access.Session{}, true
	}
	users := a.services.Users
	if users == nil {
		writeNotice(w, http.StatusServiceUnavailable, "users_unavailable", notice.UsersUnavailable.Text())
		return core.Actor{}, access.Session{}, false
	}
	user, err := users.PlatformUser(r.Context(), session.UserID)
	if err != nil {
		if errors.Is(err, core.ErrNotFound) {
			writeNotice(w, http.StatusUnauthorized, "unauthorized", notice.SignInRequired.Text())
		} else {
			a.fail(w, err)
		}
		return core.Actor{}, access.Session{}, false
	}
	return core.Actor{User: user}, session, true
}

func (a *API) siteAPI(operation siteAccess, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, _, ok := a.authenticatePlatform(w, r, false)
		if !ok {
			return
		}
		if !allowsSite(actor.User.Permissions, operation) {
			a.failManagement(w, r, actor, core.ErrForbidden)
			return
		}
		ctx := core.WithActor(r.Context(), actor)
		next(w, r.WithContext(ctx))
	}
}

func (a *API) scopeWorkspace(r *http.Request, actor core.Actor, resource workspaceResource, operation core.WorkspaceAccess) (core.WorkspaceGrant, error) {
	ctx := r.Context()
	id := r.PathValue("id")
	if resource == workspaceByBrowserLease {
		id = r.PathValue("sessionId")
	}
	if !core.ValidID(id) {
		return core.WorkspaceGrant{}, core.ErrInvalid
	}
	workspaceID, isSettingsRun, err := a.workspaceOwner(r, resource, id)
	if err != nil {
		return core.WorkspaceGrant{}, err
	}
	if isSettingsRun {
		operation = core.ManageSettings
	}
	if expected := r.URL.Query().Get("workspaceId"); expected != "" && expected != workspaceID {
		return core.WorkspaceGrant{}, core.ErrNotFound
	}
	permissions, err := a.workspacePermissions(ctx, actor.User, workspaceID)
	if err != nil {
		return core.WorkspaceGrant{}, err
	}
	if !permissions.ManageTests {
		return core.WorkspaceGrant{}, core.ErrNotFound
	}
	if !access.AllowsWorkspace(permissions, operation) {
		return core.WorkspaceGrant{}, core.ErrForbidden
	}
	return core.WorkspaceGrant{WorkspaceID: workspaceID, Operation: operation, Permissions: permissions}, nil
}

func (a *API) workspaceOwner(r *http.Request, resource workspaceResource, id string) (string, bool, error) {
	if resource == workspaceByBrowserLease {
		if browsers := a.services.BrowserLiveTargets; browsers != nil {
			target, err := browsers.BrowserSessionLiveTarget(r.Context(), id, r.PathValue("leaseId"))
			return target.WorkspaceID, false, err
		}
	}
	if owner := a.services.WorkspaceScope; owner != nil {
		return owner.ResolveWorkspace(r.Context(), string(resource), id)
	}
	if owner := a.services.ResourceOwners; owner != nil {
		workspaceID, err := owner.ResourceWorkspace(r.Context(), string(resource), id)
		return workspaceID, false, err
	}
	if resource == workspaceByID {
		return id, false, nil
	}
	return "", false, nil
}

func (a *API) workspacePermissions(ctx context.Context, user core.PlatformUser, workspaceID string) (core.WorkspacePermissions, error) {
	if access.IsSiteAdmin(user.Role) {
		return access.PermissionsForWorkspace(user.Role, access.NoMemberRole), nil
	}
	roles := a.services.WorkspaceRoles
	if roles == nil {
		return core.WorkspacePermissions{}, core.ErrForbidden
	}
	member, err := roles.MemberRole(ctx, workspaceID, user.ID)
	return access.PermissionsForWorkspace(user.Role, member), err
}

func (a *API) workspaceAPI(resource workspaceResource, operation core.WorkspaceAccess, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, _, ok := a.authenticatePlatform(w, r, false)
		if !ok {
			return
		}
		if operation == core.ManageAgentTokens && actor.User.Role != core.SuperAdmin {
			a.failManagement(w, r, actor, core.ErrForbidden)
			return
		}
		grant, err := a.scopeWorkspace(r, actor, resource, operation)
		if err != nil {
			a.failManagement(w, r, actor, err)
			return
		}
		ctx := core.WithActor(r.Context(), actor)
		ctx = core.WithWorkspaceGrant(ctx, grant)
		next(w, r.WithContext(ctx))
		if a.engine != nil && resource == workspaceByID && operation == core.ManageSettings && browserWrite(r.Method) &&
			(r.Method == http.MethodPatch || r.PathValue("roleId") != "" || r.PathValue("proposalId") != "") {
			a.engine.RefreshLive(ctx)
		}
	}
}

func (a *API) mcpFeature(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.adminToken == "" {
			writeError(w, http.StatusServiceUnavailable, "disabled", "MCP is disabled")
			return
		}
		next(w, r)
	}
}

func decodeAccessBody(w http.ResponseWriter, r *http.Request, dst any, allowEmpty bool) error {
	return decodeManagementBody(w, r, dst, 4096, allowEmpty)
}

func decodeManagementBody(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64, allowEmpty bool) error {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBytes))
	if err != nil {
		return core.ErrInvalid
	}
	if allowEmpty && len(raw) == 0 {
		return io.EOF
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' || !utf8.Valid(raw) || core.StrictJSONNoDuplicates(raw) != nil {
		return core.ErrInvalid
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(dst) != nil || decoder.Decode(new(any)) != io.EOF {
		return core.ErrInvalid
	}
	return nil
}

func (a *API) devLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !a.platformOriginAllowed(r, false) || len(r.Header.Values("Authorization")) != 0 {
		a.fail(w, core.ErrForbidden)
		return
	}
	if a.adminToken != "" && !a.adminHeaderValid(r) {
		writeNotice(w, http.StatusUnauthorized, "unauthorized", notice.AdminKeyRequired.Text())
		return
	}
	var body struct {
		UserID string `json:"userId"`
	}
	switch err := decodeAccessBody(w, r, &body, true); err {
	case io.EOF:
		body.UserID = access.DevelopmentAdmin
	case nil:
		if body.UserID == "" {
			a.fail(w, core.ErrInvalid)
			return
		}
	default:
		a.fail(w, err)
		return
	}
	users := a.services.Users
	if users == nil {
		writeNotice(w, http.StatusServiceUnavailable, "users_unavailable", notice.UsersUnavailable.Text())
		return
	}
	user, err := users.PlatformUser(r.Context(), body.UserID)
	if err != nil {
		a.fail(w, err)
		return
	}
	cookie, _ := adminCookie(r)
	value, ok := a.adminSessions.Issue(user.ID, cookie)
	if !ok {
		writeNotice(w, http.StatusServiceUnavailable, "session_capacity", notice.SessionCapacity.Text())
		return
	}
	a.setAdminCookie(w, r, value, int(access.AdminSessionLifetime.Seconds()))
	writeJSON(w, http.StatusOK, map[string]any{"user": user})
}

func (a *API) setAdminCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: access.AdminCookieName, Value: value, Path: "/api", MaxAge: maxAge,
		HttpOnly: true, Secure: r.TLS != nil || strings.HasPrefix(a.publicOrigin, "https://"), SameSite: http.SameSiteStrictMode})
}

func (a *API) devLogout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !a.platformOriginAllowed(r, true) || len(r.Header.Values("Authorization")) != 0 {
		a.fail(w, core.ErrForbidden)
		return
	}
	cookie, _ := adminCookie(r)
	a.adminSessions.Revoke(cookie)
	a.setAdminCookie(w, r, "", -1)
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) me(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"user": core.ActorFromContext(r.Context()).User})
}

func (a *API) users(w http.ResponseWriter, r *http.Request) {
	directory := a.services.Directory
	if directory == nil {
		a.fail(w, core.ErrConflict)
		return
	}
	search := strings.TrimSpace(r.URL.Query().Get("q"))
	if !core.ValidMetadataText(search, 100) {
		a.fail(w, core.ErrInvalid)
		return
	}
	users, err := directory.PlatformUsers(r.Context(), search)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": users})
}

func (a *API) updateUserRole(w http.ResponseWriter, r *http.Request) {
	directory := a.services.Directory
	if directory == nil {
		a.fail(w, core.ErrConflict)
		return
	}
	var body struct {
		Role core.SiteRole `json:"role"`
	}
	actor := core.ActorFromContext(r.Context())
	if err := decodeAccessBody(w, r, &body, false); err != nil {
		a.failManagement(w, r, actor, err)
		return
	}
	ctx, id := r.Context(), r.PathValue("userId")
	unlock := a.adminSessions.LockViewers()
	user, err := directory.SetSiteRole(ctx, actor, id, body.Role)
	if err == nil {
		a.adminSessions.RecheckUserViewersLocked(user, a.workspacePermissions)
	}
	unlock()
	if err != nil {
		a.failManagement(w, r, actor, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": user})
}

func (a *API) workspaceMembers(w http.ResponseWriter, r *http.Request) {
	directory := a.services.Directory
	if directory == nil {
		a.fail(w, core.ErrConflict)
		return
	}
	members, err := directory.WorkspaceMembers(r.Context(), core.WorkspaceGrantFromContext(r.Context()).WorkspaceID)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": members})
}

func (a *API) updateWorkspaceMember(w http.ResponseWriter, r *http.Request) {
	directory := a.services.Directory
	if directory == nil {
		a.fail(w, core.ErrConflict)
		return
	}
	var body struct {
		Role access.MemberRole `json:"role"`
	}
	actor := core.ActorFromContext(r.Context())
	if err := decodeAccessBody(w, r, &body, false); err != nil {
		a.failManagement(w, r, actor, err)
		return
	}
	ctx := r.Context()
	id := core.WorkspaceGrantFromContext(ctx).WorkspaceID
	unlock := a.adminSessions.LockViewers()
	member, err := directory.SetWorkspaceMember(ctx, actor, id, r.PathValue("userId"), body.Role)
	if err == nil {
		a.adminSessions.RecheckMemberViewersLocked(directory, member, id)
	}
	unlock()
	if err != nil {
		a.failManagement(w, r, actor, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"member": member})
}
