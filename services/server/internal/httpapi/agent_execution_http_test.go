package httpapi

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/core"
)

const instX = "33333333-3333-4333-8333-333333333333"

type fakeExec struct {
	puts   int
	probes int
	last   agentaccess.ExecutionPolicyInput
}

func (f *fakeExec) GetExecutionPolicy(context.Context, string, string) (agentaccess.ExecutionPolicy, error) {
	return agentaccess.ExecutionPolicy{}, &agentaccess.Error{Code: "not_found", Status: 404}
}
func (f *fakeExec) PutExecutionPolicy(_ context.Context, _ agentaccess.Actor, ws, inst string, in agentaccess.ExecutionPolicyInput) (agentaccess.ExecutionPolicy, error) {
	f.puts++
	f.last = in
	return agentaccess.ExecutionPolicy{WorkspaceID: ws, InstanceID: inst, Revision: in.ExpectedRevision + 1, Directory: in.Directory}, nil
}
func (f *fakeExec) InstanceInWorkspace(context.Context, string, string) error { return nil }
func (f *fakeExec) StartProbe(_ context.Context, _ agentaccess.Actor, ws, inst string) (agentaccess.ProbeView, error) {
	f.probes++
	return agentaccess.ProbeView{ID: "p-1", Status: "pending", ExpiresAt: time.Now().Add(time.Minute)}, nil
}
func (f *fakeExec) GetProbe(context.Context, string, string, string) (agentaccess.ProbeView, error) {
	return agentaccess.ProbeView{ID: "p-1", Status: "pending"}, nil
}
func (f *fakeExec) LatestProbe(context.Context, string, string) (agentaccess.ProbeView, error) {
	return agentaccess.ProbeView{}, &agentaccess.Error{Code: "not_found", Status: 404}
}
func (f *fakeExec) Eligibility(_ context.Context, _, _ string, st agentaccess.Stage) (agentaccess.Eligibility, error) {
	return agentaccess.Eligibility{Stage: st, Reasons: []string{"probe_missing"}}, nil
}

func TestAgentExecutionRoutes(t *testing.T) {
	sessions := access.NewSessions()
	users := userLookup{"wsadm": access.PresentUser("wsadm", "W", core.NoSiteRole), "qa": access.PresentUser("qa", "Q", core.NoSiteRole), "other": access.PresentUser("other", "O", core.NoSiteRole)}
	roles := memberRoles{"wsadm|" + wsA: access.WorkspaceAdmin, "qa|" + wsA: access.WorkspaceQA, "other|" + wsB: access.WorkspaceAdmin}
	fe := &fakeExec{}
	api := New(Dependencies{Sessions: sessions, Users: users, WorkspaceRoles: roles}, nil, nil, "", slog.New(slog.NewTextHandler(io.Discard, nil))).
		WithAgentAdmin(AgentAdmin{Admin: newFake(), Secrets: &fakeSecrets{}, Prober: fakeProber{}}).WithAgentExecution(fe)
	f := &agentFixture{api: api.Handler(nil), cookies: map[string]*http.Cookie{}}
	for id := range users {
		v, _ := sessions.Issue(id, "")
		f.cookies[id] = &http.Cookie{Name: access.AdminCookieName, Value: v}
	}
	base := "/api/workspaces/" + wsA + "/agent-execution/" + instX
	put := map[string]any{"requestId": "req-exec-1", "expectedRevision": 0, "directory": map[string]any{"mode": "existing", "rootId": "qa", "relativePath": "shop", "access": "read"},
		"origins": []string{"https://shop.example.test"}, "stages": []string{"validate"}}

	if c, _ := f.do("qa", "GET", base, nil); c != 403 {
		t.Fatalf("QA member must not read execution policy: %d", c)
	}
	if c, _ := f.do("other", "PUT", base, put); c != 403 && c != 404 {
		t.Fatalf("other workspace admin: %d", c)
	}
	c, body := f.do("wsadm", "GET", base, nil)
	if c != 200 || !strings.Contains(body, `"configured":false`) || !strings.Contains(body, "probe_missing") {
		t.Fatalf("get: %d %s", c, body)
	}
	bad := map[string]any{"requestId": "req-exec-2", "expectedRevision": 0, "agentSelfApproved": true}
	if c, _ := f.do("wsadm", "PUT", base, bad); c != 400 {
		t.Fatalf("unknown field must be rejected: %d", c)
	}
	noRev := map[string]any{"requestId": "req-exec-3"}
	if c, _ := f.do("wsadm", "PUT", base, noRev); c != 400 {
		t.Fatalf("expectedRevision required: %d", c)
	}
	if c, b := f.do("wsadm", "PUT", base, put); c != 200 || fe.puts != 1 || fe.last.Directory.RootID != "qa" {
		t.Fatalf("put: %d %s", c, b)
	}
	if c, _ := f.do("wsadm", "PUT", base, put); c != 200 || fe.puts != 1 {
		t.Fatalf("same requestId replays without a second write: puts=%d", fe.puts)
	}
	changed := map[string]any{"requestId": "req-exec-1", "expectedRevision": 0, "directory": map[string]any{"mode": "isolated", "access": "read_write"}, "stages": []string{"validate"}}
	if c, _ := f.do("wsadm", "PUT", base, changed); c != 409 {
		t.Fatalf("same requestId with different body: %d", c)
	}
	if c, _ := f.do("wsadm", "POST", base+"/probe", map[string]any{"requestId": "req-probe-1", "command": "rm -rf /"}); c != 400 {
		t.Fatalf("probe must not accept free commands: %d", c)
	}
	if c, _ := f.do("wsadm", "POST", base+"/probe", map[string]any{"requestId": "req-probe-1"}); c != 202 || fe.probes != 1 {
		t.Fatalf("probe: %d", c)
	}
	if c, _ := f.do("wsadm", "GET", base+"/probe/p-1", nil); c != 200 {
		t.Fatalf("probe get: %d", c)
	}
}
