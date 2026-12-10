package access

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"strings"
	"unicode/utf8"

	"github.com/whippet/whippet/services/server/internal/access/audit"
	"github.com/whippet/whippet/services/server/internal/core"
)

func validAgentTokenName(name string) bool {
	return name != "" && utf8.ValidString(name) && !strings.ContainsRune(name, 0) && utf8.RuneCountInString(name) <= 100
}

func (s *Service) authorizeAgentTokenManager(ctx context.Context, tx *sql.Tx) error {
	actor := core.ActorFromContext(ctx)
	if actor.User.ID == "" {
		return nil
	}
	role, err := s.store.LockActorSiteRole(ctx, tx, actor)
	if err != nil {
		return err
	}
	if role != core.SuperAdmin {
		return core.ErrForbidden
	}
	return nil
}

func (s *Service) CreateAgentToken(ctx context.Context, workspace, name string) (core.AgentToken, string, error) {
	name = strings.TrimSpace(name)
	if !core.ValidID(workspace) || !validAgentTokenName(name) {
		return core.AgentToken{}, "", core.ErrInvalid
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return core.AgentToken{}, "", err
	}
	secret := base64.RawURLEncoding.EncodeToString(raw[:])
	digest := sha256.Sum256([]byte(secret))
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return core.AgentToken{}, "", err
	}
	defer tx.Rollback()
	if err := s.authorizeAgentTokenManager(ctx, tx); err != nil {
		return core.AgentToken{}, "", err
	}
	if err := s.workspaces.RequireActiveWorkspace(ctx, tx, workspace); err != nil {
		return core.AgentToken{}, "", err
	}
	item, err := s.store.createAgentToken(ctx, tx, workspace, name, digest[:])
	if err != nil {
		return core.AgentToken{}, "", err
	}
	if err := s.audit.Append(ctx, tx, audit.ForActor(core.ActorFromContext(ctx), "create_agent_token", "agent_token", item.ID, &workspace), "succeeded", nil); err != nil {
		return core.AgentToken{}, "", err
	}
	if err := tx.Commit(); err != nil {
		return core.AgentToken{}, "", err
	}
	return item, secret, nil
}

func (s *Service) RevokeAgentToken(ctx context.Context, workspace, id string) error {
	if !core.ValidID(workspace) || !core.ValidID(id) {
		return core.ErrInvalid
	}
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := s.authorizeAgentTokenManager(ctx, tx); err != nil {
		return err
	}
	if err := s.workspaces.LockWorkspaceForTokenRevocation(ctx, tx, workspace); err != nil {
		return err
	}
	revoked, err := s.store.lockTokenRevocation(ctx, tx, workspace, id)
	if err != nil {
		return err
	}
	if !revoked {
		if err := s.store.revokeToken(ctx, tx, id); err != nil {
			return err
		}
		if err := s.revocations.RevokeTokenBrowserLeases(ctx, tx, id, workspace); err != nil {
			return err
		}
		if err := s.revocations.RevokeExternalClaims(ctx, tx, id); err != nil {
			return err
		}
		if err := s.audit.Append(ctx, tx, audit.ForActor(core.ActorFromContext(ctx), "revoke_agent_token", "agent_token", id, &workspace), "succeeded", nil); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Service) AuthorizeAgentToken(ctx context.Context, secret string) (core.AgentToken, error) {
	if len(secret) != 43 {
		return core.AgentToken{}, core.ErrNotFound
	}
	digest := sha256.Sum256([]byte(secret))
	item, err := s.store.touchToken(ctx, digest[:])
	if err != nil {
		return core.AgentToken{}, core.ErrNotFound
	}
	return item, nil
}

func (s *Service) AgentTokens(ctx context.Context, workspace string) ([]core.AgentToken, error) {
	return s.store.listAgentTokens(ctx, workspace)
}
