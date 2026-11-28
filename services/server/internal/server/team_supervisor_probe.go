package server

import (
	"context"
	"database/sql"
	"time"
)

type teamSupervisorProbe struct {
	ID            string
	ConfigVersion int
	ExpiresAt     time.Time
}

func (p *Postgres) beginTeamSupervisorProbe(ctx context.Context, session teamSupervisorSession, expectedVersion int) (teamSupervisorProbe, error) {
	if expectedVersion < 1 {
		return teamSupervisorProbe{}, ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return teamSupervisorProbe{}, err
	}
	defer tx.Rollback()
	supervisor, registration, err := lockTeamSupervisorSession(ctx, tx, session)
	if err != nil {
		return teamSupervisorProbe{}, err
	}
	if supervisor.ConfigVersion != expectedVersion {
		return teamSupervisorProbe{}, errSiteAIStale
	}
	if len(missingTeamSupervisorModel(supervisor, registration.capabilities)) != 0 {
		return teamSupervisorProbe{}, errSiteAINotReady
	}
	now := time.Now().UTC()
	if registration.probeConfigVersion != nil && *registration.probeConfigVersion == expectedVersion &&
		registration.probeResult == nil && now.Before(*registration.probeExpiresAt) {
		return teamSupervisorProbe{*registration.probeID, expectedVersion, *registration.probeExpiresAt}, tx.Commit()
	}
	probe := teamSupervisorProbe{ID: NewID(), ConfigVersion: expectedVersion, ExpiresAt: now.Add(siteAIProbeTime)}
	_, err = tx.ExecContext(ctx, `UPDATE team_supervisor_registrations SET probe_id=$2,probe_config_version=$3,
 probe_expires_at=$4,probe_result=NULL,probe_key_resolved=false,verified_at=NULL WHERE connection_id=$1`,
		session.ConnectionID, probe.ID, probe.ConfigVersion, probe.ExpiresAt)
	if err != nil {
		return teamSupervisorProbe{}, err
	}
	return probe, tx.Commit()
}

func (r teamSupervisorRegistration) matchesProbe(id string, version int) bool {
	return r.probeID != nil && *r.probeID == id && *r.probeConfigVersion == version
}

// Only the trusted model transport may resolve a managed key. The active
// supervisor session, current configuration, and pending probe must all match.
func (p *Postgres) resolveManagedTeamSupervisorProbeKey(ctx context.Context, session teamSupervisorSession, probeID string) (string, error) {
	if !ValidID(probeID) {
		return "", ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	supervisor, registration, err := lockTeamSupervisorSession(ctx, tx, session)
	if err != nil {
		return "", err
	}
	if supervisor.ModelSource != siteAIManaged || !supervisor.KeyConfigured || !registration.matchesProbe(probeID, supervisor.ConfigVersion) ||
		registration.probeResult != nil || !time.Now().Before(*registration.probeExpiresAt) {
		return "", ErrCredentialUnavailable
	}
	var nonce, ciphertext []byte
	err = tx.QueryRowContext(ctx, `SELECT key_nonce,key_ciphertext FROM team_supervisors WHERE id=$1`, supervisor.ID).Scan(&nonce, &ciphertext)
	if err != nil {
		return "", dbError(err)
	}
	key, err := p.Secrets.openModelKey(teamSupervisorKeyAAD(supervisor.ID, supervisor.KeyVersion), nonce, ciphertext)
	if err != nil {
		return "", err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE team_supervisor_registrations SET probe_key_resolved=true WHERE connection_id=$1`, session.ConnectionID); err != nil {
		return "", err
	}
	if err = tx.Commit(); err != nil {
		return "", err
	}
	return key, nil
}

func (p *Postgres) finishTeamSupervisorProbe(ctx context.Context, session teamSupervisorSession, probeID, result string) error {
	if !ValidID(probeID) {
		return ErrInvalid
	}
	switch result {
	case "passed", "provider_auth_failed", "provider_unavailable", "probe_failed":
	default:
		return ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	supervisor, registration, err := lockTeamSupervisorSession(ctx, tx, session)
	if err != nil {
		return err
	}
	if !registration.matchesProbe(probeID, supervisor.ConfigVersion) {
		return ErrConflict
	}
	if registration.probeResult != nil {
		if *registration.probeResult != result {
			return ErrConflict
		}
		return tx.Commit()
	}
	now := time.Now().UTC()
	if !now.Before(*registration.probeExpiresAt) || result == "passed" && supervisor.ModelSource == siteAIManaged && !registration.probeKeyResolved {
		return ErrConflict
	}
	var verifiedAt sql.NullTime
	if result == "passed" {
		verifiedAt = sql.NullTime{Time: now, Valid: true}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE team_supervisor_registrations SET probe_result=$2,verified_at=$3 WHERE connection_id=$1`,
		session.ConnectionID, result, verifiedAt); err != nil {
		return err
	}
	return tx.Commit()
}
