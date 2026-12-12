package manager

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/websocket"
)

// Gate the fixture runtime before launch, independently of Manager's durable acceptance.
type launchGate struct {
	*lifecycleDocker
	ready   chan struct{}
	effects string
}

func (g launchGate) Execute(ctx context.Context, r record, dir string, log func(string, string)) execution {
	select {
	case <-g.ready:
	case <-ctx.Done():
		return execution{ExitCode: -1}
	}
	// A durable synthetic action makes a duplicate visible across reconnects.
	if err := os.WriteFile(filepath.Join(g.effects, r.AttemptID+"-"+newID()), nil, 0600); err != nil {
		return execution{ExitCode: 1, Error: err.Error()}
	}
	return g.lifecycleDocker.Execute(ctx, r, dir, log)
}

func TestW106E11(t *testing.T) {
	for _, point := range []string{"before-start", "after-action", "report"} {
		t.Run(point, func(t *testing.T) {
			m, d, ctx := lifecycleManager(t, 1)
			ready := make(chan struct{})
			effects := t.TempDir()
			m.docker = launchGate{d, ready, effects}
			first, second := dispatchForTest(), dispatchForTest()
			one, two := d.add(first), d.add(second)
			peers := make(chan *websocket.Conn, 1)
			stop := make(chan struct{})
			server := httptest.NewServer(websocket.Handler(func(ws *websocket.Conn) {
				peers <- ws
				<-stop
			}))
			defer server.Close()
			defer close(stop)
			m.cfg.ServerURL = server.URL
			connect := func() (*websocket.Conn, chan struct{}) {
				done := make(chan struct{})
				go func() { defer close(done); _ = m.session(ctx) }()
				select {
				case ws := <-peers:
					ws.SetDeadline(time.Now().Add(6 * time.Second))
					return ws, done
				case <-time.After(6 * time.Second):
					t.Fatal("no Manager connection")
				}
				return nil, nil
			}
			ws, done := connect()
			receive := func(kind string) Envelope {
				for {
					var e Envelope
					if err := websocket.JSON.Receive(ws, &e); err != nil {
						t.Fatal(err)
					}
					if e.Type == kind {
						return e
					}
				}
			}
			cut := func() {
				ws.Close()
				select {
				case <-done:
				case <-time.After(6 * time.Second):
					t.Fatal("connection still active")
				}
			}
			blocked := func() {
				if err := m.accept(ctx, second); err == nil || !strings.Contains(err.Error(), "MAX_WORKERS") {
					t.Fatal("slot released early")
				}
			}
			receive("heartbeat")
			if err := websocket.JSON.Send(ws, first); err != nil {
				t.Fatal(err)
			}
			if receive("ack").AttemptID != first.AttemptID {
				t.Fatal("wrong acknowledgement")
			}
			blocked()
			if point == "before-start" {
				cut()
			}
			close(ready)
			awaitAttempt(t, d.started, first.AttemptID)
			if files, err := os.ReadDir(effects); err != nil || len(files) != 1 {
				t.Fatal("missing first action")
			}
			if point == "after-action" {
				cut()
			}
			blocked()
			one.finish <- execution{ExitCode: 1}
			awaitAttempt(t, d.removing, first.AttemptID)
			blocked()
			close(one.reclaim)
			m.wg.Wait()
			saved := journalRecord(m, first.AttemptID)
			if !saved.Reclaimed || saved.Phase != "complete" {
				t.Fatal("missing reclaim receipt")
			}
			if point == "report" {
				if receive("result").MessageID != saved.ResultMessageID {
					t.Fatal("wrong result")
				}
				cut() // Lose the result before the receiving side persists it.
			}
			ws, done = connect()
			replay := receive("result")
			if replay.MessageID != saved.ResultMessageID || replay.RunID != first.RunID || replay.AttemptID != first.AttemptID {
				t.Fatal("replay changed identity")
			}
			if err := m.accept(ctx, first); err != nil {
				t.Fatal(err)
			}
			if err := m.accept(ctx, second); err != nil {
				t.Fatal(err)
			}
			awaitAttempt(t, d.started, second.AttemptID)
			two.finish <- execution{ExitCode: 1}
			close(two.reclaim)
			m.wg.Wait()
			cut()
			if files, err := os.ReadDir(effects); err != nil || len(files) != 2 {
				t.Fatal("unexpected effect count")
			}
			if one.starts != 1 || two.starts != 1 || d.peak != 1 {
				t.Fatal("duplicate or concurrent effect")
			}
			t.Logf("run=%s attempt=%s result=%s reclaimed=%v starts=%d second=%d peak=%d", first.RunID, first.AttemptID, replay.MessageID, saved.Reclaimed, one.starts, two.starts, d.peak)
		})
	}
}
