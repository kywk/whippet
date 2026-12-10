package server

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

type workspaceGrant struct {
	workspaceID string
	operation   workspaceAccess
	permissions workspacePermissions
}

type platformUserLookup interface {
	PlatformUser(context.Context, string) (platformUser, error)
}

type accessDirectory interface {
	platformUserLookup
	PlatformUsers(context.Context, string) ([]platformUser, error)
	SetSiteRole(context.Context, core.Actor, string, siteRole) (platformUser, error)
	WorkspaceMembers(context.Context, string) ([]workspaceMember, error)
	SetWorkspaceMember(context.Context, core.Actor, string, string, memberRole) (workspaceMember, error)
}

type workspaceAccessReader interface {
	MemberRole(context.Context, string, string) (memberRole, error)
}

type workspaceScopeResolver interface {
	ResolveWorkspace(context.Context, string, string) (string, bool, error)
}

const adminCookieName = access.AdminCookieName

func adminCookie(r *http.Request) (string, bool) {
	cookies := r.CookiesNamed(adminCookieName)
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

func (a *API) authenticatePlatform(w http.ResponseWriter, r *http.Request, viewer bool) (platformActor, access.Session, bool) {
	w.Header().Set("Cache-Control", "no-store")
	if len(r.Header.Values("Authorization")) != 0 {
		writeError(w, http.StatusForbidden, "forbidden", "此 API 使用平台登入身分。")
		return platformActor{}, access.Session{}, false
	}
	cookie, presented := adminCookie(r)
	bootstrap := !presented && a.adminHeaderValid(r)
	session, valid := a.adminSessions.Lookup(cookie, time.Now())
	if !valid && !bootstrap {
		writeError(w, http.StatusUnauthorized, "unauthorized", "請先登入 Whippet。")
		return platformActor{}, access.Session{}, false
	}
	if !a.platformOriginAllowed(r, viewer || !bootstrap && browserWrite(r.Method)) {
		writeError(w, http.StatusForbidden, "forbidden", "origin not allowed")
		return platformActor{}, access.Session{}, false
	}
	if bootstrap {
		user := presentUser(developmentAdmin, "Super Admin", superAdmin)
		return platformActor{user: user, bootstrap: true}, access.Session{}, true
	}
	users, ok := a.store.(platformUserLookup)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "users_unavailable", "使用者資料暫時無法使用。")
		return platformActor{}, access.Session{}, false
	}
	user, err := users.PlatformUser(r.Context(), session.UserID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusUnauthorized, "unauthorized", "請先登入 Whippet。")
		} else {
			a.fail(w, err)
		}
		return platformActor{}, access.Session{}, false
	}
	return platformActor{user: user}, session, true
}

func (a *API) siteAPI(operation siteAccess, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, _, ok := a.authenticatePlatform(w, r, false)
		if !ok {
			return
		}
		if !allowsSite(actor.user.Permissions, operation) {
			a.failManagement(w, r, actor, errForbidden)
			return
		}
		ctx := withActor(r.Context(), actor)
		next(w, r.WithContext(ctx))
	}
}

func (a *API) scopeWorkspace(r *http.Request, actor platformActor, resource workspaceResource, operation workspaceAccess) (workspaceGrant, error) {
	ctx := r.Context()
	id := r.PathValue("id")
	if resource == workspaceByBrowserLease {
		id = r.PathValue("sessionId")
	}
	if !ValidID(id) {
		return workspaceGrant{}, ErrInvalid
	}
	workspaceID, isSettingsRun, err := a.workspaceOwner(r, resource, id)
	if err != nil {
		return workspaceGrant{}, err
	}
	if isSettingsRun {
		operation = manageSettings
	}
	if expected := r.URL.Query().Get("workspaceId"); expected != "" && expected != workspaceID {
		return workspaceGrant{}, ErrNotFound
	}
	permissions, err := a.workspacePermissions(ctx, actor.user, workspaceID)
	if err != nil {
		return workspaceGrant{}, err
	}
	if !permissions.ManageTests {
		return workspaceGrant{}, ErrNotFound
	}
	if !access.AllowsWorkspace(permissions, operation) {
		return workspaceGrant{}, errForbidden
	}
	return workspaceGrant{workspaceID, operation, permissions}, nil
}

func (a *API) workspaceOwner(r *http.Request, resource workspaceResource, id string) (string, bool, error) {
	if resource == workspaceByBrowserLease {
		if browsers, ok := a.store.(interface {
			BrowserSessionLiveTarget(context.Context, string, string) (BrowserSessionTarget, error)
		}); ok {
			target, err := browsers.BrowserSessionLiveTarget(r.Context(), id, r.PathValue("leaseId"))
			return target.WorkspaceID, false, err
		}
	}
	if owner, ok := a.store.(workspaceScopeResolver); ok {
		return owner.ResolveWorkspace(r.Context(), string(resource), id)
	}
	if owner, ok := a.store.(interface {
		ResourceWorkspace(context.Context, string, string) (string, error)
	}); ok {
		workspaceID, err := owner.ResourceWorkspace(r.Context(), string(resource), id)
		return workspaceID, false, err
	}
	if resource == workspaceByID {
		return id, false, nil
	}
	return "", false, nil
}

func (a *API) workspacePermissions(ctx context.Context, user platformUser, workspaceID string) (workspacePermissions, error) {
	if isSiteAdmin(user.Role) {
		return permissionsForWorkspace(user.Role, noMemberRole), nil
	}
	roles, ok := a.store.(workspaceAccessReader)
	if !ok {
		return workspacePermissions{}, errForbidden
	}
	member, err := roles.MemberRole(ctx, workspaceID, user.ID)
	return permissionsForWorkspace(user.Role, member), err
}

func (a *API) workspaceAPI(resource workspaceResource, operation workspaceAccess, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, _, ok := a.authenticatePlatform(w, r, false)
		if !ok {
			return
		}
		if operation == manageAgentTokens && actor.user.Role != superAdmin {
			a.failManagement(w, r, actor, errForbidden)
			return
		}
		grant, err := a.scopeWorkspace(r, actor, resource, operation)
		if err != nil {
			a.failManagement(w, r, actor, err)
			return
		}
		ctx := withActor(r.Context(), actor)
		ctx = withWorkspaceGrant(ctx, grant)
		next(w, r.WithContext(ctx))
		if a.engine != nil && resource == workspaceByID && operation == manageSettings && browserWrite(r.Method) &&
			(r.Method == http.MethodPatch || r.PathValue("roleId") != "" || r.PathValue("proposalId") != "") {
			a.engine.refreshLive(ctx)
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
		return ErrInvalid
	}
	if allowEmpty && len(raw) == 0 {
		return io.EOF
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' || !utf8.Valid(raw) || strictJSONNoDuplicates(raw) != nil {
		return ErrInvalid
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(dst) != nil || decoder.Decode(new(any)) != io.EOF {
		return ErrInvalid
	}
	return nil
}

func (a *API) devLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !a.platformOriginAllowed(r, false) || len(r.Header.Values("Authorization")) != 0 {
		a.fail(w, errForbidden)
		return
	}
	if a.adminToken != "" && !a.adminHeaderValid(r) {
		writeError(w, http.StatusUnauthorized, "unauthorized", "請輸入管理 key。")
		return
	}
	var body struct {
		UserID string `json:"userId"`
	}
	switch err := decodeAccessBody(w, r, &body, true); err {
	case io.EOF:
		body.UserID = developmentAdmin
	case nil:
		if body.UserID == "" {
			a.fail(w, ErrInvalid)
			return
		}
	default:
		a.fail(w, err)
		return
	}
	users, ok := a.store.(platformUserLookup)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "users_unavailable", "使用者資料暫時無法使用。")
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
		writeError(w, http.StatusServiceUnavailable, "session_capacity", "登入工作階段已滿，請稍後再試。")
		return
	}
	a.setAdminCookie(w, r, value, int(access.AdminSessionLifetime.Seconds()))
	writeJSON(w, http.StatusOK, map[string]any{"user": user})
}

func (a *API) setAdminCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: adminCookieName, Value: value, Path: "/api", MaxAge: maxAge,
		HttpOnly: true, Secure: r.TLS != nil || strings.HasPrefix(a.publicOrigin, "https://"), SameSite: http.SameSiteStrictMode})
}

func (a *API) devLogout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !a.platformOriginAllowed(r, true) || len(r.Header.Values("Authorization")) != 0 {
		a.fail(w, errForbidden)
		return
	}
	cookie, _ := adminCookie(r)
	a.adminSessions.Revoke(cookie)
	a.setAdminCookie(w, r, "", -1)
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) me(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"user": actorFromContext(r.Context()).user})
}

func (a *API) users(w http.ResponseWriter, r *http.Request) {
	directory, ok := a.store.(accessDirectory)
	if !ok {
		a.fail(w, ErrConflict)
		return
	}
	search := strings.TrimSpace(r.URL.Query().Get("q"))
	if !validMetadataText(search, 100) {
		a.fail(w, ErrInvalid)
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
	directory, ok := a.store.(accessDirectory)
	if !ok {
		a.fail(w, ErrConflict)
		return
	}
	var body struct {
		Role siteRole `json:"role"`
	}
	actor := actorFromContext(r.Context())
	if err := decodeAccessBody(w, r, &body, false); err != nil {
		a.failManagement(w, r, actor, err)
		return
	}
	ctx, id := r.Context(), r.PathValue("userId")
	unlock := a.adminSessions.LockViewers()
	user, err := directory.SetSiteRole(ctx, actor.identity(), id, body.Role)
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
	directory, ok := a.store.(accessDirectory)
	if !ok {
		a.fail(w, ErrConflict)
		return
	}
	members, err := directory.WorkspaceMembers(r.Context(), workspaceGrantFromContext(r.Context()).workspaceID)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": members})
}

func (a *API) updateWorkspaceMember(w http.ResponseWriter, r *http.Request) {
	directory, ok := a.store.(accessDirectory)
	if !ok {
		a.fail(w, ErrConflict)
		return
	}
	var body struct {
		Role memberRole `json:"role"`
	}
	actor := actorFromContext(r.Context())
	if err := decodeAccessBody(w, r, &body, false); err != nil {
		a.failManagement(w, r, actor, err)
		return
	}
	ctx := r.Context()
	id := workspaceGrantFromContext(ctx).workspaceID
	unlock := a.adminSessions.LockViewers()
	member, err := directory.SetWorkspaceMember(ctx, actor.identity(), id, r.PathValue("userId"), body.Role)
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
