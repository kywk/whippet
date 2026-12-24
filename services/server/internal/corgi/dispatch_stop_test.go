package corgi

import (
	"encoding/json"
	"testing"
	"time"

	sdk "github.com/kywk/corgi/sdks/go"
)

func TestStopRequiresIndependentBinding(t *testing.T) {
	e := map[string]any{"taskId": "t", "attemptId": "a", "agentId": "n", "canceledAtMs": 1.0, "stoppedAtMs": 2.0, "releasedAtMs": 3.0}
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
		{"taskId", "other"}, {"attemptId", "other"}, {"agentId", "other"}, {"canceledAtMs", 0.0}, {"stoppedAtMs", nil}, {"stoppedAtMs", 1.5}, {"stoppedAtMs", 4.0}, {"releasedAtMs", float64(time.Now().Add(time.Hour).UnixMilli())},
	} {
		old := e[tc.k]
		e[tc.k] = tc.v
		if got, _ := checkStop(task, p); got.Released != 0 {
			t.Fatal(tc)
		}
		e[tc.k] = old
	}
	delete(e, "agentId")
	e["nodeId"] = "n"
	if got, reason := checkStop(task, p); got.Released != 0 || reason != "corgi_stop_mismatch" {
		t.Fatal("legacy gateway evidence accepted", got, reason)
	}
	task["id"] = "other"
	if _, reason := checkStop(task, p); reason != "corgi_stop_mismatch" {
		t.Fatal(reason)
	}
}

func TestStoredNodeIDContract(t *testing.T) {
	var p Progress
	if err := json.Unmarshal([]byte(`{"binding":{"attemptId":"a","nodeId":"n"},"executor":{"attemptId":"b","nodeId":"m","verified":true}}`), &p); err != nil || p.Binding == nil || p.Binding.NodeID != "n" || p.Executor.NodeID != "m" {
		t.Fatal("stored identity lost", err)
	}
	for _, x := range []any{p.Binding, p.Executor} {
		raw, err := json.Marshal(x)
		var fields map[string]any
		if err != nil || json.Unmarshal(raw, &fields) != nil || fields["nodeId"] == nil || fields["agentId"] != nil {
			t.Fatal(string(raw), err)
		}
	}
}
