package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"strings"
	"time"
)

type teamSupervisor struct {
	ID            string
	Name          string
	ModelSource   string
	Provider      string
	Model         string
	ConfigVersion int
	KeyVersion    int
	KeyConfigured bool
	RevokedAt     *time.Time
}

const teamSupervisorColumns = `s.id,s.name,s.model_source,s.provider,s.model,s.config_version,
 s.key_version,s.key_ciphertext IS NOT NULL,s.revoked_at`

func (s *teamSupervisor) scanFields() []any {
	return []any{&s.ID, &s.Name, &s.ModelSource, &s.Provider, &s.Model, &s.ConfigVersion, &s.KeyVersion, &s.KeyConfigured, &s.RevokedAt}
}

func readTeamSupervisor(ctx context.Context, q queryDB, id, lock string) (teamSupervisor, error) {
	var supervisor teamSupervisor
	err := q.QueryRowContext(ctx, `SELECT `+teamSupervisorColumns+` FROM team_supervisors s WHERE s.id=$1`+lock,
		id).Scan(supervisor.scanFields()...)
	return supervisor, dbError(err)
}

func (p *Postgres) createTeamSupervisor(ctx context.Context, actor platformActor, name, modelSource string) (teamSupervisor, error) {
	name = strings.TrimSpace(name)
	if !configName(name) || (modelSource != siteAIManaged && modelSource != siteAISelfManaged) {
		return teamSupervisor{}, ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return teamSupervisor{}, err
	}
	defer tx.Rollback()
	if err = lockSiteAISuperAdmin(ctx, tx, actor); err != nil {
		return teamSupervisor{}, err
	}
	var supervisor teamSupervisor
	err = tx.QueryRowContext(ctx, `INSERT INTO team_supervisors AS s (id,name,model_source) VALUES($1,$2,$3)
 RETURNING `+teamSupervisorColumns, NewID(), name, modelSource).Scan(supervisor.scanFields()...)
	if err != nil {
		return teamSupervisor{}, err
	}
	if err = recordSiteAIAction(ctx, tx, actor, "create_supervisor", "supervisor", supervisor.ID, nil, nil); err != nil {
		return teamSupervisor{}, err
	}
	return supervisor, tx.Commit()
}

// A supervisor credential authorizes one Workspace. Its identity stays stable
// across reissue, while the credential ID fences calls authorized before rotation.
type teamSupervisorPrincipal struct {
	SupervisorID string
	WorkspaceID  string
	CredentialID string
}

func (p *Postgres) issueTeamSupervisorAccess(ctx context.Context, actor platformActor, id, workspace string) (string, error) {
	if !ValidID(id) || !ValidID(workspace) {
		return "", ErrInvalid
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	secret := base64.RawURLEncoding.EncodeToString(raw[:])
	digest := sha256.Sum256([]byte(secret))
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if err = lockSiteAISuperAdmin(ctx, tx, actor); err != nil {
		return "", err
	}
	if err = requireActiveWorkspace(ctx, tx, workspace); err != nil {
		return "", err
	}
	supervisor, err := readTeamSupervisor(ctx, tx, id, " FOR UPDATE")
	if err != nil {
		return "", err
	}
	if supervisor.RevokedAt != nil {
		return "", ErrNotFound
	}
	credentialID := NewID()
	if _, err = tx.ExecContext(ctx, `INSERT INTO team_supervisor_workspaces(supervisor_id,workspace_id,credential_id,credential_hash)
 VALUES($1,$2,$3,$4) ON CONFLICT(workspace_id,supervisor_id)
 DO UPDATE SET credential_id=EXCLUDED.credential_id,credential_hash=EXCLUDED.credential_hash`,
		id, workspace, credentialID, digest[:]); err != nil {
		return "", err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM team_supervisor_registrations WHERE workspace_id=$1 AND supervisor_id=$2`, workspace, id); err != nil {
		return "", err
	}
	if err = recordSiteAIAction(ctx, tx, actor, "issue_supervisor_access", "supervisor", id, &workspace, &credentialID); err != nil {
		return "", err
	}
	if err = tx.Commit(); err != nil {
		return "", err
	}
	return secret, nil
}

func (p *Postgres) revokeTeamSupervisorAccess(ctx context.Context, actor platformActor, id, workspace string) error {
	if !ValidID(id) || !ValidID(workspace) {
		return ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = lockSiteAISuperAdmin(ctx, tx, actor); err != nil {
		return err
	}
	if _, err = lockWorkspaceWorkStatus(ctx, tx, workspace); err != nil {
		return err
	}
	if _, err = readTeamSupervisor(ctx, tx, id, " FOR UPDATE"); err != nil {
		return err
	}
	var credentialID string
	err = tx.QueryRowContext(ctx, `DELETE FROM team_supervisor_workspaces WHERE workspace_id=$1 AND supervisor_id=$2 RETURNING credential_id`,
		workspace, id).Scan(&credentialID)
	if err != nil {
		return dbError(err)
	}
	if err = recordSiteAIAction(ctx, tx, actor, "revoke_supervisor_access", "supervisor", id, &workspace, &credentialID); err != nil {
		return err
	}
	return tx.Commit()
}

func (p *Postgres) revokeTeamSupervisor(ctx context.Context, actor platformActor, id string) error {
	if !ValidID(id) {
		return ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = lockSiteAISuperAdmin(ctx, tx, actor); err != nil {
		return err
	}
	supervisor, err := readTeamSupervisor(ctx, tx, id, " FOR UPDATE")
	if err != nil {
		return err
	}
	if supervisor.RevokedAt != nil {
		return tx.Commit()
	}
	if _, err = tx.ExecContext(ctx, `UPDATE team_supervisors SET revoked_at=now(),config_version=config_version+1,
 key_version=key_version+(key_ciphertext IS NOT NULL)::integer,key_nonce=NULL,key_ciphertext=NULL WHERE id=$1`, id); err != nil {
		return err
	}
	if err = recordSiteAIAction(ctx, tx, actor, "revoke_supervisor", "supervisor", id, nil, nil); err != nil {
		return err
	}
	return tx.Commit()
}

func (p *Postgres) authorizeTeamSupervisor(ctx context.Context, secret string) (teamSupervisorPrincipal, error) {
	if len(secret) != base64.RawURLEncoding.EncodedLen(32) {
		return teamSupervisorPrincipal{}, ErrNotFound
	}
	digest := sha256.Sum256([]byte(secret))
	var principal teamSupervisorPrincipal
	err := p.DB.QueryRowContext(ctx, `SELECT g.supervisor_id,g.workspace_id,g.credential_id
 FROM team_supervisor_workspaces g JOIN team_supervisors s ON s.id=g.supervisor_id JOIN workspaces w ON w.id=g.workspace_id
 WHERE g.credential_hash=$1 AND s.revoked_at IS NULL AND w.archive_status='active'`, digest[:]).
		Scan(&principal.SupervisorID, &principal.WorkspaceID, &principal.CredentialID)
	return principal, dbError(err)
}

func lockTeamSupervisorAccess(ctx context.Context, tx *sql.Tx, principal teamSupervisorPrincipal) (teamSupervisor, error) {
	if !ValidID(principal.SupervisorID) || !ValidID(principal.WorkspaceID) || !ValidID(principal.CredentialID) {
		return teamSupervisor{}, ErrNotFound
	}
	if err := requireActiveWorkspace(ctx, tx, principal.WorkspaceID); err != nil {
		return teamSupervisor{}, err
	}
	var supervisor teamSupervisor
	err := tx.QueryRowContext(ctx, `SELECT `+teamSupervisorColumns+`
 FROM team_supervisors s JOIN team_supervisor_workspaces g ON g.supervisor_id=s.id
 WHERE s.id=$1 AND g.workspace_id=$2 AND g.credential_id=$3 AND s.revoked_at IS NULL FOR SHARE OF s,g`,
		principal.SupervisorID, principal.WorkspaceID, principal.CredentialID).Scan(supervisor.scanFields()...)
	return supervisor, dbError(err)
}
