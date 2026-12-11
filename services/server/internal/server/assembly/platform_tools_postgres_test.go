//go:build integration

package assembly

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	plandomain "github.com/whippet/whippet/services/server/internal/plan"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
)

func TestM10PostgresPlatformCandidateScopeAndReplay(t *testing.T) {
	for _, mode := range []string{"cancel", "complete", "stale_ref", "blocker", "omit_ref"} {
		t.Run(mode, func(t *testing.T) { m10PlatformCandidateFlow(t, mode) })
	}
}
func m10PlatformCandidateFlow(t *testing.T, mode string) {
	p, ctx, item, session, stage := m10PlanFixture(t)
	registry, err := toolregistry.Load()
	if err != nil {
		t.Fatal(err)
	}
	manifest, pin, files, err := author.LoadSkill(toolregistry.RepositoryFile("runtimes", "worker", "skills"), "usecase-planner", registry)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	d, s, err := testcase.RequireEditingDraft(ctx, tx, item.ID, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	input := author.EditingAuthorInput(s, d, "usecase-planner", []core.ChatMessage{{Role: "user", Content: "synthetic plan"}})
	input.SkillVersion = pin.Version
	input.Skills = []author.SkillSnapshot{pin}
	input.SkillFiles = author.SkillFileSnapshot{pin.ID: files}
	input.Platform = &author.AuthorPlatform{}
	input.Budget = &manifest.Budget
	input.Model = &manifest.Model
	input.ToolRegistryVersion = registry.Version
	input.ToolRegistrySHA256 = registry.SHA256
	input.AllowedTools = []string{"propose_plan", "read_plan", "catalog_get", "catalog_search"}
	run, err := p.AuthorService.EnqueueAuthorSnapshot(ctx, tx, d, input)
	if err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err = p.DB.ExecContext(ctx, `INSERT INTO managers(id,capacity) VALUES('m10-platform',1)`); err != nil {
		t.Fatal(err)
	}
	assignment, err := claimFixtureAssignment(ctx, p, "m10-platform", 1)
	if err != nil || assignment == nil {
		t.Fatalf("claim author: %v", err)
	}
	attempt := assignment.AttemptID
	if mode == "blocker" {
		files, e := rundomain.NewLocalArtifacts(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		p.WithRun(files)
		artifact, e := files.Save(run.ID, attempt, "author.json", strings.NewReader(`{"message":"請先補充角色，尚未建立 Plan。"}`))
		if e != nil {
			t.Fatal(e)
		}
		if e = p.RunService.SaveArtifact(ctx, artifact); e != nil {
			t.Fatal(e)
		}
		if e = completeFixtureAssignment(ctx, p, "m10-platform", run.ID, attempt, rundomain.Result{Status: "succeeded"}); e != nil {
			t.Fatal(e)
		}
		got, e := p.RunService.Run(ctx, run.ID)
		if e != nil || got.Status != "succeeded" {
			t.Fatal("blocker did not complete", e)
		}
		plan, e := p.PlanService.Plan(ctx, item.ID, session.ID)
		if e != nil || plan != nil {
			t.Fatal("blocker invented plan")
		}
		var count int
		if e = p.DB.QueryRowContext(ctx, `SELECT count(*) FROM messages WHERE run_id=$1 AND role='assistant'`, run.ID).Scan(&count); e != nil || count != 1 {
			t.Fatal("blocker conversation missing", e)
		}
		return
	}
	args, _ := json.Marshal(map[string]any{"stages": []plandomain.PlanStageInput{stage}})
	req := author.HarnessToolRequest{CallID: core.NewID(), Name: "propose_plan", Arguments: args}
	call := func(request author.HarnessToolRequest, allowed bool) (any, error) {
		return p.AuthorService.HarnessPlatform(ctx, "m10-platform", run.ID, attempt, request, registry, func() bool { return allowed })
	}
	if _, err := call(req, true); err == nil {
		t.Fatal("proposal accepted before Catalog search")
	}
	if _, err := call(author.HarnessToolRequest{CallID: core.NewID(), Name: "catalog_search", Arguments: json.RawMessage(`{"query":"","limit":10}`)}, true); err != nil {
		t.Fatal(err)
	}
	result, err := call(req, true)
	if err != nil {
		t.Fatal(err)
	}
	retry, err := call(req, true)
	var before, after any
	json.Unmarshal(result.(json.RawMessage), &before)
	if err == nil {
		json.Unmarshal(retry.(json.RawMessage), &after)
	}
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("retry changed candidate", err)
	}
	if _, err = call(req, false); err == nil {
		t.Fatal("epoch loss replay accepted")
	}
	changed := req
	changed.Arguments = json.RawMessage(`{"stages":[]}`)
	if _, err = call(changed, true); err == nil {
		t.Fatal("invalid proposal accepted")
	}
	var count int
	if err = p.DB.QueryRowContext(ctx, `SELECT count(*) FROM plan_candidates WHERE run_id=$1`, run.ID).Scan(&count); err != nil || count != 1 {
		t.Fatal("candidate count", count, err)
	}
	var proposed struct {
		CandidateRef string                      `json:"candidateRef"`
		Stages       []plandomain.PlanStageInput `json:"stages"`
	}
	json.Unmarshal(result.(json.RawMessage), &proposed)
	if !core.ValidID(proposed.CandidateRef) || proposed.Stages[0].ModuleTestID == "" {
		t.Fatal("candidate not canonical")
	}
	if mode != "cancel" {
		files, e := rundomain.NewLocalArtifacts(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		p.WithRun(files)
		if mode == "stale_ref" {
			req.CallID = core.NewID()
			if _, e = call(req, true); e != nil {
				t.Fatal(e)
			}
		}
		body := core.JSONText(map[string]any{"message": "canonical plan", "planCandidate": map[string]any{"candidateRef": proposed.CandidateRef}})
		if mode == "omit_ref" {
			body = `{"message":"omit saved candidate"}`
		}
		artifact, e := files.Save(run.ID, attempt, "author.json", strings.NewReader(body))
		if e != nil {
			t.Fatal(e)
		}
		if e = p.RunService.SaveArtifact(ctx, artifact); e != nil {
			t.Fatal(e)
		}
		if e = completeFixtureAssignment(ctx, p, "m10-platform", run.ID, attempt, rundomain.Result{Status: "succeeded"}); e != nil {
			t.Fatal(e)
		}
		completed, e := p.RunService.Run(ctx, run.ID)
		if e != nil {
			t.Fatal(e)
		}
		plan, e := p.PlanService.Plan(ctx, item.ID, session.ID)
		if e != nil {
			t.Fatal(e)
		}
		if mode == "complete" {
			if completed.Status != "succeeded" || plan == nil || plan.Status != "draft" || plan.Stages[0].ModuleTestID != proposed.Stages[0].ModuleTestID {
				t.Fatal("canonical plan not applied", completed.Status)
			}
		} else if completed.Status != "failed" || plan != nil {
			t.Fatal("old candidate became final")
		}
		return
	}
	if _, err = p.DB.ExecContext(ctx, `UPDATE runs SET status='cancelling' WHERE id=$1`, run.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = call(req, true); err == nil {
		t.Fatal("cancelled retry authorized")
	}
	if plan, err := p.PlanService.Plan(ctx, item.ID, session.ID); err != nil || plan != nil {
		t.Fatal("proposal applied before author completion", err)
	}
}

func TestM10PostgresPlatformNormalEnqueue(t *testing.T) {
	p, ctx, item, session, _ := m10PlanFixture(t)
	sub, err := p.AuthorService.CreateAuthor(ctx, item.ID, session.ID, "Plan the synthetic flow", session.Draft.Revision)
	if err != nil {
		t.Fatal(err)
	}
	var raw []byte
	if err = p.DB.QueryRowContext(ctx, `SELECT author_payload FROM runs WHERE id=$1`, sub.Run.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var input author.AuthorInput
	if json.Unmarshal(raw, &input) != nil || input.SkillID != "usecase-planner" || input.Platform == nil || input.Platform.Module != nil {
		t.Fatal("planner routing")
	}
	registry, err := toolregistry.Load()
	if err != nil || author.ValidateToolSnapshot(input, registry, "propose_plan") != nil {
		t.Fatal("normal enqueue missing raw registry snapshot", err)
	}
	if _, err = p.AuthorService.CreateAuthor(ctx, item.ID, session.ID, "duplicate", session.Draft.Revision); err == nil {
		t.Fatal("active duplicate queued")
	}
	slug := "author-module"
	module, err := p.TestcaseService.CreatePlatformTest(ctx, item.WorkspaceID, "module", "", "module", &slug)
	if err != nil {
		t.Fatal(err)
	}
	editing, _, err := p.TestcaseService.StartEditingSession(ctx, module.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.AuthorService.CreateAuthor(ctx, module.ID, editing.ID, "build module", editing.Draft.Revision); err == nil {
		t.Fatal("Module self-test without confirmed scope allowed")
	}
}
