package access

import (
	"context"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
)

type viewerGrant struct {
	userID, cookie string
	core.WorkspaceGrant
	cancel context.CancelFunc
}

// LockViewers serializes live viewer registration with edits that can revoke access.
// The returned function releases the lock.
func (s *Sessions) LockViewers() func() {
	s.viewerMu.Lock()
	return s.viewerMu.Unlock
}

func (s *Sessions) TrackViewerLocked(ctx context.Context, session Session, cookie string, grant core.WorkspaceGrant) (context.Context, func()) {
	viewerCtx, cancel := context.WithDeadline(ctx, session.ExpiresAt)
	viewer := &viewerGrant{userID: session.UserID, cookie: cookie, WorkspaceGrant: grant, cancel: cancel}
	s.viewers[viewer] = struct{}{}
	return viewerCtx, func() {
		cancel()
		unlock := s.LockViewers()
		delete(s.viewers, viewer)
		unlock()
	}
}

func (s *Sessions) closeSessionViewersLocked(cookie string) {
	if cookie == "" {
		return
	}
	for viewer := range s.viewers {
		if viewer.cookie == cookie {
			viewer.cancel()
			delete(s.viewers, viewer)
		}
	}
}

func (s *Sessions) RecheckUserViewersLocked(user core.PlatformUser, permissionsFor func(context.Context, core.PlatformUser, string) (core.WorkspacePermissions, error)) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for viewer := range s.viewers {
		if viewer.userID != user.ID {
			continue
		}
		permissions, err := permissionsFor(ctx, user, viewer.WorkspaceID)
		if err != nil || !AllowsWorkspace(permissions, viewer.Operation) {
			viewer.cancel()
			delete(s.viewers, viewer)
		}
	}
}

type userReader interface {
	PlatformUser(context.Context, string) (core.PlatformUser, error)
}

func (s *Sessions) RecheckMemberViewersLocked(users userReader, member WorkspaceMember, workspaceID string) {
	var affected []*viewerGrant
	for viewer := range s.viewers {
		if viewer.userID == member.ID && viewer.WorkspaceID == workspaceID {
			affected = append(affected, viewer)
		}
	}
	if len(affected) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	user, err := users.PlatformUser(ctx, member.ID)
	permissions := PermissionsForWorkspace(user.Role, member.Role)
	for _, viewer := range affected {
		if err != nil || !AllowsWorkspace(permissions, viewer.Operation) {
			viewer.cancel()
			delete(s.viewers, viewer)
		}
	}
}
