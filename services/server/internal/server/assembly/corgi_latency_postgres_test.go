//go:build integration

package assembly

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	sdk "github.com/whippet/corgi/sdks/go"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/corgi"
)

// RF-07. Keep wall-clock experiments out of routine integration runs.
func TestCorgiControlLatency(t *testing.T) {
	if os.Getenv("RF07") != "1" {
		t.Skip("set RF07=1 for the timed experiment")
	}
	runLatencyMatrix(t, nil)
}

type latencyTrial struct {
	newDispatcher       func() *corgi.Dispatcher
	runs                []string
	cancelRun, queryRun string
	requested           <-chan struct{}
	dual                bool
}

type latencyDriver func(context.Context, latencyTrial) (time.Duration, time.Duration, error)

func runLatencyMatrix(t *testing.T, drive latencyDriver) {
	t.Helper()
	if adminDB == nil {
		t.Fatal("set TEST_DATABASE_URL")
	}
	for _, mode := range []string{"instant", "slow", "429", "silent", "dual"} {
		t.Run(mode, func(t *testing.T) {
			t.Run("warmup", func(t *testing.T) { measureCorgi(t, mode, drive) })
			for round := 1; round <= 3; round++ {
				t.Run(fmt.Sprintf("round%d", round), func(t *testing.T) {
					var samples [3][]time.Duration
					t.Run("batches", func(t *testing.T) {
						for i := range samples {
							t.Run(fmt.Sprint(i), func(t *testing.T) { t.Parallel(); samples[i] = measureCorgi(t, mode, drive) })
						}
					})
					if t.Failed() {
						return
					}
					waits := slices.Concat(samples[:]...)
					slices.Sort(waits)
					t.Logf("queue n=%d median=%v p95=%v", len(waits), (waits[14]+waits[15])/2, waits[28])
				})
			}
		})
	}
}

var errInterrupted = errors.New("interrupt before send")

type latencyGateway struct {
	mode                                 string
	batch                                map[string]bool
	interrupt                            bool
	first                                func() error
	mu                                   sync.Mutex
	sends                                map[string]time.Time
	retries, cancels, failures, timeouts int
	cancelled, queried, recovered        time.Time
	cancelID                             string
}

type latencyLease struct {
	g     *latencyGateway
	id    string
	batch bool
}

func (g *latencyGateway) Acquire(_ context.Context, ws string, p corgi.Progress) (corgi.DispatchLease, error) {
	if g.interrupt {
		return nil, errInterrupted
	}
	return latencyLease{g, p.MessageID, g.batch[ws]}, nil
}

func (l latencyLease) SendMessage(ctx context.Context, name string, input sdk.Object) (*corgi.RemoteTask, error) {
	g := l.g
	if g.sends == nil { // Seed the two existing B tasks before timing A.
		return &corgi.RemoteTask{ID: l.id, State: "TASK_STATE_WORKING"}, nil
	}
	g.mu.Lock()
	if l.batch {
		if _, ok := g.sends[l.id]; ok {
			g.retries++
		} else {
			g.sends[l.id] = time.Now()
		}
	} else {
		if !g.recovered.IsZero() {
			g.retries++
		}
		g.recovered = time.Now()
	}
	first := g.first
	if l.batch {
		g.first = nil
	}
	g.mu.Unlock()
	if l.batch {
		if first != nil {
			if err := first(); err != nil {
				return nil, err
			}
		}
		switch g.mode {
		case "slow":
			time.Sleep(3 * time.Second)
		case "429":
			g.mu.Lock()
			g.failures++
			g.mu.Unlock()
			return nil, &sdk.ProblemDetail{Status: 429, Body: sdk.Object{"code": "rate_limited", "retryAfter": 1}}
		case "silent":
			<-ctx.Done()
			g.mu.Lock()
			g.timeouts++
			g.mu.Unlock()
			return nil, ctx.Err()
		}
	}
	n := 0
	task, err := (stubLease{&n}).SendMessage(ctx, name, input)
	task.ID = l.id
	return task, err
}

func (l latencyLease) Snapshot(ctx context.Context, p corgi.Progress, cancel bool) (*corgi.RemoteTask, error) {
	g := l.g
	g.mu.Lock()
	defer g.mu.Unlock()
	if cancel {
		g.cancels++
		if g.cancelled.IsZero() {
			g.cancelled = time.Now()
		}
		return &corgi.RemoteTask{ID: p.TaskID, State: "TASK_STATE_CANCELED"}, nil
	}
	if p.TaskID == g.cancelID {
		return &corgi.RemoteTask{ID: p.TaskID, State: "TASK_STATE_WORKING"}, nil
	}
	if g.queried.IsZero() {
		g.queried = time.Now()
	}
	n := 0
	task, err := (stubLease{&n}).SendMessage(ctx, p.Alias, nil)
	task.ID = p.TaskID
	return task, err
}

func measureCorgi(t *testing.T, mode string, drive latencyDriver) []time.Duration {
	f, src := newCorgiFlow(t)
	ctx, stop := context.WithTimeout(context.WithoutCancel(f.ctx), 90*time.Second)
	defer stop()
	f.ctx = ctx
	p := f.p
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// Each simultaneous operation needs its own project under corgi_capacity.
	project := func(name string) string {
		b, err := p.WorkspaceService.CreateWorkspace(ctx, name)
		check(err)
		for _, q := range []string{
			"INSERT INTO source_grants(source_id,workspace_id,role) VALUES($1,$2,'qa-author')",
			"INSERT INTO role_assignments(source_id,workspace_id,role,state) VALUES($1,$2,'qa-author','assigned')",
		} {
			_, err = p.DB.ExecContext(ctx, q, src, b.ID)
			check(err)
		}
		_, err = p.DB.ExecContext(ctx, `INSERT INTO corgi_links(workspace_id,source_id,parent_project_id,external_project_id,create_key,create_payload,project_id,status)
 VALUES($1,$2,'testing',$3,$4,'{}',$5,'available')`, b.ID, src, corgi.ExternalProjectID(b.ID), core.NewID(), "prj_"+name)
		check(err)
		return b.ID
	}
	enqueue := func(ws, name string) string {
		test, err := p.TestcaseService.CreateTest(ctx, ws, name, "")
		check(err)
		sess, _, err := p.TestcaseService.StartEditingSession(ctx, test.ID)
		check(err)
		sub, err := p.AuthorService.CreateAuthor(ctx, test.ID, sess.ID, "請把標題檢查寫進腳本。", sess.Draft.Revision)
		check(err)
		return sub.Run.ID
	}
	g := &latencyGateway{mode: mode, batch: map[string]bool{f.ws.ID: true}}
	dispatcher := func() *corgi.Dispatcher {
		d := p.corgiDispatcher()
		d.Runtime = g
		if mode == "silent" {
			d.SendTimeout = 300 * time.Millisecond
		}
		return d
	}
	seed := dispatcher()
	cancelRun, queryRun, resumeRun := enqueue(project("cancel"), "cancel"), enqueue(project("query"), "query"), enqueue(project("resume"), "resume")
	v, err := seed.Dispatch(ctx, cancelRun)
	check(err)
	g.cancelID = v.Progress.TaskID
	_, err = seed.Dispatch(ctx, queryRun)
	check(err)
	g.interrupt = true
	if _, err = seed.Dispatch(ctx, resumeRun); !errors.Is(err, errInterrupted) {
		t.Fatalf("prepare: %v", err)
	}
	g.interrupt = false
	g.sends = make(map[string]time.Time)
	var runs []string
	for i := range 10 {
		ws := f.ws.ID
		if i > 0 {
			ws = project(fmt.Sprintf("batch%d", i))
			g.batch[ws] = true
		}
		runs = append(runs, enqueue(ws, fmt.Sprint(i)))
	}
	requested := make(chan struct{})
	var intent time.Time
	g.first = func() error {
		intent = time.Now()
		_, err := p.RunService.Cancel(ctx, cancelRun)
		if err == nil {
			close(requested)
		}
		// The pool driver runs its own competing instance.
		if err == nil && mode == "dual" && drive == nil {
			err = dispatcher().Tick(ctx)
		}
		return err
	}
	// Make the prepared attempt stale and the existing query due at the same boundary.
	due := time.Now()
	_, err = p.DB.ExecContext(ctx, `UPDATE dispatch_attempts SET
 last_heartbeat_at=CASE WHEN run_id=$1 THEN now()-interval '30 seconds' ELSE last_heartbeat_at END,
 progress=CASE WHEN run_id=$2 THEN jsonb_set(progress,'{corgi,retryAt}',to_jsonb(now())) ELSE progress END
 WHERE run_id IN ($1,$2)`, resumeRun, queryRun)
	check(err)
	started := time.Now()
	label := "tick"
	var first, second time.Duration
	if drive != nil {
		label = "control"
		first, second, err = drive(ctx, latencyTrial{
			newDispatcher: dispatcher, runs: runs, cancelRun: cancelRun, queryRun: queryRun,
			requested: requested, dual: mode == "dual",
		})
		check(err)
	} else {
		d := dispatcher()
		tick := func() time.Duration {
			start := time.Now()
			check(d.Tick(ctx))
			return time.Since(start)
		}
		first = tick()
		time.Sleep(2 * time.Second)
		second = tick()
	}
	elapsed := time.Since(started)
	var waits []time.Duration
	done := 0
	for _, run := range runs {
		var id, phase string
		var created time.Time
		check(p.DB.QueryRowContext(ctx, `SELECT r.created_at,a.progress#>>'{corgi,messageId}',a.progress#>>'{corgi,phase}' FROM runs r JOIN dispatch_attempts a ON a.run_id=r.id WHERE r.id=$1`, run).Scan(&created, &id, &phase))
		sent, ok := g.sends[id]
		if !ok {
			t.Fatalf("missing send %s", id)
		}
		waits = append(waits, sent.Sub(created))
		if f.runState(t, run) == "succeeded" {
			done++
		}
		if mode == "429" && phase != "retry_wait" || mode == "silent" && phase != "unknown_result" {
			t.Errorf("unexpected %s phase %s", mode, phase)
		}
	}
	bStates := [3]string{f.runState(t, cancelRun), f.runState(t, queryRun), f.runState(t, resumeRun)}
	t.Logf("%s=%v next=%v elapsed=%v queue=%v cancel=%v query=%v recovery=%v A_success=%d B=[cancel query resume]%v resend=%d cancel_calls=%d failures=%d timeouts=%d",
		label, first, second, elapsed, waits, g.cancelled.Sub(intent), g.queried.Sub(due), g.recovered.Sub(due),
		done, bStates, g.retries, g.cancels, g.failures, g.timeouts)
	if len(g.sends) != 10 || g.retries != 0 || done+g.failures+g.timeouts != 10 {
		t.Fatal("unexpected batch results")
	}
	if g.cancels != 1 || g.queried.IsZero() || g.recovered.IsZero() || bStates != [3]string{"cancelling", "succeeded", "succeeded"} {
		t.Fatal("unexpected control results")
	}
	return waits
}
