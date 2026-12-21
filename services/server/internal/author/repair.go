package author

import (
	"context"
	"database/sql"
	"regexp"
	"strings"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

var repairIntent = regexp.MustCompile(`(?i)修復|修正|修好|修補|\b(fix|repair|heal)\b`)
var selectorProof = regexp.MustCompile(`^\[wp09 selector ([a-z]{1,20}) ([a-z]{1,20}) ([a-zA-Z_][a-zA-Z_0-9-]{0,63})\] Playwright exit=1: `)

// Match the complete immutable source, including step order, control flow and
// assertion arguments. Only a single literal substitution is permitted.
func repairPatch(script, evidence string) (string, int) {
	var old, next string
	limit := 1
	if m := selectorProof.FindStringSubmatch(evidence); m != nil && m[1] != m[2] {
		suffix := "[data-testid=" + m[3] + "]').click("
		old, next = "await page.locator('"+m[1]+suffix, "await page.locator('"+m[2]+suffix
		limit = 2
	} else if strings.HasPrefix(evidence, "[wp09 syntax] Playwright exit=1: ") {
		old, next = "page..locator(", "page.locator("
	} else {
		return "", 0
	}
	if strings.Count(script, old) != 1 {
		return "", 0
	}
	return strings.Replace(script, old, next, 1), limit
}

func failedValidation(v *AuthorValidation) bool {
	return v != nil && (v.Status == "failed" || v.Status == "timed_out" || v.Status == "interrupted")
}

func requestsRepair(input AuthorInput) bool {
	n := len(input.Messages)
	return n > 0 && input.Messages[n-1].Role == "user" && repairIntent.MatchString(input.Messages[n-1].Content)
}

// The author row itself reserves an attempt in the enqueue transaction.
// Count even unsuccessful submissions, across revisions and runtime changes.
// Only a successful full validation closes the failure sequence.
func reserveRepair(ctx context.Context, tx *sql.Tx, d testcase.DraftState, input *AuthorInput) error {
	v := input.Validation
	if input.SkillID != "test-author" || !requestsRepair(*input) || !failedValidation(v) {
		return nil
	}
	_, limit := repairPatch(d.Script, v.Error)
	if limit == 0 || d.ValidationRunID == nil || *d.ValidationRunID != v.RunID || !AuthorCanUpdateDraft(*input) {
		return core.ErrConflict
	}
	var seq int64
	if err := tx.QueryRowContext(ctx, `SELECT queue_seq FROM runs WHERE id=$1 AND test_id=$2 AND editing_session_id=$3 AND kind='validation'
 AND status='failed' AND slot_released AND NOT cancel_requested AND script_snapshot=$4 FOR UPDATE`, v.RunID, d.TestID, d.EditingSessionID, d.Script).Scan(&seq); err != nil {
		return core.DBError(err)
	}
	var used int
	prefix := "[wp09 selector "
	if limit == 1 {
		prefix = "[wp09 syntax]"
	}
	err := tx.QueryRowContext(ctx, `SELECT count(*) FROM runs WHERE editing_session_id=$1 AND kind='author'
 AND queue_seq > COALESCE((SELECT max(queue_seq) FROM runs WHERE editing_session_id=$1 AND kind='validation' AND status='succeeded' AND queue_seq<$2),0)
 AND author_payload->'validation'->>'error' LIKE $3`, d.EditingSessionID, seq, "reserved "+prefix+"%").Scan(&used)
	if err != nil {
		return err
	}
	if used >= limit {
		return core.ErrConflict
	}
	// Only the server marks a reservation. Preserve the original report on its run.
	input.Validation = ValidationSnapshot(v.RunID, v.Status, "reserved "+v.Error)
	return nil
}

func guardRepair(input AuthorInput, d testcase.DraftState, plan *authorPlan) error {
	v := input.Validation
	if !plan.changed || !failedValidation(v) {
		return nil
	}
	evidence, reserved := strings.CutPrefix(v.Error, "reserved ")
	if !reserved {
		return core.ErrInvalid
	}
	next, limit := repairPatch(d.Script, evidence)
	if !requestsRepair(input) || limit == 0 || next != plan.script || d.ValidationRunID == nil || *d.ValidationRunID != v.RunID {
		return core.ErrInvalid
	}
	for _, tool := range input.AllowedTools {
		if tool == "request_validation" {
			plan.requestValidation = true
			return nil
		}
	}
	return core.ErrInvalid
}
