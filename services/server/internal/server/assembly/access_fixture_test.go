package assembly

import (
	"context"

	"github.com/whippet/whippet/services/server/internal/core"
)

type platformActor struct {
	user      core.PlatformUser
	bootstrap bool
}

func (a platformActor) identity() core.Actor {
	return core.Actor{User: a.user, Bootstrap: a.bootstrap}
}

func withActor(ctx context.Context, actor platformActor) context.Context {
	return core.WithActor(ctx, actor.identity())
}
