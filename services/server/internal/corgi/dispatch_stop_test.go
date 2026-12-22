package corgi

import (
	"testing"
	"time"

	sdk "github.com/whippet/corgi/sdks/go"
)

func TestStopRequiresIndependentBinding(t *testing.T) {
	e := map[string]any{"taskId": "t", "attemptId": "a", "nodeId": "n", "canceledAtMs": 1.0, "stoppedAtMs": 2.0, "releasedAtMs": 3.0}
	task := sdk.Object{"id": "t", "status": map[string]any{"state": "TASK_STATE_CANCELED"}, "metadata": map[string]any{sdk.StopURI: e}}
	p := Progress{TaskID: "t"}
	if _, reason := checkStop(task, p); reason != "corgi_stop_unbound" {
		t.Fatal(reason)
	}
	p.Binding = &ExecutionBinding{"a", "n"}
	if got, _ := checkStop(task, p); got.Released != 3 {
		t.Fatal(got)
	}
	for _, tc := range []struct {
		k string
		v any
	}{
		{"taskId", "other"}, {"attemptId", "other"}, {"nodeId", "other"}, {"canceledAtMs", 0.0}, {"stoppedAtMs", nil}, {"stoppedAtMs", 1.5}, {"stoppedAtMs", 4.0}, {"releasedAtMs", float64(time.Now().Add(time.Hour).UnixMilli())},
	} {
		old := e[tc.k]
		e[tc.k] = tc.v
		if got, _ := checkStop(task, p); got.Released != 0 {
			t.Fatal(tc)
		}
		e[tc.k] = old
	}
	task["id"] = "other"
	if _, reason := checkStop(task, p); reason != "corgi_stop_mismatch" {
		t.Fatal(reason)
	}
}
