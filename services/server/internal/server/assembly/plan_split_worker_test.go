//go:build integration && workerbridge

package assembly

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
)

func TestStageSplitRealWorkerBudget(t *testing.T) {
	for _, engine := range []string{"builtin", "vercel"} {
		t.Run(engine, func(t *testing.T) {
			p, ctx, item, _, plan, request := splitFixture(t)
			setFixtureEngine(t, p, ctx, item.WorkspaceID, engine)
			plan, err := p.PlanService.SplitPlanStage(ctx, plan.ID, "work", request)
			if err != nil {
				t.Fatal(err)
			}
			plan, err = p.PlanService.ConfirmPlanThrough(ctx, plan.ID, plan.Revision, "work-a")
			if err != nil {
				t.Fatal(err)
			}
			if err = p.Nodes.RegisterManager(ctx, "split-worker", 1); err != nil {
				t.Fatal(err)
			}
			a, err := claimFixtureAssignment(ctx, p, "split-worker", 1)
			if err != nil || a == nil || a.Author == nil || a.Author.Runtime.Engine != engine {
				t.Fatal("worker assignment", err)
			}
			input := bridgeWorkerInput(a)
			cmd := exec.Command("node", toolregistry.RepositoryFile("scripts", "test", "worker-bridge", "stage-split.mjs"))
			cmd.Env = bridgeWorkerEnv()
			cmd.Stdin = strings.NewReader(core.JSONText(input))
			raw, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("synthetic Worker: %s", raw)
			}
			var output map[string]any
			if json.Unmarshal(raw, &output) != nil || output["requestValidation"] != true {
				t.Fatal("guarded output")
			}
		})
	}
}
