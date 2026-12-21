package corgi

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestSchedulerIsolation(t *testing.T) {
	for _, slots := range []int{1, 2, 4} {
		t.Run(fmt.Sprint(slots), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			s := scheduler{ctx: ctx, wake: make(chan struct{}, 1)}
			exited := make(chan struct{})
			defer func() { cancel(); <-exited; s.wg.Wait() }()
			var jobs []job
			for i := 0; i < 10; i++ {
				jobs = append(jobs, job{sendLane, fmt.Sprint(i)})
			}
			controls := []job{{queryLane, "q"}, {cancelLane, "c"}, {timeoutLane, "t"}, {stopLane, "s"}}
			started := make(chan job, 20)
			ready := make(chan struct{})
			scan := func() ([]job, time.Duration, error) {
				select {
				case <-ready:
					return append(jobs, controls...), time.Second, nil
				default:
					return jobs, time.Second, nil
				}
			}
			execute := func(j job) error { started <- j; <-ctx.Done(); return nil }
			go func() { defer close(exited); s.loop(slots, scan, execute) }()
			next := func() job {
				select {
				case j := <-started:
					return j
				case <-ctx.Done():
					t.Fatal("blocked lane")
					return job{}
				}
			}
			for i := 0; i < slots; i++ {
				if j := next(); j.lane != sendLane {
					t.Fatal(j)
				}
			}
			// A duplicate hint must not schedule a second copy of any active job.
			close(ready)
			for i := 0; i < 10; i++ {
				s.signal()
			}
			seen := map[job]bool{}
			for range controls {
				j := next()
				if j.lane == sendLane || seen[j] {
					t.Fatal(j)
				}
				seen[j] = true
			}
		})
	}
}
