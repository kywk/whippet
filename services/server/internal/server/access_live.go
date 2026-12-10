package server

import (
	"context"
	"net/http"
	"time"
)

func (a *API) liveWorkspaceAPI(resource workspaceResource, operation workspaceAccess, next http.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, release := a.registerViewer(w, r, resource, operation)
		if release == nil {
			return
		}
		defer release()
		next.ServeHTTP(w, r.WithContext(ctx))
	}
}

func (a *API) registerViewer(w http.ResponseWriter, r *http.Request, resource workspaceResource, operation workspaceAccess) (context.Context, func()) {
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
	if actor.bootstrap && resource == workspaceByBrowserLease {
		a.fail(w, errForbidden)
		return nil, nil
	}
	grant, err := a.scopeWorkspace(r.WithContext(ctx), actor, resource, operation)
	if err != nil {
		a.fail(w, err)
		return nil, nil
	}
	if actor.bootstrap {
		return r.Context(), func() {}
	}
	cookie, _ := adminCookie(r)
	return a.adminSessions.TrackViewerLocked(r.Context(), session, cookie, grant.identity())
}
