package assembly

import rundomain "github.com/whippet/whippet/services/server/internal/run"

type validationSource struct {
	authorRunID, planID string
	reportPreview       *rundomain.CustomReportSettings
}
