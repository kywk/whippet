//go:build integration

package assembly

import (
	"errors"
	"testing"

	"github.com/whippet/whippet/services/server/internal/core"
)

func TestWP09SelectorRepairLimitAcrossTransactions(t *testing.T) {
	p, ctx := workspaceTestDB(t)
	ctx = enableSeedAuthorGateway(t, ctx, p)
	manualSeedVersions(t, p, ctx)
	const testID = "10000000-0000-4000-8000-000000000001"
	session, _, err := p.TestcaseService.StartEditingSession(ctx, testID)
	if err != nil {
		t.Fatal(err)
	}
	draft, err := p.TestcaseService.SaveDraft(ctx, testID, session.ID, session.Draft.Revision,
		"await page.locator('button[data-testid=save]').click()")
	if err != nil {
		t.Fatal(err)
	}
	validation, err := (testcaseHTTP{p.TestcaseService}).ValidateDraft(ctx, testID, session.ID, draft.Revision)
	if err != nil {
		t.Fatal(err)
	}
	const evidence = "[wp09 selector button a save] Playwright exit=1: timeout"
	if _, err = p.DB.ExecContext(ctx, `UPDATE runs SET status='failed',slot_released=true,finished_at=now(),error=$2 WHERE id=$1`, validation.ID, evidence); err != nil {
		t.Fatal(err)
	}

	// Each submission commits independently. Cancellation clears the active run
	// without refunding the reservation or changing the failed draft.
	for attempt := 1; attempt <= 2; attempt++ {
		sub, err := p.AuthorService.CreateAuthor(ctx, testID, session.ID, "修復 selector", draft.Revision)
		if err != nil {
			t.Fatalf("enqueue %d: %v", attempt, err)
		}
		if _, err := p.RunService.Cancel(ctx, sub.Run.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := p.AuthorService.CreateAuthor(ctx, testID, session.ID, "修復 selector", draft.Revision); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("third repair: want conflict, got %v", err)
	}
	var reserved int
	if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM runs WHERE editing_session_id=$1 AND kind='author'
 AND author_payload->'validation'->>'error'=$2`, session.ID, "reserved "+evidence).Scan(&reserved); err != nil || reserved != 2 {
		t.Fatalf("persisted reservations: got %d, want 2: %v", reserved, err)
	}
}
