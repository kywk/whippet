package assembly

import (
	"context"
	"database/sql"
	"os"
	"time"

	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/corgi"
	"github.com/whippet/whippet/services/server/internal/httpapi"
	"github.com/whippet/whippet/services/server/internal/modelchannel"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

// withAgentAdmin enables the agent source management routes on the real
// agentaccess.Service. prober stays nil until the model channel prober is
// wired; probe then answers provider_unavailable.
func (s *services) withAgentAdmin(api *httpapi.API, prober httpapi.AgentProber) *httpapi.API {
	if s.DB == nil {
		return api
	}
	svc := agentaccess.NewService(s.DB)
	skills := os.Getenv("WHIPPET_SKILLS_PATH")
	s.Subprojects = corgi.NewSubprojects(s.DB, s.corgiKeyOpener, skills)
	api.WithCorgi(s.Subprojects, skills)
	return api.WithAgentAdmin(httpapi.AgentAdmin{
		Admin:   svc,
		Secrets: agentSecretStore{db: s.DB, vault: func() *workspace.SecretVault { return s.WorkspaceService.SecretVault() }},
		Prober:  prober,
	}).WithAgentExecution(svc).WithDelegatedEvidence(s.RunService).WithAgentCredentials(credentialsView{svc: svc, ws: func() *workspace.Service { return s.WorkspaceService }})
}

// modelProber probes direct sources through the approved model channel. Keys
// are opened from agent_source_secrets with the same AAD the relay uses.
type modelProber struct {
	store modelchannel.PGStore
}

func (s *services) agentProber() httpapi.AgentProber {
	vault := s.WorkspaceService.SecretVault()
	if s.DB == nil || vault == nil {
		return nil
	}
	return modelProber{store: modelchannel.PGStore{DB: s.DB, Keys: vault}}
}

func (p modelProber) ProbeSource(ctx context.Context, src agentaccess.Source, checks []string) (httpapi.AgentProbeResult, error) {
	out := httpapi.AgentProbeResult{TraceID: core.NewID(), CheckedAt: time.Now().UTC()}
	if src.Kind != agentaccess.KindDirect {
		for _, c := range checks {
			out.Items = append(out.Items, httpapi.AgentProbeItem{Check: c, Status: "unsupported", Reason: "source_kind"})
		}
		return out, nil
	}
	version, err := p.store.Source(ctx, src.ID, src.Version)
	if err != nil {
		for _, c := range checks {
			out.Items = append(out.Items, httpapi.AgentProbeItem{Check: c, Status: "failed", Reason: "credential"})
		}
		return out, nil
	}
	pol, err := p.store.Policy(ctx)
	if err != nil {
		return out, err
	}
	cfg := modelchannel.Config{BaseURL: version.BaseURL, Protocol: version.Protocol, Model: version.Model, APIKey: version.APIKey, Timeout: 30 * time.Second}
	for _, c := range checks {
		kind := modelchannel.ProbeModel
		switch c {
		case "model":
		case "tool":
			kind = modelchannel.ProbeTool
		default:
			out.Items = append(out.Items, httpapi.AgentProbeItem{Check: c, Status: "unsupported", Reason: "check"})
			continue
		}
		r := modelchannel.Probe(ctx, cfg, pol, kind)
		item := httpapi.AgentProbeItem{Check: c, Status: "ok", LatencyMS: r.LatencyMS}
		if !r.OK {
			item.Status, item.Reason = "failed", string(r.ErrorKind)
		}
		out.Items = append(out.Items, item)
	}
	return out, nil
}

// agentSecretStore seals source secrets with the deployment SecretVault into
// agent_source_secrets. Rotation revokes earlier rows; plaintext is never read
// back through HTTP.
type agentSecretStore struct {
	db    *sql.DB
	vault func() *workspace.SecretVault
}

func (a agentSecretStore) AgentSecretsAvailable() bool { return a.vault() != nil }
func (a agentSecretStore) NewAgentSecretRef() string   { return core.NewID() }

func (a agentSecretStore) StoreAgentSecret(ctx context.Context, sourceID, ref, plaintext string) error {
	vault := a.vault()
	if vault == nil {
		return workspace.ErrSecretsUnavailable
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var version int
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(max(secret_version),0)+1 FROM agent_source_secrets WHERE source_id=$1`, sourceID).Scan(&version); err != nil {
		return err
	}
	nonce, sealed, err := vault.SealModelKey(modelchannel.KeyAAD(sourceID, ref), plaintext)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE agent_source_secrets SET revoked_at=now() WHERE source_id=$1 AND revoked_at IS NULL`, sourceID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO agent_source_secrets(secret_ref,source_id,secret_version,nonce,ciphertext) VALUES($1,$2,$3,$4,$5)`,
		ref, sourceID, version, nonce, sealed); err != nil {
		return err
	}
	return tx.Commit()
}

func (a agentSecretStore) AgentSecretConfigured(ctx context.Context, ref string) (bool, error) {
	var ok bool
	err := a.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM agent_source_secrets WHERE secret_ref=$1 AND revoked_at IS NULL)`, ref).Scan(&ok)
	return ok, err
}

// corgiKeyOpener opens the Workspace API Key sealed in agent_source_secrets.
func (s *services) corgiKeyOpener(ctx context.Context, sourceID, ref string) (string, error) {
	open := corgi.VaultKeyOpener(s.DB, func() corgi.ModelKeyVault {
		if v := s.WorkspaceService.SecretVault(); v != nil {
			return v
		}
		return nil
	}, modelchannel.KeyAAD)
	return open(ctx, sourceID, ref)
}
