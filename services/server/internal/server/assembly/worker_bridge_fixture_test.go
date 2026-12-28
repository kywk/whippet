//go:build integration && workerbridge

package assembly

import (
	"os"
	"runtime"
	"testing"

	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
)

// bridgeWorkerInput is the input.json a Manager writes for a gateway author Run.
func bridgeWorkerInput(a *rundomain.Assignment) map[string]any {
	return map[string]any{"kind": "author", "runId": a.ID, "attemptId": a.AttemptID, "script": a.Script, "timeoutMs": a.TimeoutMS,
		"workspaceId": a.WorkspaceID, "testId": a.TestID, "workspaceContext": a.WorkspaceContext, "scriptOrigin": a.ScriptOrigin,
		"author": a.Author, "agentGateway": true}
}

// bridgeWorkerEnv never passes provider keys or user model configuration to Node.
func bridgeWorkerEnv() []string {
	env := []string{"WHIPPET_SKILLS_PATH=" + toolregistry.RepositoryFile("runtimes", "worker", "skills")}
	for _, name := range []string{"PATH", "HOME", "TMPDIR", "PLAYWRIGHT_BROWSERS_PATH"} {
		if value := os.Getenv(name); value != "" {
			env = append(env, name+"="+value)
		}
	}
	return env
}

// Module self-tests need the Linux network isolation of the Worker image.
func requireRealSelfTest(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("real Module self-tests require Linux network isolation")
	}
}

// selfTestMode runs the pinned browser where isolation exists, else a synthetic result.
func selfTestMode() string {
	if runtime.GOOS == "linux" {
		return "real"
	}
	return "synthetic"
}
