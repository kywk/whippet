//go:build integration && receiptbrowser

package assembly

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"testing"
	"time"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
)

// TestWebReceiptLatency uses separate targets so pending author work cannot
// turn later submissions into conflicts. Routing and intent use test fixtures.
func TestWebReceiptLatency(t *testing.T) {
	p, ctx := workspaceTestDB(t)
	ctx = withActor(ctx, platformActor{user: access.PresentUser(access.DevelopmentAdmin, "Super Admin", core.SuperAdmin)})
	type target struct {
		Workspace, Test, Session string
		Revision, Draft          int
	}
	var targets []target
	for i := 0; i < 31; i++ {
		w, err := managedAuthorTestWorkspace(t, ctx, p, fmt.Sprintf("Receipt %02d", i))
		if err != nil {
			t.Fatal(err)
		}
		item, err := p.TestcaseService.CreateTest(ctx, w.ID, "購物車", "")
		if err != nil {
			t.Fatal(err)
		}
		session, _, err := p.TestcaseService.StartEditingSession(ctx, item.ID)
		if err != nil {
			t.Fatal(err)
		}
		targets = append(targets, target{w.ID, item.ID, session.ID, w.Revision, session.Draft.Revision})
	}
	p.AuthorIntent = func(ctx context.Context, _ string, messages []core.ChatMessage) error {
		if messages[len(messages)-1].Content != "請驗證慢速判定" {
			return nil
		}
		<-ctx.Done()
		return ctx.Err()
	}
	token := core.NewID()
	api := newFixtureAPI(p, nil, nil, "fixture-manager", slog.Default()).WithAdminAccess(token, "").Handler(http.NotFoundHandler())
	mux := http.NewServeMux()
	mux.Handle("/api/", api)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, "<!doctype html><title>Receipt benchmark</title>")
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancel()
	finished := make(chan error, 1)
	go func() {
		for bounded.Err() == nil {
			found, err := p.AuthorService.ProcessMessage(bounded)
			if err != nil {
				finished <- err
				return
			}
			if !found {
				time.Sleep(20 * time.Millisecond)
			}
		}
		finished <- nil
	}()
	cmd := exec.CommandContext(bounded, "node", toolregistry.RepositoryFile("scripts", "test", "receipt-browser.cjs"))
	payload, err := json.Marshal(map[string]any{"origin": server.URL, "token": token, "targets": targets})
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stdin = bytes.NewReader(payload)
	out, err := cmd.CombinedOutput()
	cancel()
	t.Log(string(out))
	if workerErr := <-finished; workerErr != nil && workerErr != context.Canceled {
		t.Error(workerErr)
	}
	if err != nil {
		t.Fatal(err)
	}
	var dispatched, runs int
	err = p.DB.QueryRowContext(ctx, "select count(*),count(distinct run_id) from message_requests where state='dispatched'").Scan(&dispatched, &runs)
	if err != nil || dispatched != 60 || runs != 60 {
		t.Fatalf("dispatched=%d runs=%d err=%v", dispatched, runs, err)
	}
}
