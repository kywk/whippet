package server

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"regexp"
	"slices"
)

var teamNodeID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

type teamSupervisorModelSettings struct {
	Mode        string  `json:"mode"`
	Engine      *string `json:"engine"`
	Provider    *string `json:"provider"`
	Model       *string `json:"model"`
	ProfileID   *string `json:"profileId"`
	ProbeNodeID *string `json:"probeNodeId"`
}

type teamSupervisorModel struct {
	teamSupervisorModelSettings
	ConfigVersion int                `json:"configVersion"`
	Key           *teamSupervisorKey `json:"key"`
	Missing       []string           `json:"missingFields"`
	keyVersion    int
	keyConfigured bool
}

type teamSupervisorKey struct {
	Configured bool `json:"configured"`
	Version    int  `json:"version"`
}

func (m teamSupervisorModelSettings) validate() error {
	if !slices.Contains(teamModelModes, m.Mode) || (m.Engine != nil && !slices.Contains(teamEngines, *m.Engine)) ||
		(m.Provider != nil && !validManagementProvider(*m.Provider)) || (m.Model != nil && !validManagementModel(*m.Model)) ||
		(m.ProfileID != nil && !moduleSlug.MatchString(*m.ProfileID)) || (m.ProbeNodeID != nil && !teamNodeID.MatchString(*m.ProbeNodeID)) {
		return ErrInvalid
	}
	if (m.Mode == managementSelfManaged && (m.ProfileID != nil || m.ProbeNodeID != nil)) ||
		(m.Mode == managementManaged && m.Engine != nil && !validManagementEngine(*m.Engine)) {
		return errManagementUnsupported
	}
	return nil
}

func (m teamSupervisorModelSettings) equal(other teamSupervisorModelSettings) bool {
	return m.Mode == other.Mode && stringValue(m.Engine) == stringValue(other.Engine) &&
		stringValue(m.Provider) == stringValue(other.Provider) && stringValue(m.Model) == stringValue(other.Model) &&
		stringValue(m.ProfileID) == stringValue(other.ProfileID) && stringValue(m.ProbeNodeID) == stringValue(other.ProbeNodeID)
}

func (m *teamSupervisorModel) project() {
	m.Missing = []string{}
	if m.Engine == nil {
		m.Missing = append(m.Missing, "engine")
	}
	if m.Provider == nil {
		m.Missing = append(m.Missing, "provider")
	}
	if m.Model == nil {
		m.Missing = append(m.Missing, "model")
	}
	if m.Mode == managementManaged {
		m.Key = &teamSupervisorKey{Configured: m.keyConfigured, Version: m.keyVersion}
		if m.ProfileID == nil {
			m.Missing = append(m.Missing, "profileId")
		}
		if !m.keyConfigured {
			m.Missing = append(m.Missing, "apiKey")
		}
	}
}

func (m teamSupervisorModelSettings) frozenRuntime() (*AuthorRuntime, error) {
	profiles, err := runtimeProfiles()
	if err != nil {
		return nil, err
	}
	profile := profiles[stringValue(m.ProfileID)]
	if profile.ID == "" || profile.Engine != stringValue(m.Engine) || profile.Provider != stringValue(m.Provider) || profile.Model != stringValue(m.Model) {
		return nil, errManagementUnsupported
	}
	data := AuthorRuntimeData{SchemaVersion: 1, ProfileID: profile.ID, Engine: profile.Engine, Provider: profile.Provider,
		BaseURL: profile.BaseURL, Model: profile.Model, ReasoningEffort: profile.ReasoningEffort,
		ContextWindowTokens: profile.ContextWindowTokens, ContextInputTokens: profile.ContextInputTokens}
	return &AuthorRuntime{AuthorRuntimeData: data, SHA256: runtimeDigest(data)}, nil
}

func teamSupervisorKeyAAD(id string, version int) []byte {
	return []byte(fmt.Sprintf("whippet-supervisor-key-v1:%s:%d", id, version))
}

func (p *Postgres) configureTeamSupervisorModel(ctx context.Context, actor platformActor, id string, expected int, model teamSupervisorModelSettings) (teamSupervisor, error) {
	if !ValidID(id) || !validTeamVersion(expected) {
		return teamSupervisor{}, ErrInvalid
	}
	if err := model.validate(); err != nil {
		return teamSupervisor{}, err
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return teamSupervisor{}, err
	}
	defer tx.Rollback()
	if err = lockManagementSuperAdmin(ctx, tx, actor); err != nil {
		return teamSupervisor{}, err
	}
	current, err := readTeamSupervisor(ctx, tx, id, true)
	if err != nil {
		return teamSupervisor{}, err
	}
	if current.Model.ConfigVersion != expected {
		return teamSupervisor{}, errManagementStale
	}
	if current.Model.teamSupervisorModelSettings.equal(model) {
		return p.commitTeamSupervisorView(ctx, tx, id)
	}
	revokeKey := model.Mode != managementManaged && current.Model.keyConfigured
	_, err = tx.ExecContext(ctx, `UPDATE team_supervisors SET model_source=$2,engine=$3,provider=$4,model=$5,profile_id=$6,probe_node_id=$7,
 config_version=config_version+1,key_version=key_version+CASE WHEN $8 THEN 1 ELSE 0 END,
 key_nonce=CASE WHEN $8 THEN NULL ELSE key_nonce END,key_ciphertext=CASE WHEN $8 THEN NULL ELSE key_ciphertext END WHERE id=$1`,
		id, model.Mode, model.Engine, model.Provider, model.Model, model.ProfileID, model.ProbeNodeID, revokeKey)
	if err != nil {
		return teamSupervisor{}, err
	}
	return p.commitTeamSupervisorModelChange(ctx, tx, actor, id, "set_model")
}

func (p *Postgres) changeTeamSupervisorKey(ctx context.Context, actor platformActor, id string, expected int, key *string) (teamSupervisor, error) {
	if !ValidID(id) || expected < 0 || expected > math.MaxInt32 || (key != nil && !validManagementKey(*key)) {
		return teamSupervisor{}, ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return teamSupervisor{}, err
	}
	defer tx.Rollback()
	if err = lockManagementSuperAdmin(ctx, tx, actor); err != nil {
		return teamSupervisor{}, err
	}
	current, err := readTeamSupervisor(ctx, tx, id, true)
	if err != nil {
		return teamSupervisor{}, err
	}
	if current.Model.Mode != managementManaged {
		return teamSupervisor{}, errManagementAction
	}
	if current.Model.keyVersion != expected {
		return teamSupervisor{}, errManagementStale
	}
	if key == nil && !current.Model.keyConfigured {
		return p.commitTeamSupervisorView(ctx, tx, id)
	}
	action := "revoke_model_key"
	var nonce, ciphertext any
	if key != nil {
		sealedNonce, sealedKey, sealErr := p.Secrets.sealModelKey(teamSupervisorKeyAAD(current.ID, expected+1), *key)
		if sealErr != nil {
			return teamSupervisor{}, sealErr
		}
		nonce, ciphertext = sealedNonce, sealedKey
		action = "set_model_key"
	}
	if _, err = tx.ExecContext(ctx, `UPDATE team_supervisors SET config_version=config_version+1,key_version=key_version+1,
 key_nonce=$2,key_ciphertext=$3 WHERE id=$1`, id, nonce, ciphertext); err != nil {
		return teamSupervisor{}, err
	}
	return p.commitTeamSupervisorModelChange(ctx, tx, actor, id, action)
}

func (p *Postgres) commitTeamSupervisorModelChange(ctx context.Context, tx *sql.Tx, actor platformActor, id, action string) (teamSupervisor, error) {
	if err := cancelTeamProbes(ctx, tx, "verification_required", `supervisor_id=$2`, id); err != nil {
		return teamSupervisor{}, err
	}
	if err := recordManagementAction(ctx, tx, actor, action, "supervisor", id, nil, nil); err != nil {
		return teamSupervisor{}, err
	}
	return p.commitTeamSupervisorView(ctx, tx, id)
}
