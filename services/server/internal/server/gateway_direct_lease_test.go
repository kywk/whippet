package server

import (
	"context"
	"testing"
	"time"

	"github.com/whippet/whippet/services/server/internal/agentgateway"
)

func TestDirectAuthorLeaseCancellation(t *testing.T) {
	key := agentgateway.Lease{AttemptID: "test-attempt", Version: 1}
	for _, reason := range []string{"cancel", "expiry"} {
		t.Run(reason, func(t *testing.T) {
			var leases directAuthorLeases
			leases.renew(key, time.Now().Add(time.Minute))
			ctx, done, err := leases.modelContext(context.Background(), key)
			if err != nil {
				t.Fatal(err)
			}
			defer done()
			if reason == "cancel" {
				leases.stop(key)
			} else {
				leases.renew(key, time.Now().Add(-time.Second))
			}
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
				t.Fatal("provider context remained active")
			}
			if reason == "expiry" {
				leases.renew(key, time.Now().Add(time.Minute))
			}
			if _, _, err := leases.modelContext(context.Background(), key); err == nil {
				t.Fatal("accepted stale lease")
			}
		})
	}
}
