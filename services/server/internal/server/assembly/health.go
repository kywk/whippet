package assembly

import (
	"context"
	"time"

	serverdb "github.com/whippet/whippet/services/server/db"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/httpapi"
)

// Health queries never schedule work. A past observation retains its original
// timestamp, so a refresh cannot make old evidence look current.
func (s *services) health(cfg Config) httpapi.HealthConfig {
	probes := httpapi.LabHealthProbes(cfg.ArtifactDir, cfg.AgentGateway.URL, cfg.HealthReader, cfg.HealthProvider, nil)
	current := func(ok bool) httpapi.HealthObservation {
		code := "ok"
		if !ok {
			code = "unavailable"
		}
		return httpapi.HealthObservation{Code: code, CheckedAt: time.Now()}
	}
	checksum := serverdb.ExpectedChecksum()
	probes["flyway"] = func(ctx context.Context) httpapi.HealthObservation {
		return current(serverdb.MatchesBaseline(ctx, s.DB, checksum))
	}
	probes["vault"] = func(context.Context) httpapi.HealthObservation {
		return current(s.WorkspaceService.SecretVault() != nil)
	}
	workspace, manager := cfg.HealthWorkspace, cfg.AgentGateway.ManagerID
	if core.ValidID(workspace) {
		for _, component := range []string{"corgi", "targets"} {
			probes[component] = func(ctx context.Context) httpapi.HealthObservation {
				route, err := s.Corgi.ReadRoute(ctx, workspace)
				if err != nil || route.LastHealthCheckedAt == nil {
					return httpapi.HealthObservation{}
				}
				ok := route.LastHealthErrorCode == nil
				if component == "targets" {
					if !ok {
						return httpapi.HealthObservation{}
					}
					ok = route.AuthorTarget != nil && route.BrowserTarget != nil
				}
				obs := current(ok)
				obs.CheckedAt = *route.LastHealthCheckedAt
				return obs
			}
		}
		if manager != "" {
			for _, component := range []string{"worker", "site"} {
				probes[component] = func(ctx context.Context) httpapi.HealthObservation {
					checked, err := s.RunService.LastExecutionEvidence(ctx, workspace, manager, component == "site")
					if err != nil {
						return httpapi.HealthObservation{}
					}
					return httpapi.HealthObservation{Code: "ok", CheckedAt: checked}
				}
			}
		}
	}
	return httpapi.HealthConfig{Workspace: workspace, Manager: manager, Probes: probes}
}
