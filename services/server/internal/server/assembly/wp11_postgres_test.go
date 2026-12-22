//go:build integration

package assembly

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/whippet/whippet/services/server/internal/corgi"
)

type wp11Recovery struct {
	recoveryGateway
	lookup chan time.Time
}

func (g *wp11Recovery) Acquire(context.Context, string, corgi.Progress) (corgi.DispatchLease, error) {
	return g, nil
}
func (g *wp11Recovery) GetTaskByMessageID(ctx context.Context, key string) (*corgi.RemoteTask, error) {
	now := time.Now()
	task, err := g.recoveryGateway.GetTaskByMessageID(ctx, key)
	if err == nil {
		select {
		case g.lookup <- now:
		default:
		}
	}
	return task, err
}

// Keep fixture calls on the test goroutine. Only the browser POST starts an interview.
func wp11Interview(t *testing.T, f *bridgeFlow) string {
	if os.Getenv("WP11_BROWSER") != "1" {
		return f.interview(t, "確認工作範圍")
	}
	submit := make(chan string)
	result := make(chan string)
	defer close(result)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<meta charset="utf-8">WP-11 合成測試，非產品 UI
			<form method="post"><input name="message" required><button>提交</button></form>`)
	})
	mux.HandleFunc("POST /{$}", func(w http.ResponseWriter, r *http.Request) {
		select {
		case submit <- r.PostFormValue("message"):
			fmt.Fprint(w, <-result)
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
			http.Error(w, "submission timeout", http.StatusRequestTimeout)
		}
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	fmt.Println("WP11 ready", server.URL)
	select {
	case message := <-submit:
		run := f.interview(t, message)
		result <- run
		return run
	case <-time.After(10 * time.Second):
		t.Fatal("missing browser POST")
		return ""
	}
}

func TestWP11Takeover(t *testing.T) {
	f, _ := newCorgiFlow(t)
	ctx := f.ctx
	a, b := f.p.corgiDispatcher(), f.p.corgiDispatcher()
	db, err := sql.Open("postgres", fixtureDatabaseURL(t, ctx, f.p))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	b.DB = db
	gate := &pausedGateway{paused: make(chan struct{}), resume: make(chan struct{})}
	peer := &wp11Recovery{lookup: make(chan time.Time, 1)}
	a.Runtime, b.Runtime = gate, peer
	// Optional browser driver closes its submitting page before the fault.
	syncPage := func(event, command string) {
		if os.Getenv("WP11_BROWSER") != "1" {
			return
		}
		fmt.Println("WP11", event)
		var reply string
		if _, err := fmt.Scanln(&reply); err != nil || reply != command {
			t.Fatal("browser handshake", err)
		}
	}
	run := wp11Interview(t, f)
	owner, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	go func() { _, err := a.Dispatch(owner, run); done <- err }()
	select {
	case <-gate.paused:
	case err := <-done:
		t.Fatal("A ended early", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	defer func() {
		if gate.resume != nil {
			close(gate.resume)
		}
	}()
	v, err := b.Dispatch(ctx, run)
	if err != nil || v.Progress.MessageID == "" || peer.sends.Load() != 0 {
		t.Fatal("B preflight", err)
	}
	peer.key = v.Progress.MessageID
	startScheduler(t, f, b, "")
	syncPage("sending", "closed")
	start := time.Now()
	stop() // Stop owner heartbeats, leave accepted RPC blocked. No lease edits.
	t.Log("WP11 fault A stopped")
	select {
	case at := <-peer.lookup:
		elapsed := at.Sub(start)
		if elapsed <= 0 || elapsed > 10*time.Second {
			t.Fatal("takeover", elapsed)
		}
		t.Logf("WP11 B original-key lookup after %.3fs", elapsed.Seconds())
	case <-time.After(10 * time.Second):
		t.Fatal("no takeover within 10s")
	}
	for f.runState(t, run) != "succeeded" {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(25 * time.Millisecond):
		}
	}
	if f.assistantMessages(t) != 1 {
		t.Fatal("missing B effect")
	}
	if os.Getenv("WP11_BROWSER") == "1" {
		// A fresh page must retrieve the submitted run through B's pool.
		status := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var state string
			if r.Method != "GET" || r.URL.Path != "/runs/"+run ||
				b.DB.QueryRowContext(r.Context(), "SELECT status FROM runs WHERE id=$1", run).Scan(&state) != nil {
				http.NotFound(w, r)
				return
			}
			fmt.Fprint(w, state)
		}))
		defer status.Close()
		syncPage("status "+status.URL, "checked")
	}
	close(gate.resume)
	late := <-done
	gate.resume = nil
	if !errors.Is(late, context.Canceled) && !errors.Is(late, corgi.ErrLeaseLost) {
		t.Fatal("late A accepted", late)
	}
	var epoch int
	if err := db.QueryRowContext(ctx, "SELECT corgi_epoch FROM dispatch_attempts WHERE run_id=$1 AND corgi_operation_key=$2", run, peer.key).Scan(&epoch); err != nil || epoch < 2 {
		t.Fatal("epoch", epoch, err)
	}
	for _, d := range []*corgi.Dispatcher{a, b} {
		result, err := d.Dispatch(ctx, run)
		if err != nil || result.Outcome != "succeeded" || result.AttemptID != v.AttemptID {
			t.Fatal("duplicate delivery", result.Outcome, err)
		}
	}
	effects := f.assistantMessages(t)
	t.Logf("WP11 final epoch=%d sendsA=%d sendsB=%d lookups=%d messages=%d", epoch, gate.calls.Load(), peer.sends.Load(), peer.lookups.Load(), effects)
	if gate.calls.Load() != 1 || peer.sends.Load() != 0 || peer.lookups.Load() != 1 || effects != 1 {
		t.Fatal("unexpected ledger")
	}
}
