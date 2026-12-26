package assembly

import (
	"database/sql"
	"net/http"
	"os"
	"path/filepath"
	"slices"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/httpapi"
	"github.com/whippet/whippet/services/server/internal/identity"
	"github.com/whippet/whippet/services/server/internal/interactive"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
)

func configureInteractive(api *httpapi.API, db *sql.DB, path string, transport http.RoundTripper) error {
	profiles, err := identity.LoadProfiles(path)
	if err != nil || len(profiles) == 0 {
		return err
	}
	registryPath := toolregistry.RepositoryFile("contracts", "tools", "interactive-v1.json")
	if shared := os.Getenv("WHIPPET_TOOL_REGISTRY_PATH"); shared != "" {
		registryPath = filepath.Join(filepath.Dir(shared), "interactive-v1.json")
	}
	raw, err := os.ReadFile(registryPath)
	if err != nil {
		return err
	}
	registry, err := toolregistry.Decode(raw)
	if err != nil {
		return err
	}
	if registry.Version == "1.2" {
		for _, profile := range profiles {
			for _, tool := range identity.ExecutionTools {
				if slices.Contains(profile.Tools, tool) {
					return core.ErrInvalid
				}
			}
		}
	}
	if api.Reviews != nil {
		api.Reviews.Profiles = profiles
		api.Reviews.Version = registry.Version
	}
	api.Interactive, err = interactive.New(db, identity.NewVerifier(profiles, transport), registry, api.Reviews)
	return err
}
