//go:build integration

package assembly

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/node"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
)

func newNodeAdminFixture(t *testing.T) *archiveFixture {
	t.Helper()
	f := newArchiveFixture(t)
	f.platform("GET", "/api/admin/managers", "", http.StatusForbidden)
	f.platform("POST", "/api/dev-logout", `{}`, http.StatusNoContent)
	f.cookie = nil
	f.cookie = f.platform("POST", "/api/dev-login", `{"userId":"dev-admin"}`, http.StatusOK).Result().Cookies()[0]
	return f
}

func TestNodeDispatchAssignmentPostgres(t *testing.T) {
	f := newNodeAdminFixture(t)
	path := "/api/admin/managers/" + url.PathEscape("manager:manager-test")
	var first node.Resource
	f.decode(f.platform("GET", path, "", 200).Body.Bytes(), &first)
	if first.Connection != "online" || first.Capacity.Available == nil || *first.Capacity.Available != 2 || first.WorkspaceIDs != nil {
		t.Fatalf("legacy Manager projection: %+v", first)
	}
	var page node.ResourcePage
	f.decode(f.platform("GET", "/api/admin/managers", "", 200).Body.Bytes(), &page)
	if len(page.Items) != 1 || page.Items[0].ID != first.ID || page.Items[0].Connection != "online" {
		t.Fatalf("Manager list did not include the connected node: %+v", page)
	}
	firstRun := f.enqueueRun()
	f.tick()
	var paused node.Resource
	f.decode(f.platform("POST", path+"/actions/pause_dispatch", `{"revision":1}`, 200).Body.Bytes(), &paused)
	if paused.Control != "paused" || paused.Revision != 2 || len(paused.Attempts) != 1 || paused.Attempts[0].RunID != firstRun.ID {
		t.Fatalf("pause changed prior assignment: %+v", paused)
	}
	second := f.enqueueRun()
	f.tick()
	if run, err := f.store.RunService.Run(f.ctx, second.ID); err != nil || run.Status != "queued" {
		t.Fatalf("paused Manager claimed work: %s %v", run.Status, err)
	}
	f.platform("POST", path+"/actions/resume_dispatch", `{"revision":1}`, 409)
	other, err := f.store.WorkspaceService.CreateWorkspace(f.ctx, "Other")
	if err != nil {
		t.Fatal(err)
	}
	f.platform("POST", path+"/actions/assign", core.JSONText(map[string]any{"revision": 2, "workspaceIds": []string{other.ID}}), 200)
	f.platform("POST", path+"/actions/resume_dispatch", `{"revision":3}`, 200)
	f.tick()
	if run, err := f.store.RunService.Run(f.ctx, second.ID); err != nil || run.Status != "queued" {
		t.Fatalf("Manager dispatched outside assignment: %s %v", run.Status, err)
	}
	f.platform("POST", path+"/actions/drain_remove", `{"revision":4}`, 202)
	var draining node.Resource
	f.decode(f.platform("GET", path, "", 200).Body.Bytes(), &draining)
	if draining.Control != "draining" || len(draining.Attempts) != 1 {
		t.Fatalf("drain released active slot: %+v", draining)
	}
	f.platform("POST", "/api/runs/"+firstRun.ID+"/cancel", "", 200)
	f.manager("result", firstRun.ID, draining.Attempts[0].AttemptID, rundomain.Result{Status: "cancelled"})
	testHeartbeat(t, f.engine, f.session, nil)
	f.tick()
	var removed node.Resource
	f.decode(f.platform("GET", path, "", 200).Body.Bytes(), &removed)
	if removed.Control != "removed" || removed.WorkspaceIDs == nil || len(removed.WorkspaceIDs) != 0 || removed.Capacity.Occupied != 0 {
		t.Fatalf("drain did not wait for slot release: %+v", removed)
	}
}
