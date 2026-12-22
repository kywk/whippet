package corgi

import (
	"strings"
	"time"
)

const StopURI = "https://corgi.internal/ext/stop/v1"

// ConfirmedStop checks a Task fetched from a trusted Gateway against the expected execution.
func ConfirmedStop(task Object, taskID, attemptID, nodeID string) bool {
	status, _ := task["status"].(map[string]any)
	metadata, _ := task["metadata"].(map[string]any)
	e, _ := metadata[StopURI].(map[string]any)
	if status["state"] != "TASK_STATE_CANCELED" || task["id"] != taskID {
		return false
	}
	for key, want := range map[string]string{"taskId": taskID, "attemptId": attemptID, "nodeId": nodeID} {
		if strings.TrimSpace(want) == "" || e[key] != want {
			return false
		}
	}
	var prev float64
	for _, key := range []string{"canceledAtMs", "stoppedAtMs", "releasedAtMs"} {
		v, ok := e[key].(float64)
		if !ok || v <= 0 || v < prev || float64(int64(v)) != v {
			return false
		}
		prev = v
	}
	return prev <= float64(time.Now().UnixMilli())
}
