//go:build integration && m12module && m12moduleui

package assembly

import (
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
)

func TestModuleCheckpointPostgresUI(t *testing.T) {
	f := setupModuleCheckpoint(t, "builtin")
	r := f.finish(t, f.worker(t, true), "succeeded")
	if r.Status != "succeeded" || r.AuthorPartial == nil {
		t.Fatal("fixture partial")
	}
	if err := f.p.managerWork().ReleaseSlots(f.ctx, "module-checkpoint", nil); err != nil {
		t.Fatal(err)
	}
	s, err := f.p.TestcaseService.EditingSession(f.ctx, f.item.ID, f.session.ID)
	if err != nil {
		t.Fatal(err)
	}
	dsn := fixtureDatabaseURL(t, f.ctx, f.p)
	binary, out := os.Getenv("WHIPPET_M12_MODULE_UI_SERVER"), os.Getenv("WHIPPET_M12_MODULE_UI_OUT")
	if binary == "" || out == "" {
		t.Fatal("explicit candidate Server and evidence directory required")
	}
	command := exec.CommandContext(f.ctx, "node", toolregistry.RepositoryFile("scripts", "test", "m12-module-checkpoint-ui.mjs"), binary, out)
	command.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "TEST_DATABASE_URL=" + dsn}
	command.Stdin = strings.NewReader(core.JSONText(map[string]any{"testId": f.item.ID, "sessionId": s.ID, "sourceRunId": r.ID, "revision": s.Draft.Revision, "script": s.Draft.Script, "module": s.Draft.Module, "artifactDir": f.artifactDir}))
	raw, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("UI flow: %v %s", err, raw)
	}
	var result struct {
		Status         string `json:"status"`
		ContinuedRunID string `json:"continuedRunId"`
	}
	if json.Unmarshal(raw, &result) != nil || result.Status != "PASS" || !core.ValidID(result.ContinuedRunID) {
		t.Fatal("UI receipt")
	}
	var count int
	if err = f.p.DB.QueryRowContext(f.ctx, `SELECT count(*) FROM author_continuations WHERE source_run_id=$1 AND run_id=$2`, r.ID, result.ContinuedRunID).Scan(&count); err != nil || count != 1 {
		t.Fatal("UI did not create unique child", err)
	}
	var payload []byte
	if err = f.p.DB.QueryRowContext(f.ctx, `SELECT author_payload FROM runs WHERE id=$1`, result.ContinuedRunID).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	var input author.AuthorInput
	if json.Unmarshal(payload, &input) != nil || input.Budget.MaxModelRequests != 5 || input.Budget.MaxToolCalls != 9 {
		t.Fatal("UI reset allocation")
	}
	t.Log("real API + ConversationPanel: one explicit POST, preserved full Module, reduced child budget, no paid model")
}
