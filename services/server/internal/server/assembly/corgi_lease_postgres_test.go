//go:build integration

package assembly

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	corgisdk "github.com/whippet/corgi/sdks/go"
	"github.com/whippet/whippet/services/server/internal/bridge"
	"github.com/whippet/whippet/services/server/internal/corgi"
)

type pausedGateway struct {
	before         bool
	paused, resume chan struct{}
	calls          atomic.Int32
}

func (g *pausedGateway) Acquire(context.Context, string, corgi.Progress) (corgi.DispatchLease, error) {
	if g.before {
		close(g.paused)
		<-g.resume
	}
	return g, nil
}
func (g *pausedGateway) SendMessage(ctx context.Context, name string, in corgisdk.Object) (*corgi.RemoteTask, error) {
	g.calls.Add(1)
	if !g.before {
		close(g.paused)
		<-g.resume
	}
	return stubLease{new(int)}.SendMessage(ctx, name, in)
}
func (*pausedGateway) Snapshot(context.Context, corgi.Progress, bool) (*corgi.RemoteTask, error) {
	panic("no remote ID")
}

func TestCorgiWP02(t *testing.T) {
	for _, before := range []bool{false, true} {
		t.Run(map[bool]string{true: "before", false: "after"}[before], func(t *testing.T) {
			f, _ := newCorgiFlow(t)
			run := f.interview(t, "確認工作範圍")
			p, ctx := f.p, f.ctx
			test, err := p.TestcaseService.CreateTest(ctx, f.ws.ID, "corgi draft", "")
			if err != nil {
				t.Fatal(err)
			}
			sess, _, err := p.TestcaseService.StartEditingSession(ctx, test.ID)
			if err != nil {
				t.Fatal(err)
			}
			sub, err := p.AuthorService.CreateAuthor(ctx, test.ID, sess.ID, "請把標題檢查寫進腳本。", sess.Draft.Revision)
			if err != nil {
				t.Fatal(err)
			}
			a, b := f.p.corgiDispatcher(), f.p.corgiDispatcher()
			g := &pausedGateway{before: before, paused: make(chan struct{}), resume: make(chan struct{})}
			a.Runtime = g
			calls := 0
			b.Runtime = stubRuntime{&calls}
			done := make(chan error, 1)
			go func() { _, err := a.Dispatch(f.ctx, run); done <- err }()
			select {
			case <-g.paused:
			case err := <-done:
				t.Fatalf("dispatch ended early %v", err)
			case <-time.After(5 * time.Second):
				t.Fatal("no call")
			}
			defer func() {
				if g.resume != nil {
					close(g.resume)
				}
			}()
			old, err := b.Dispatch(f.ctx, run)
			if err != nil || calls != 0 {
				t.Fatal(err, calls)
			}
			if _, err = f.p.DB.ExecContext(f.ctx, `UPDATE dispatch_attempts SET lease_expires_at=now()-interval '1 second',last_heartbeat_at=now()-interval '1 minute' WHERE run_id=$1`, run); err != nil {
				t.Fatal(err)
			}
			if v, err := b.Dispatch(ctx, sub.Run.ID); err != nil || v.AttemptID != "" || calls != 0 || f.runState(t, sub.Run.ID) != "queued" {
				t.Fatal("capacity released on expiry", err)
			}
			if err = bridge.New(bridge.Config{DB: p.DB}).Sweep(ctx); err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			if err = b.ResumeStale(f.ctx); err != nil {
				t.Fatal(err)
			}
			close(g.resume)
			if err = <-done; !errors.Is(err, corgi.ErrLeaseLost) && !errors.Is(err, context.Canceled) {
				t.Error("late owner was not rejected")
			}
			g.resume = nil
			v, err := b.Dispatch(f.ctx, run)
			var epoch int
			if e := p.DB.QueryRowContext(ctx, `SELECT corgi_epoch FROM dispatch_attempts WHERE run_id=$1 AND corgi_operation_key=$2`, run, old.Progress.MessageID).Scan(&epoch); e != nil || epoch != 2 {
				t.Fatal("wrong epoch", epoch, e)
			}
			if err != nil || v.Progress.MessageID != old.Progress.MessageID || int(g.calls.Load())+calls != 1 || time.Since(start) > 10*time.Second {
				t.Fatal("takeover", err, calls, g.calls.Load())
			}
			if before {
				if v.Outcome != "succeeded" || f.assistantMessages(t) != 1 {
					t.Fatal("missing result")
				}
			} else if v.State != "reconciling" || f.assistantMessages(t) != 0 {
				t.Fatal("late result applied", v.State)
			}
			next, err := b.Dispatch(ctx, sub.Run.ID)
			if err != nil || (next.Outcome == "succeeded") != before {
				t.Fatal("capacity after takeover", err, next.State)
			}
		})
	}
}

type lookupGateway struct {
	paused, resume chan struct{}
	sends, queries atomic.Int32
}

func (g *lookupGateway) Acquire(context.Context, string, corgi.Progress) (corgi.DispatchLease, error) {
	return g, nil
}
func (g *lookupGateway) SendMessage(_ context.Context, _ string, body corgisdk.Object) (*corgi.RemoteTask, error) {
	cfg, _ := body["configuration"].(corgisdk.Object)
	if cfg["returnImmediately"] != true {
		return nil, errors.New("missing returnImmediately")
	}
	g.sends.Add(1)
	return &corgi.RemoteTask{ID: "task-stub", State: "TASK_STATE_WORKING"}, nil
}
func (g *lookupGateway) Snapshot(ctx context.Context, p corgi.Progress, cancel bool) (*corgi.RemoteTask, error) {
	if p.TaskID != "task-stub" {
		panic("wrong task")
	}
	if g.queries.Add(1) == 1 {
		close(g.paused)
		<-g.resume
	}
	return stubLease{new(int)}.SendMessage(ctx, p.Alias, nil)
}

func TestCorgiWP02KnownTask(t *testing.T) {
	f, _ := newCorgiFlow(t)
	ctx := f.ctx
	run := f.interview(t, "確認工作範圍")
	a, b := f.p.corgiDispatcher(), f.p.corgiDispatcher()
	g := &lookupGateway{paused: make(chan struct{}), resume: make(chan struct{})}
	a.Runtime, b.Runtime = g, g
	a.ResumeAfter = time.Second
	if _, err := a.Dispatch(ctx, run); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := a.Query(ctx, run); done <- err }()
	select {
	case <-g.paused:
	case err := <-done:
		t.Fatalf("early query %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("no query")
	}
	defer func() {
		if g.resume != nil {
			close(g.resume)
		}
	}()
	time.Sleep(1200 * time.Millisecond)
	v, err := b.Query(ctx, run)
	if err != nil || v.State != "running" || g.queries.Load() != 1 {
		t.Fatal("lease not renewed", err)
	}
	if _, err = f.p.DB.ExecContext(ctx, `UPDATE dispatch_attempts SET lease_expires_at=now()-interval '1 second' WHERE run_id=$1`, run); err != nil {
		t.Fatal(err)
	}
	if err = b.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	close(g.resume)
	err = <-done
	g.resume = nil
	if err == nil || g.sends.Load() != 1 || g.queries.Load() != 2 || f.assistantMessages(t) != 1 || f.runState(t, run) != "succeeded" {
		t.Fatal("known task takeover", err, g.sends.Load(), g.queries.Load())
	}
}

func TestCorgiWP02ExpiredTask(t *testing.T) {
	f, _ := newCorgiFlow(t)
	ctx := f.ctx
	run := f.interview(t, "確認工作範圍")
	d := f.p.corgiDispatcher()
	g := &lookupGateway{}
	g.queries.Store(1)
	d.Runtime = g
	if _, err := d.Dispatch(ctx, run); err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.DB.ExecContext(ctx, `UPDATE dispatch_attempts SET deadline_at=now()-interval '1 second' WHERE run_id=$1`, run); err != nil {
		t.Fatal(err)
	}
	if err := d.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if f.runState(t, run) != "cancelling" || f.assistantMessages(t) != 0 {
		t.Fatal("expired result applied")
	}
}

// Simulate a lost process without editing lease timestamps. A new dispatcher
// must wait for expiry and then look up the persisted task within ten seconds.
func TestCorgiWP02Restart(t *testing.T) {
	f, _ := newCorgiFlow(t)
	run := f.interview(t, "確認工作範圍")
	g := &lookupGateway{paused: make(chan struct{}), resume: make(chan struct{})}
	a := f.p.corgiDispatcher()
	a.Runtime = g
	if _, err := a.Dispatch(f.ctx, run); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := a.Query(ctx, run); done <- err }()
	select {
	case <-g.paused:
	case err := <-done:
		t.Fatalf("early query %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("no query")
	}
	start := time.Now()
	cancel()
	close(g.resume)
	if err := <-done; err == nil {
		t.Fatal("interrupted query committed")
	}
	b := f.p.corgiDispatcher()
	b.Runtime = g
	for g.queries.Load() == 1 && time.Since(start) < 10*time.Second {
		if err := b.Tick(f.ctx); err != nil {
			t.Fatal(err)
		}
		if g.queries.Load() == 1 {
			time.Sleep(time.Second)
		}
	}
	elapsed := time.Since(start)
	t.Logf("takeover %s", elapsed)
	if elapsed > 10*time.Second || g.sends.Load() != 1 || g.queries.Load() != 2 || f.assistantMessages(t) != 1 {
		t.Fatal("restart takeover failed")
	}
}
