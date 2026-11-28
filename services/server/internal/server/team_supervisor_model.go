package server

import (
	"context"
	"database/sql"
	"fmt"
)

func teamSupervisorKeyAAD(id string, version int) []byte {
	return []byte(fmt.Sprintf("whippet-supervisor-key-v1:%s:%d", id, version))
}

func lockTeamSupervisorModel(ctx context.Context, tx *sql.Tx, actor platformActor, id string, expected int) (teamSupervisor, error) {
	if err := lockSiteAISuperAdmin(ctx, tx, actor); err != nil {
		return teamSupervisor{}, err
	}
	supervisor, err := readTeamSupervisor(ctx, tx, id, " FOR UPDATE")
	if err != nil {
		return teamSupervisor{}, err
	}
	if supervisor.RevokedAt != nil {
		return teamSupervisor{}, ErrNotFound
	}
	if supervisor.ConfigVersion != expected {
		return teamSupervisor{}, errSiteAIStale
	}
	return supervisor, nil
}

func (p *Postgres) configureTeamSupervisorModel(ctx context.Context, actor platformActor, id string, expected int, provider, model string) (teamSupervisor, error) {
	if !ValidID(id) || expected < 1 || (provider != "" && !modelName.MatchString(provider)) || (model != "" && !modelName.MatchString(model)) {
		return teamSupervisor{}, ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return teamSupervisor{}, err
	}
	defer tx.Rollback()
	supervisor, err := lockTeamSupervisorModel(ctx, tx, actor, id, expected)
	if err != nil {
		return teamSupervisor{}, err
	}
	if supervisor.ModelSource == siteAIManaged && ((provider != "" && !validSiteAIProvider(provider)) || (model != "" && !validSiteAIModel(model))) {
		return teamSupervisor{}, errSiteAIUnsupported
	}
	if supervisor.Provider == provider && supervisor.Model == model {
		return supervisor, tx.Commit()
	}
	// A key configured for one provider must never be sent to another provider.
	revokeKey := supervisor.KeyConfigured && supervisor.Provider != provider
	err = tx.QueryRowContext(ctx, `UPDATE team_supervisors s SET provider=$2,model=$3,config_version=config_version+1,
 key_version=key_version+CASE WHEN $4 THEN 1 ELSE 0 END,key_nonce=CASE WHEN $4 THEN NULL ELSE key_nonce END,
 key_ciphertext=CASE WHEN $4 THEN NULL ELSE key_ciphertext END WHERE id=$1 RETURNING `+teamSupervisorColumns,
		id, provider, model, revokeKey).Scan(supervisor.scanFields()...)
	if err != nil {
		return teamSupervisor{}, err
	}
	if err = recordSiteAIAction(ctx, tx, actor, "configure_supervisor_model", "supervisor", id, nil, nil); err != nil {
		return teamSupervisor{}, err
	}
	return supervisor, tx.Commit()
}

func (p *Postgres) changeTeamSupervisorKey(ctx context.Context, actor platformActor, id string, expected int, key *string) (teamSupervisor, error) {
	if !ValidID(id) || expected < 1 || key != nil && !validSiteAIKey(*key) {
		return teamSupervisor{}, ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return teamSupervisor{}, err
	}
	defer tx.Rollback()
	supervisor, err := lockTeamSupervisorModel(ctx, tx, actor, id, expected)
	if err != nil {
		return teamSupervisor{}, err
	}
	if supervisor.ModelSource != siteAIManaged || key != nil && supervisor.Provider == "" {
		return teamSupervisor{}, errSiteAIAction
	}
	if key == nil && !supervisor.KeyConfigured {
		return supervisor, tx.Commit()
	}
	action := "revoke_supervisor_model_key"
	var nonce, ciphertext any
	if key != nil {
		aad := teamSupervisorKeyAAD(supervisor.ID, supervisor.KeyVersion+1)
		sealedNonce, sealedKey, sealErr := p.Secrets.sealModelKey(aad, *key)
		if sealErr != nil {
			return teamSupervisor{}, sealErr
		}
		nonce, ciphertext = sealedNonce, sealedKey
		action = "rotate_supervisor_model_key"
	}
	err = tx.QueryRowContext(ctx, `UPDATE team_supervisors s SET config_version=config_version+1,key_version=key_version+1,
 key_nonce=$2,key_ciphertext=$3 WHERE id=$1 RETURNING `+teamSupervisorColumns,
		id, nonce, ciphertext).Scan(supervisor.scanFields()...)
	if err != nil {
		return teamSupervisor{}, err
	}
	if err = recordSiteAIAction(ctx, tx, actor, action, "supervisor", id, nil, nil); err != nil {
		return teamSupervisor{}, err
	}
	return supervisor, tx.Commit()
}
