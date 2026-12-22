package corgi

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/lib/pq"
)

// NotifyRun wakes dispatchers after the caller's transaction commits.
// Workflow producers may call it repeatedly. The Run remains authoritative.
func NotifyRun(ctx context.Context, tx *sql.Tx, runID string) error {
	_, err := tx.ExecContext(ctx, `SELECT pg_notify('whippet_corgi','') FROM agent_dispatches
 WHERE run_id=$1 AND source_kind='corgi'`, runID)
	return err
}

// Notifications are hints. All decisions, including takeover, use committed rows.
type scheduler struct {
	ctx     context.Context
	d       *Dispatcher
	log     *slog.Logger
	wake    chan struct{}
	wg      sync.WaitGroup
	mu      sync.Mutex
	streams map[string]context.CancelFunc
}

func (s *scheduler) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *scheduler) report(err error) {
	if err != nil && s.ctx.Err() == nil && !errors.Is(err, ErrLeaseLost) && s.log != nil {
		s.log.Warn("corgi dispatch", "err", err)
	}
}

// Run owns the worker lifetime. No pending queue lives in the process.
func (d Dispatcher) Run(ctx context.Context, dsn string, log *slog.Logger) {
	s := &scheduler{ctx: ctx, d: &d, log: log, wake: make(chan struct{}, 1), streams: make(map[string]context.CancelFunc)}
	d.scheduler = s
	defer s.wg.Wait()
	if dsn != "" {
		listener := pq.NewListener(dsn, time.Second, 10*time.Second, nil)
		defer listener.Close()
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			if err := listener.Listen("whippet_corgi"); err != nil {
				s.report(err)
				return
			}
			s.signal()
			for {
				select {
				case <-ctx.Done():
					return
				case _, ok := <-listener.Notify:
					if !ok {
						return
					}
					s.signal()
				}
			}
		}()
	}
	s.loop(sendSlots(d.SendSlots), s.scan, s.execute)
}

func sendSlots(n int) int {
	switch n {
	case 1, 2, 4:
		return n
	}
	return 2
}

type job struct{ lane, key string }

const (
	sendLane    = "send"
	queryLane   = "query"
	cancelLane  = "cancel"
	timeoutLane = "timeout"
	stopLane    = "stop"
)

// Each lane has reserved capacity. Never wait for a slot while scanning.
func (s *scheduler) loop(slots int, scan func() ([]job, time.Duration, error), execute func(job) error) {
	free := map[string]int{sendLane: slots, queryLane: 2, cancelLane: 2, timeoutLane: 2, stopLane: 2}
	active := map[job]bool{}
	done := make(chan job)
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-timer.C:
		case <-s.wake:
		case j := <-done:
			delete(active, j)
			free[j.lane]++
		}
		if s.ctx.Err() != nil {
			return
		}
		started := time.Now()
		jobs, delay, err := scan()
		s.report(err)
		timer.Reset(max(time.Millisecond, delay-time.Since(started)))
		for _, j := range jobs {
			if active[j] || free[j.lane] == 0 {
				continue
			}
			active[j] = true
			free[j.lane]--
			s.wg.Add(1)
			go func() {
				defer s.wg.Done()
				if err := execute(j); err != nil {
					s.report(err)
					select {
					case <-s.ctx.Done():
						return
					case <-time.After(time.Second):
					}
				}
				select {
				case done <- j:
				case <-s.ctx.Done():
				}
			}()
		}
	}
}

// One head per workspace. Least recently served first, including across
// replicas. The unique open project index in prepare arbitrates concurrent wins.
const headsSQL = `WITH heads AS (
 SELECT DISTINCT ON (d.workspace_id) r.id,d.workspace_id,r.queue_seq
 FROM runs r JOIN agent_dispatches d ON d.run_id=r.id
 WHERE d.source_kind='corgi' AND d.execution='managed' AND r.kind='author' AND r.status='queued'
 AND NOT EXISTS(SELECT FROM dispatch_attempts a WHERE a.run_id=r.id)
 AND NOT EXISTS(SELECT FROM dispatch_attempts a JOIN agent_dispatches busy ON busy.run_id=a.run_id
 WHERE a.corgi_operation_key IS NOT NULL AND a.state<>'closed' AND busy.workspace_id=d.workspace_id AND busy.source_id=d.source_id)
 ORDER BY d.workspace_id,r.queue_seq)
 SELECT h.id FROM heads h ORDER BY
 (SELECT max(r.started_at) FROM runs r JOIN agent_dispatches d ON d.run_id=r.id
 WHERE d.workspace_id=h.workspace_id AND d.source_kind='corgi') NULLS FIRST,h.queue_seq LIMIT 8`

const dueSQL = `WITH pending AS (
 SELECT attempt_id, CASE
 WHEN state='cancelling' THEN 'cancel'
 WHEN deadline_at<=now() THEN 'timeout'
 WHEN remote_task_id IS NULL AND progress#>>'{corgi,phase}' IN ('prepared','retry_wait')
 AND progress#>>'{corgi,exposed}' IS DISTINCT FROM 'true' THEN 'send'
 ELSE 'query' END lane,
 greatest(lease_expires_at, least(corgi_due, CASE WHEN state<>'cancelling' THEN deadline_at END)) ready
 FROM dispatch_attempts WHERE corgi_operation_key IS NOT NULL AND state IN ('leased','running','cancelling')
 AND progress#>>'{corgi,phase}' IS DISTINCT FROM 'reconciling'
 ), ranked AS (
 SELECT *,row_number() OVER(PARTITION BY lane ORDER BY ready,attempt_id) n FROM pending WHERE ready<=now())
 SELECT lane,attempt_id::text,0::float8 FROM ranked WHERE n<=8
 UNION ALL SELECT 'timer','',extract(epoch FROM min(ready)-now())::float8 FROM pending
 WHERE ready>now() HAVING count(*)>0`

func (s *scheduler) scan() ([]job, time.Duration, error) {
	delay := time.Second
	var jobs []job
	rows, err := s.d.DB.QueryContext(s.ctx, dueSQL)
	if err != nil {
		return nil, delay, err
	}
	defer rows.Close()
	for rows.Next() {
		var j job
		var secs float64
		if err := rows.Scan(&j.lane, &j.key, &secs); err != nil {
			return nil, delay, err
		}
		if j.lane == "timer" {
			delay = min(delay, time.Duration(secs*float64(time.Second)))
			continue
		}
		jobs = append(jobs, j)
	}
	if err := rows.Err(); err != nil {
		return nil, delay, err
	}
	stops, err := s.d.ids(s.ctx, stopSQL)
	if err != nil {
		return jobs, delay, err
	}
	for _, id := range stops {
		jobs = append(jobs, job{stopLane, id})
	}
	heads, err := s.d.ids(s.ctx, headsSQL)
	for _, id := range heads {
		jobs = append(jobs, job{sendLane, "new:" + id})
	}
	return jobs, delay, err
}

func (s *scheduler) execute(j job) error {
	var v AttemptView
	var err error
	switch {
	case j.lane == stopLane:
		run, reason, _ := strings.Cut(j.key, "|")
		v, err = s.d.Cancel(s.ctx, run, reason)
	case strings.HasPrefix(j.key, "new:"):
		v, err = s.d.Dispatch(s.ctx, strings.TrimPrefix(j.key, "new:"))
	default:
		v, err = s.d.advance(s.ctx, j.key)
	}
	if v.State == "cancelling" || v.State == "closed" || v.State == "collecting" || v.State == "reconciling" {
		s.mu.Lock()
		if cancel := s.streams[v.AttemptID]; cancel != nil {
			cancel()
		}
		s.mu.Unlock()
	}
	return err
}

// Bound subscriptions independently of RPC workers. A disconnected or
// unsupported stream falls back to the persisted due time.
func (s *scheduler) watch(a attemptRow) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.streams[a.ID] != nil || len(s.streams) >= 32 {
		return
	}
	ctx, cancel := context.WithTimeout(s.ctx, time.Minute)
	s.streams[a.ID] = cancel
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer cancel()
		defer func() { s.mu.Lock(); delete(s.streams, a.ID); s.mu.Unlock() }()
		lease, err := s.d.Runtime.Acquire(ctx, a.Workspace, a.P)
		r, ok := lease.(RecoveryLease)
		if err != nil || !ok {
			return
		}
		if supported, err := r.SupportsRecovery(ctx); err != nil || !supported {
			return
		}
		stream, err := r.SubscribeToTask(ctx, a.P.TaskID)
		if err != nil {
			return
		}
		defer stream.Close()
		for {
			if _, err := stream.Next(); err != nil {
				return
			}
			// Never apply stream data. Only expedite GET for this exact open task.
			res, err := s.d.DB.ExecContext(ctx, `UPDATE dispatch_attempts SET corgi_due=now()
    WHERE attempt_id=$1 AND remote_task_id=$2 AND state='running' AND corgi_due>now()`, a.ID, a.P.TaskID)
			if err != nil {
				return
			}
			if n, _ := res.RowsAffected(); n > 0 {
				s.signal()
			}
		}
	}()
}
