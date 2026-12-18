package bridge

import (
	"context"
	"database/sql"
	"net/http"

	"github.com/whippet/whippet/services/server/internal/agentaccess"
)

// pendingProbes lists the one-time execution probes this instance must answer.
// It runs inside check-in after the instance row is refreshed, so drifted or
// expired challenges are voided before they are offered.
func (s *Service) pendingProbes(ctx context.Context, tx *sql.Tx, instanceID string) ([]any, error) {
	list, err := agentaccess.PendingProbes(ctx, tx, instanceID)
	if err != nil {
		return nil, err
	}
	out := make([]any, len(list))
	for i := range list {
		out[i] = list[i]
	}
	return out, nil
}

// hProbeResult is POST B/probes/{id}/result. The decoder rejects unknown
// fields, so a listing or page content cannot be smuggled in.
func (s *Service) hProbeResult(w http.ResponseWriter, r *http.Request, in Instance) {
	var res agentaccess.ProbeResult
	if err := readJSON(w, r, &res); err != nil {
		writeErr(w, err)
		return
	}
	v, err := agentaccess.SubmitProbeResult(r.Context(), s.DB, in.ID, r.PathValue("id"), res)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"probeId": v.ID, "status": v.Status, "items": v.Result.Items})
}
