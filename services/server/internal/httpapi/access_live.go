package httpapi

import (
	"context"
	"net/http"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
)

func (a *API) liveWorkspaceAPI(resource workspaceResource, operation core.WorkspaceAccess, next http.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, release := a.registerViewer(w, r, resource, operation)
		if release == nil {
			return
		}
		defer release()
		next.ServeHTTP(w, r.WithContext(ctx))
	}
}

func (a *API) registerViewer(w http.ResponseWriter, r *http.Request, resource workspaceResource, operation core.WorkspaceAccess) (context.Context, func()) {
	ctx, finishCheck := context.WithTimeout(r.Context(), 5*time.Second)
	defer finishCheck()

	// Role edits, session revocation, and registering a viewer are serialized.
	// A handshake rechecks current grants before it can see a frame.
	unlock := a.adminSessions.LockViewers()
	defer unlock()
	actor, session, ok := a.authenticatePlatform(w, r.WithContext(ctx), true)
	if !ok {
		return nil, nil
	}
	if actor.Bootstrap && resource == workspaceByBrowserLease {
		a.fail(w, core.ErrForbidden)
		return nil, nil
	}
	grant, err := a.scopeWorkspace(r.WithContext(ctx), actor, resource, operation)
	if err != nil {
		a.fail(w, err)
		return nil, nil
	}
	if actor.Bootstrap {
		return r.Context(), func() {}
	}
	cookie, _ := adminCookie(r)
	return a.adminSessions.TrackViewerLocked(r.Context(), session, cookie, grant)
}
