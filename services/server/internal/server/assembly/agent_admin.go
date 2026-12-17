package assembly

import (
	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/httpapi"
)

// withAgentAdmin enables the agent source management routes. A nil admin
// leaves them unregistered. Integration (总指揮): call it from httpAPI once
// AA-01's Service, the secret store and AA-02's prober exist.
func withAgentAdmin(api *httpapi.API, admin agentaccess.Admin, secrets httpapi.AgentSecretStore, prober httpapi.AgentProber) *httpapi.API {
	if admin == nil {
		return api
	}
	return api.WithAgentAdmin(httpapi.AgentAdmin{Admin: admin, Secrets: secrets, Prober: prober})
}
