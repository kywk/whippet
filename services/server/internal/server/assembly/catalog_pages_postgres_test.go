//go:build integration

package assembly

import (
	"encoding/base64"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/testcase"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
)

func TestM102CatalogPages(t *testing.T) {
	p, ctx, item, session, _ := m10PlanFixture(t)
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
	input.AllowedTools = []string{"propose_plan", "read_plan", "catalog_get", "catalog_search", "catalog_next_page"}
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

	// Add another published Module without changing immutable source metadata.
	slug := "setup-second"
	module, err := p.TestcaseService.CreatePlatformTest(ctx, item.WorkspaceID, "setup-second", "", "module", &slug)
	if err != nil {
		t.Fatal(err)
	}
	metadata := testcase.Module{Slug: slug, ModuleKind: "setup", ExportName: "prepare", Harness: m10BundleSpec}
	version := core.NewID()
	if _, err = p.DB.ExecContext(ctx, `INSERT INTO test_versions(description,background_summary,id,test_id,version,script,timeout_ms,workspace_settings,module,script_origin) VALUES('Fixture version','Fixture background',$1,$2,1,$3,60000,'{}',$4,'manual')`, version, module.ID, m10BundleModule, core.JSONText(metadata)); err != nil {
		t.Fatal(err)
	}
	if _, err = p.DB.ExecContext(ctx, `UPDATE tests SET published_version_id=$2 WHERE id=$1`, module.ID, version); err != nil {
		t.Fatal(err)
	}
	call := func(name string, args any, callID, runID, attemptID string, allowed bool) (json.RawMessage, error) {
		result, err := p.AuthorService.HarnessPlatform(ctx, "m10-platform", runID, attemptID, author.HarnessToolRequest{CallID: callID, Name: name, Arguments: json.RawMessage(core.JSONText(args))}, registry, func() bool { return allowed })
		if err != nil {
			return nil, err
		}
		return result.(json.RawMessage), nil
	}
	first, err := call("catalog_search", map[string]any{"query": "setup", "limit": 1}, core.NewID(), run.ID, attempt, true)
	if err != nil {
		t.Fatal(err)
	}
	var page struct {
		Items []json.RawMessage `json:"items"`
		Next  *string           `json:"nextCursor"`
	}
	if json.Unmarshal(first, &page) != nil || len(page.Items) != 1 || page.Next == nil {
		t.Fatal("first page missing")
	}
	cursor := *page.Next
	args := map[string]any{"cursor": cursor, "limit": 1}
	callID := core.NewID()
	second, err := call("catalog_next_page", args, callID, run.ID, attempt, true)
	if err != nil {
		t.Fatal(err)
	}
	if json.Unmarshal(second, &page) != nil || len(page.Items) != 1 || page.Next != nil {
		t.Fatal("second page incorrect")
	}
	retry, err := call("catalog_next_page", args, callID, run.ID, attempt, true)
	var a, b any
	json.Unmarshal(second, &a)
	json.Unmarshal(retry, &b)
	if err != nil || !reflect.DeepEqual(a, b) {
		t.Fatal("replay changed")
	}
	if _, err = call("catalog_next_page", args, core.NewID(), run.ID, attempt, true); err != nil {
		t.Fatal("issued cursor reread rejected", err)
	}
	for _, bad := range []struct {
		name         string
		args         any
		run, attempt string
		allowed      bool
	}{
		{"extra_search_cursor", map[string]any{"query": "setup", "limit": 1, "cursor": nil}, run.ID, attempt, true},
		{"cross_run", args, core.NewID(), attempt, true},
		{"cross_attempt", args, run.ID, core.NewID(), true},
		{"epoch", args, run.ID, attempt, false},
		{"empty", map[string]any{"cursor": "", "limit": 1}, run.ID, attempt, true},
		{"forged", map[string]any{"cursor": base64.RawURLEncoding.EncodeToString([]byte(core.JSONText(catalogToolCursor{Workspace: item.WorkspaceID, Query: "other", After: module.ID}))), "limit": 1}, run.ID, attempt, true},
		{"cross_workspace", map[string]any{"cursor": base64.RawURLEncoding.EncodeToString([]byte(core.JSONText(catalogToolCursor{Workspace: core.NewID(), Query: "setup", After: module.ID}))), "limit": 1}, run.ID, attempt, true},
	} {
		t.Run(bad.name, func(t *testing.T) {
			name := "catalog_next_page"
			if bad.name == "extra_search_cursor" {
				name = "catalog_search"
			}
			if _, err := call(name, bad.args, core.NewID(), bad.run, bad.attempt, bad.allowed); err == nil {
				t.Fatal("rejected request accepted")
			}
		})
	}
	// Exercise issuance independently of active-attempt authorization.
	newAttempt := core.NewID()
	if _, err = p.DB.ExecContext(ctx, `UPDATE runs SET attempt_id=$2 WHERE id=$1`, run.ID, newAttempt); err != nil {
		t.Fatal(err)
	}
	if _, err = call("catalog_next_page", args, core.NewID(), run.ID, newAttempt, true); err == nil {
		t.Fatal("new active attempt reused prior issuance")
	}
	if _, err = p.DB.ExecContext(ctx, `UPDATE runs SET attempt_id=$2 WHERE id=$1`, run.ID, attempt); err != nil {
		t.Fatal(err)
	}
	if _, err = p.DB.ExecContext(ctx, `UPDATE runs SET status='cancelled' WHERE id=$1`, run.ID); err != nil {
		t.Fatal(err)
	}
	otherTx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	other, err := p.AuthorService.EnqueueAuthorSnapshot(ctx, otherTx, d, input)
	if err != nil {
		otherTx.Rollback()
		t.Fatal(err)
	}
	if err = otherTx.Commit(); err != nil {
		t.Fatal(err)
	}
	otherAttempt := core.NewID()
	if _, err = p.DB.ExecContext(ctx, `UPDATE runs SET status='running',manager_id='m10-platform',attempt_id=$2,slot_released=false WHERE id=$1`, other.ID, otherAttempt); err != nil {
		t.Fatal(err)
	}
	if _, err = call("catalog_next_page", args, core.NewID(), other.ID, otherAttempt, true); err == nil {
		t.Fatal("other active Run reused issuance")
	}
	if _, err = p.DB.ExecContext(ctx, `UPDATE runs SET status='cancelled' WHERE id=$1`, other.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = p.DB.ExecContext(ctx, `UPDATE runs SET status='running' WHERE id=$1`, run.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = call("catalog_next_page", map[string]any{"cursor": cursor, "limit": 2}, callID, run.ID, attempt, true); err == nil {
		t.Fatal("changed body replay accepted")
	}
	// All persisted top-level cursor producers belong to the two catalog operations
	// above. Model-controlled data remains nested and cannot mint such a field.
	get, err := call("catalog_get", map[string]any{"moduleVersionId": version}, core.NewID(), run.ID, attempt, true)
	if err != nil {
		t.Fatal(err)
	}
	var object map[string]json.RawMessage
	json.Unmarshal(get, &object)
	if _, ok := object["nextCursor"]; ok {
		t.Fatal("non-catalog producer minted cursor")
	}
	if _, err = p.DB.ExecContext(ctx, `UPDATE runs SET status='cancelled' WHERE id=$1`, run.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = call("catalog_next_page", args, callID, run.ID, attempt, true); err == nil {
		t.Fatal("cancelled replay accepted")
	}
}
