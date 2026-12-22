package corgi

import "testing"

func TestConfirmedStop(t *testing.T) {
	e := map[string]any{"taskId": "t", "attemptId": "a", "nodeId": "n", "canceledAtMs": 1.0}
	task := Object{"id": "t", "status": map[string]any{"state": "TASK_STATE_CANCELED"}, "metadata": map[string]any{StopURI: e}}
	check := func() bool { return ConfirmedStop(task, "t", "a", "n") }
	if check() {
		t.Fatal("cancel alone")
	}
	e["stoppedAtMs"] = 3.0
	if check() {
		t.Fatal("exit alone")
	}
	e["releasedAtMs"] = 2.0
	if check() {
		t.Fatal("reversed")
	}
	e["releasedAtMs"] = 4.0
	if !check() || ConfirmedStop(task, "t", "wrong", "n") || ConfirmedStop(task, "t", "a", "wrong") {
		t.Fatal("binding")
	}
}
