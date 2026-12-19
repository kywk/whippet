//go:build integration && rf07

package assembly

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

// TestRF07PoolTrial reuses the sequential experiment's fixtures and verdicts.
// Only A has new work. The fixture IDs are in enqueue order, not a general
// multi-workspace scheduler. B has one due query and one prepared recovery.
func TestRF07PoolTrial(t *testing.T) {
	for _, slots := range []int{1, 2, 4} {
		t.Run(fmt.Sprintf("slots%d", slots), func(t *testing.T) {
			runLatencyMatrix(t, func(ctx context.Context, trial latencyTrial) (time.Duration, time.Duration, error) {
				return trial.runPool(ctx, slots)
			})
		})
	}
}

// runPool returns the first two control pass durations (excluding the
// production two-second pause). Send completion never gates a control pass.
func (trial latencyTrial) runPool(parent context.Context, slots int) (time.Duration, time.Duration, error) {
	ctx, stop := context.WithCancel(parent)
	var workers sync.WaitGroup
	defer func() {
		stop()
		workers.Wait()
	}()

	// Each instance sees the same pending IDs and has its own capacity.
	// Only Dispatcher.prepare's database transaction arbitrates between them.
	instances := 1
	if trial.dual {
		instances = 2
	}
	start := make(chan struct{})
	results := make(chan error, instances*len(trial.runs))
	for range instances {
		d := trial.newDispatcher()
		jobs := make(chan string)
		workers.Add(1)
		go func() {
			defer workers.Done()
			defer close(jobs)
			<-start
			for _, id := range trial.runs {
				select {
				case <-ctx.Done():
					return
				case jobs <- id:
				}
			}
		}()
		for range slots {
			workers.Add(1)
			go func() {
				defer workers.Done()
				for id := range jobs {
					if ctx.Err() != nil {
						return
					}
					_, err := d.Dispatch(ctx, id)
					results <- err
				}
			}()
		}
	}
	control := trial.newDispatcher()
	begin := time.Now()
	close(start)
	_, err := control.Query(ctx, trial.queryRun)
	if err != nil {
		return 0, 0, err
	}
	// The seed Dispatcher was discarded after prepare. Race a second
	// recovery scan against the new instance on the same persisted attempt.
	if trial.dual {
		peer := trial.newDispatcher()
		recovered := make(chan error, 1)
		go func() { recovered <- peer.ResumeStale(ctx) }()
		err = errors.Join(control.ResumeStale(ctx), <-recovered)
	} else {
		err = control.ResumeStale(ctx)
	}
	first := time.Since(begin)
	if err != nil {
		return first, 0, err
	}

	next := time.NewTimer(2 * time.Second)
	defer next.Stop()
	remaining := instances * len(trial.runs)
	var second time.Duration
	cancelled := false
	for remaining > 0 || !cancelled {
		select {
		case <-ctx.Done():
			return first, second, ctx.Err()
		case err := <-results:
			if err != nil {
				return first, second, err
			}
			remaining--
		case <-next.C:
			select {
			case <-trial.requested:
				begin = time.Now()
				_, err := control.Cancel(ctx, trial.cancelRun, "run_cancelled")
				second = time.Since(begin)
				if err != nil {
					return first, second, err
				}
				cancelled = true
			default:
				if remaining == 0 {
					return first, second, errors.New("no cancellation request after dispatch")
				}
				next.Reset(2 * time.Second)
			}
		}
	}
	return first, second, nil
}
