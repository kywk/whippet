//go:build integration

package assembly

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/whippet/corgi/sdks/go"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/corgi"
)

type recoveryGateway struct {
	sends, lookups atomic.Int32
	key            string
}

func (g *recoveryGateway) Acquire(context.Context, string, corgi.Progress) (corgi.DispatchLease, error) {
	return g, nil
}
func (g *recoveryGateway) SendMessage(context.Context, string, sdk.Object) (*corgi.RemoteTask, error) {
	g.sends.Add(1)
	return nil, errors.New("lost response")
}
func (g *recoveryGateway) SupportsRecovery(context.Context) (bool, error) { return true, nil }
func (g *recoveryGateway) SubscribeToTask(context.Context, string) (*sdk.EventStream, error) {
	return nil, errors.New("lost notification")
}
func (g *recoveryGateway) GetTaskByMessageID(_ context.Context, key string) (*corgi.RemoteTask, error) {
	if key != g.key {
		return nil, errors.New("wrong key")
	}
	g.lookups.Add(1)
	return &corgi.RemoteTask{ID: "task-stub", State: "TASK_STATE_WORKING"}, nil
}
func (g *recoveryGateway) Snapshot(ctx context.Context, p corgi.Progress, _ bool) (*corgi.RemoteTask, error) {
	return stubLease{new(int)}.SendMessage(ctx, p.Alias, nil)
}

func startScheduler(t *testing.T, f *bridgeFlow, d *corgi.Dispatcher, dsn string) {
	t.Helper()
	ctx, cancel := context.WithCancel(f.ctx)
	done := make(chan struct{})
	go func() { defer close(done); d.Run(ctx, dsn, slog.Default()) }()
	t.Cleanup(func() { cancel(); <-done })
}

func TestCorgiWP04Takeover(t *testing.T) {
	f, _ := newCorgiFlow(t)
	run := f.interview(t, "確認工作範圍")
	d := f.p.corgiDispatcher()
	g := &recoveryGateway{}
	d.Runtime = g
	v, err := d.Dispatch(f.ctx, run)
	if err != nil || !v.Progress.Exposed || v.Progress.MessageID == "" {
		t.Fatal("not exposed", err)
	}
	g.key = v.Progress.MessageID
	// Two consumers, no LISTEN and no SSE delivery. Only the due scan can finish.
	for range 2 {
		startScheduler(t, f, d, "")
	}
	until := time.Now().Add(5 * time.Second)
	for time.Now().Before(until) && f.runState(t, run) != "succeeded" {
		time.Sleep(20 * time.Millisecond)
	}
	if f.runState(t, run) != "succeeded" || g.sends.Load() != 1 || g.lookups.Load() != 1 || f.assistantMessages(t) != 1 {
		t.Fatal("takeover", f.runState(t, run), g.sends.Load(), g.lookups.Load())
	}
}

func TestCorgiWP04Enqueue(t *testing.T) {
	f, _ := newCorgiFlow(t)
	d := f.p.corgiDispatcher()
	g := &pausedGateway{paused: make(chan struct{}), resume: make(chan struct{})}
	d.Runtime = g
	startScheduler(t, f, d, fixtureDatabaseURL(t, f.ctx, f.p))
	defer close(g.resume)
	// Allow startup scans to drain. The fallback sweep is one second away.
	time.Sleep(150 * time.Millisecond)
	run := f.interview(t, "確認工作範圍")
	select {
	case <-g.paused:
	case <-time.After(750 * time.Millisecond):
		t.Fatal("enqueue did not wake dispatcher")
	}
	for range 3 {
		if _, err := f.p.DB.ExecContext(f.ctx, `SELECT pg_notify('whippet_corgi','')`); err != nil {
			t.Fatal(err)
		}
	}
	if g.calls.Load() != 1 || f.runState(t, run) != "running" {
		t.Fatal("duplicate send")
	}
}

type controlGateway struct {
	started, queried, cancelled chan struct{}
}

func (g *controlGateway) Acquire(context.Context, string, corgi.Progress) (corgi.DispatchLease, error) {
	return g, nil
}
func (g *controlGateway) SendMessage(ctx context.Context, _ string, _ sdk.Object) (*corgi.RemoteTask, error) {
	close(g.started)
	<-ctx.Done()
	return nil, ctx.Err()
}
func (g *controlGateway) Snapshot(ctx context.Context, p corgi.Progress, cancel bool) (*corgi.RemoteTask, error) {
	if cancel {
		close(g.cancelled)
		return &corgi.RemoteTask{ID: p.TaskID, State: "TASK_STATE_CANCELED"}, nil
	}
	select {
	case <-g.started:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	select {
	case g.queried <- struct{}{}:
	default:
	}
	return &corgi.RemoteTask{ID: p.TaskID, State: "TASK_STATE_WORKING"}, nil
}

func TestCorgiWP04Control(t *testing.T) {
	f, src := newCorgiFlow(t)
	ctx, p := f.ctx, f.p
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	b, err := p.WorkspaceService.CreateWorkspace(ctx, "Control")
	check(err)
	for _, q := range []string{
		"INSERT INTO source_grants(source_id,workspace_id,role) VALUES($1,$2,'workspace-setup')",
		"INSERT INTO role_assignments(source_id,workspace_id,role,state) VALUES($1,$2,'workspace-setup','assigned')",
	} {
		_, err = p.DB.ExecContext(ctx, q, src, b.ID)
		check(err)
	}
	_, err = p.DB.ExecContext(ctx, `INSERT INTO corgi_links(workspace_id,source_id,parent_project_id,external_project_id,create_key,create_payload,project_id,status)
 VALUES($1,$2,'testing',$3,$4,'{}','prj_control','available')`, b.ID, src, corgi.ExternalProjectID(b.ID), core.NewID())
	check(err)
	control := *f
	control.ws = b
	run := control.interview(t, "確認設定範圍")
	d := p.corgiDispatcher()
	d.Runtime = &lookupGateway{}
	_, err = d.Dispatch(ctx, run)
	check(err)
	f.interview(t, "確認設定範圍")
	g := &controlGateway{make(chan struct{}), make(chan struct{}, 1), make(chan struct{})}
	d.SendSlots = 1
	d.Runtime = g
	startScheduler(t, f, d, fixtureDatabaseURL(t, ctx, p))
	select {
	case <-g.queried:
	case <-time.After(3 * time.Second):
		t.Fatal("query blocked by send")
	}
	time.Sleep(100 * time.Millisecond)
	_, err = p.RunService.Cancel(ctx, run)
	check(err)
	select {
	case <-g.cancelled:
	case <-time.After(750 * time.Millisecond):
		t.Fatal("cancel blocked by send")
	}
}
