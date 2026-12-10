package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"strings"
)

type teamSupervisorPrincipal struct {
	SupervisorID string
	WorkspaceID  string
	CredentialID string
}

type teamSupervisorAccess struct {
	TokenID string `json:"tokenId"`
	Token   string `json:"token"`
	URL     string `json:"url"`
}

func (p *Postgres) issueTeamSupervisorAccess(ctx context.Context, actor platformActor, id, workspace, requestID string, expected *string) (teamSupervisorAccess, error) {
	if !ValidID(id) || !ValidID(workspace) || !ValidID(requestID) || (expected != nil && !ValidID(*expected)) {
		return teamSupervisorAccess{}, ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return teamSupervisorAccess{}, err
	}
	defer tx.Rollback()
	if err = lockManagementSuperAdmin(ctx, tx, actor); err != nil {
		return teamSupervisorAccess{}, err
	}
	if err = requireActiveWorkspace(ctx, tx, workspace); err != nil {
		return teamSupervisorAccess{}, err
	}
	supervisor, err := readTeamSupervisor(ctx, tx, id, true)
	if err != nil {
		return teamSupervisorAccess{}, err
	}
	var current *string
	err = tx.QueryRowContext(ctx, `SELECT CASE WHEN credential_hash IS NOT NULL THEN credential_id END FROM team_supervisor_workspaces
 WHERE supervisor_id=$1 AND workspace_id=$2 AND granted`, id, workspace).Scan(&current)
	if err != nil {
		return teamSupervisorAccess{}, dbError(err)
	}
	if !supervisor.Enabled {
		return teamSupervisorAccess{}, errManagementAction
	}
	expectedID := strings.ToLower(stringValue(expected))
	receipt := adminTeamRequest(actor, workspace, "issue_access", requestID)
	tokenID, fingerprint, err := receipt.lookup(ctx, tx, []string{id, expectedID})
	if err != nil {
		return teamSupervisorAccess{}, err
	}
	if tokenID != "" {
		return teamSupervisorAccess{TokenID: tokenID}, tx.Commit()
	}
	if stringValue(current) != expectedID {
		return teamSupervisorAccess{}, errManagementStale
	}
	var raw [32]byte
	if _, err = rand.Read(raw[:]); err != nil {
		return teamSupervisorAccess{}, err
	}
	tokenID = NewID()
	secret := base64.RawURLEncoding.EncodeToString(raw[:])
	clear(raw[:])
	digest := sha256.Sum256([]byte(secret))
	_, err = tx.ExecContext(ctx, `UPDATE team_supervisor_workspaces SET credential_id=$3,credential_hash=$4 WHERE supervisor_id=$1 AND workspace_id=$2`,
		id, workspace, tokenID, digest[:])
	if err != nil {
		return teamSupervisorAccess{}, err
	}
	if err = cancelTeamProbes(ctx, tx, "token_revoked", `supervisor_id=$2 AND workspace_id=$3`, id, workspace); err != nil {
		return teamSupervisorAccess{}, err
	}
	if err = receipt.save(ctx, tx, fingerprint, tokenID); err != nil {
		return teamSupervisorAccess{}, err
	}
	if err = recordManagementAction(ctx, tx, actor, "issue_access", "supervisor", id, &workspace, &requestID); err != nil {
		return teamSupervisorAccess{}, err
	}
	if err = tx.Commit(); err != nil {
		return teamSupervisorAccess{}, err
	}
	return teamSupervisorAccess{TokenID: tokenID, Token: secret}, nil
}

func (p *Postgres) revokeTeamSupervisorAccess(ctx context.Context, actor platformActor, id, workspace, expected string) error {
	if !ValidID(id) || !ValidID(workspace) || !ValidID(expected) {
		return ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = lockManagementSuperAdmin(ctx, tx, actor); err != nil {
		return err
	}
	if _, err = lockWorkspaceWorkStatus(ctx, tx, workspace); err != nil {
		return err
	}
	if _, err = readTeamSupervisor(ctx, tx, id, true); err != nil {
		return err
	}
	var current *string
	var active bool
	err = tx.QueryRowContext(ctx, `SELECT credential_id,credential_hash IS NOT NULL FROM team_supervisor_workspaces
 WHERE supervisor_id=$1 AND workspace_id=$2`, id, workspace).Scan(&current, &active)
	if err != nil {
		return dbError(err)
	}
	if stringValue(current) != strings.ToLower(expected) {
		return errManagementStale
	}
	if !active {
		return tx.Commit()
	}
	if _, err = tx.ExecContext(ctx, `UPDATE team_supervisor_workspaces SET credential_hash=NULL WHERE supervisor_id=$1 AND workspace_id=$2`, id, workspace); err != nil {
		return err
	}
	if err = cancelTeamProbes(ctx, tx, "token_revoked", `supervisor_id=$2 AND workspace_id=$3`, id, workspace); err != nil {
		return err
	}
	if err = recordManagementAction(ctx, tx, actor, "revoke_access", "supervisor", id, &workspace, nil); err != nil {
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
 FROM team_supervisor_workspaces g JOIN team_supervisors s ON s.id=g.supervisor_id
 WHERE g.credential_hash=$1 AND g.granted AND s.enabled`, digest[:]).
		Scan(&principal.SupervisorID, &principal.WorkspaceID, &principal.CredentialID)
	return principal, dbError(err)
}

func lockTeamSupervisorAccess(ctx context.Context, tx *sql.Tx, principal teamSupervisorPrincipal, requireActive bool) (teamSupervisor, error) {
	if !ValidID(principal.SupervisorID) || !ValidID(principal.WorkspaceID) || !ValidID(principal.CredentialID) {
		return teamSupervisor{}, ErrNotFound
	}
	status, err := lockWorkspaceWorkStatus(ctx, tx, principal.WorkspaceID)
	if err != nil {
		return teamSupervisor{}, err
	}
	var lockedID string
	err = tx.QueryRowContext(ctx, `SELECT id FROM team_supervisors WHERE id=$1 AND enabled FOR SHARE`, principal.SupervisorID).Scan(&lockedID)
	if err != nil {
		return teamSupervisor{}, dbError(err)
	}
	var activeID string
	err = tx.QueryRowContext(ctx, `SELECT credential_id FROM team_supervisor_workspaces
 WHERE supervisor_id=$1 AND workspace_id=$2 AND credential_id=$3 AND credential_hash IS NOT NULL AND granted`,
		principal.SupervisorID, principal.WorkspaceID, principal.CredentialID).Scan(&activeID)
	if err != nil {
		return teamSupervisor{}, dbError(err)
	}
	if requireActive {
		if err = status.workError(); err != nil {
			return teamSupervisor{}, err
		}
	}
	return readTeamSupervisor(ctx, tx, principal.SupervisorID, false)
}

func auditTeamSupervisor(ctx context.Context, q managementExecer, principal teamSupervisorPrincipal, action, outcome string, request, code *string) error {
	return recordManagementAudit(ctx, q, "supervisor", principal.SupervisorID, action, "supervisor", principal.SupervisorID, &principal.WorkspaceID, request, outcome, code)
}
