//go:build integration

package assembly

import (
	"encoding/json"
	"testing"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
)

func TestM10PostgresNormalAuthorSnapshots(t *testing.T) {
	m10SkillRoot(t)
	p, ctx := workspaceTestDB(t)
	ctx = withActor(ctx, platformActor{user: access.PresentUser(access.DevelopmentAdmin, "Super Admin", core.SuperAdmin)})

	w, err := managedAuthorTestWorkspace(t, ctx, p, "snapshot")
	if err != nil {
		t.Fatal(err)
	}
	item, err := p.TestcaseService.CreateTest(ctx, w.ID, "test", "")
	if err != nil {
		t.Fatal(err)
	}
	s, _, err := p.TestcaseService.StartEditingSession(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	submission, err := p.AuthorService.CreateAuthor(ctx, item.ID, s.ID, "describe", s.Draft.Revision)
	if err != nil {
		t.Fatal(err)
	}
	var raw []byte
	var timeout int
	if err = p.DB.QueryRowContext(ctx, `SELECT author_payload,timeout_ms FROM runs WHERE id=$1`, submission.Run.ID).Scan(&raw, &timeout); err != nil {
		t.Fatal(err)
	}
	var input author.AuthorInput
	if err = json.Unmarshal(raw, &input); err != nil {
		t.Fatal(err)
	}
	if len(input.Skills) != 2 || input.Budget == nil || timeout != input.Budget.MaxDurationMS || input.ToolRegistrySHA256 == "" || author.HasBrowserTools(&input) {
		t.Fatal("normal enqueue snapshot or scope incorrect")
	}
	registry, err := toolregistry.Load()
	if err != nil {
		t.Fatal(err)
	}
	if err = author.ValidateToolSnapshot(input, registry, "read_conversation_history"); err != nil {
		t.Fatal(err)
	}
	workspace, err := p.AuthorService.CreateWorkspaceAuthor(ctx, w.ID, "plan", w.Revision, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err = p.DB.QueryRowContext(ctx, `SELECT author_payload FROM runs WHERE id=$1`, workspace.Run.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	input = author.AuthorInput{}
	if err = json.Unmarshal(raw, &input); err != nil {
		t.Fatal(err)
	}
	if len(input.Skills) != 1 || input.Skills[0].ID != "workspace-author" || author.HasBrowserTools(&input) {
		t.Fatal("workspace snapshot incorrect")
	}
}
