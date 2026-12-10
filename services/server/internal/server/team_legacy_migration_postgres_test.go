//go:build integration

package server

import (
	"encoding/json"
	"testing"
)

func TestTEAM3LegacyExternalRestartPostgres(t *testing.T) {
	f := newArchiveFixture(t)
	_, first := f.enqueueAuthor()
	claim := func() ExternalTask {
		t.Helper()
		var out struct{ Task *ExternalTask }
		f.decode(f.mcp("task_claim", map[string]string{"requestId": NewID()}, ""), &out)
		if out.Task == nil {
			t.Fatal("legacy token did not acquire a claim")
		}
		return *out.Task
	}
	original := claim()
	if original.RunID != first.ID {
		t.Fatal("unexpected old claim")
	}
	lease := map[string]string{"runId": first.ID, "attemptId": original.AttemptID, "leaseId": original.LeaseID}
	if err := f.store.RecoverExternalClaims(f.ctx); err != nil {
		t.Fatal(err)
	}
	var item Run
	f.decode(f.platform("GET", "/api/runs/"+first.ID, "", 200).Body.Bytes(), &item)
	if item.Status != "interrupted" || item.Team != nil {
		t.Fatalf("v11 startup recovery changed: %+v", item)
	}
	f.mcp("task_heartbeat", lease, "tool unavailable")
	_, next := f.enqueueAuthor()
	current := claim()
	if current.RunID != next.ID || current.LeaseID == original.LeaseID {
		t.Fatal("legacy token did not receive a fresh claim after recovery")
	}
	var submitted ExternalSubmitResult
	f.decode(f.mcp("task_submit", map[string]any{"runId": next.ID, "attemptId": current.AttemptID, "leaseId": current.LeaseID,
		"submitId": NewID(), "output": json.RawMessage(`{"message":"已確認測試內容","requestValidation":false}`)}, ""), &submitted)
	if submitted.State != "submitted" {
		t.Fatal("legacy token could not submit a fresh claim after restart")
	}
}
