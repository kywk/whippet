package author

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

func TestAuthorContextPreservesCurrentTurnWithinBudget(t *testing.T) {
	current := strings.Repeat("測", 16000)
	if err := ValidateUserMessage(current); err != nil {
		t.Fatal("16000 Unicode characters must be accepted", err)
	}
	for _, invalid := range []string{"", " \n\t", current + "試", "invalid\x00message"} {
		if err := ValidateUserMessage(invalid); !errors.Is(err, core.ErrInvalid) {
			t.Fatalf("invalid user message accepted: %v", err)
		}
	}
	context := authorContext([]core.ChatMessage{{Role: "user", Content: current}, {Role: "assistant", Content: strings.Repeat("舊", 30000)}, {Role: "user", Content: "older"}})
	if len(context) != 2 || context[1].Content != current || context[1].Role != "user" || utf8.RuneCountInString(context[0].Content) != 16000 {
		t.Fatal("current user turn was truncated or context budget exceeded")
	}
	newest := make([]core.ChatMessage, 20)
	for i := range newest {
		newest[i] = core.ChatMessage{Role: "user", Content: "message"}
	}
	if len(authorContext(newest)) != 12 {
		t.Fatal("context exceeded the 12-message cap")
	}
}

func TestAuthorPlanAppliesOnlyMatchingRevision(t *testing.T) {
	message, candidate, request := "updated the test", "new test script", true
	output := AuthorOutput{Message: &message, Script: &candidate, RequestValidation: &request}
	draft := testcase.Draft{Revision: 3, Script: "saved draft"}
	plan, err := planAuthorResult(draft, 3, output)
	if err != nil || !plan.changed || !plan.requestValidation || plan.script != candidate || plan.proposedScript == nil || *plan.proposedScript != candidate {
		t.Fatalf("matching result should apply and retain proposal for diff: %+v %v", plan, err)
	}
	plan, err = planAuthorResult(draft, 2, output)
	if err != nil || plan.changed || plan.requestValidation || plan.script != draft.Script || plan.proposedScript == nil || !strings.Contains(plan.message, "未自動套用") {
		t.Fatalf("human edit must prevent both application and validation: %+v %v", plan, err)
	}
	output.Script = &draft.Script
	plan, err = planAuthorResult(draft, 3, output)
	if err != nil || plan.changed || plan.proposedScript == nil || !plan.requestValidation {
		t.Fatal("unchanged proposal should preserve revision and remain available for diff")
	}
	output.Script = nil
	request = false
	plan, err = planAuthorResult(draft, 3, output)
	if err != nil || plan.changed || plan.proposedScript != nil || plan.requestValidation || plan.script != draft.Script {
		t.Fatal("a question without script must preserve the saved draft")
	}
	request = true
	if _, err := planAuthorResult(testcase.Draft{Revision: 1}, 1, output); err == nil {
		t.Fatal("empty draft must not enqueue invalid validation work")
	}
}

func TestAuthorResultReplayAndFailureRedaction(t *testing.T) {
	raw := "provider raw body with private data"
	for _, status := range []string{"failed", "timed_out", "cancelled"} {
		result, duplicate, err := authorResultDisposition("running", "", CompletionResult{Status: status, Error: raw})
		if err != nil || duplicate || result.Status != status || result.Error == "" || strings.Contains(result.Error, raw) {
			t.Fatalf("author error must be fixed and prevent success application: %+v %v", result, err)
		}
	}
	result, duplicate, err := authorResultDisposition("cancelling", "", CompletionResult{Status: "succeeded", Error: raw})
	if err != nil || duplicate || result.Status != "cancelled" || strings.Contains(result.Error, raw) {
		t.Fatal("cancellation must prevent applying a late successful candidate")
	}
	for _, terminal := range []string{"succeeded", "failed", "cancelled"} {
		// Invalid artifact and cancel can safely normalize a reported success.
		_, duplicate, err := authorResultDisposition(terminal, "succeeded", CompletionResult{Status: "succeeded"})
		if err != nil || !duplicate {
			t.Fatalf("replay would repeat revision/message/validation side effects: %s %v", terminal, err)
		}
	}
	if _, _, err := authorResultDisposition("succeeded", "succeeded", CompletionResult{Status: "failed"}); !errors.Is(err, core.ErrConflict) {
		t.Fatal("conflicting terminal result accepted")
	}
}

func TestExternalAuthorOutputCannotAssertSelfTestOrValidation(t *testing.T) {
	valid := []byte(`{"message":"候選草稿待正式驗證","script":"test('candidate', async () => {})","requestValidation":true}`)
	out, err := decodeExternalAuthorOutput(valid)
	if err != nil || out.Script == nil || *out.Script == "" || out.RequestValidation == nil || !*out.RequestValidation {
		t.Fatalf("ordinary external draft must remain eligible for formal validation: %+v %v", out, err)
	}
	for _, raw := range []string{
		`{"message":"x","script":"candidate","requestValidation":false,"partial":{"reason":"budget_exhausted","nextStep":"continue","checkpoint":{"scriptHash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","selfTestPassed":true}}}`,
		`{"message":"x","requestValidation":false,"partial":null}`,
		`{"message":"x","requestValidation":false,"selfTestPassed":true}`,
		`{"message":"x","requestValidation":false,"validated":true}`,
		`{"message":"x","requestValidation":false,"requestValidation":true}`,
	} {
		if _, err := decodeExternalAuthorOutput([]byte(raw)); err == nil {
			t.Fatalf("external result asserted untrusted proof or duplicated a field: %s", raw)
		}
	}
}

func TestExternalSummaryOutputUsesSummaryParser(t *testing.T) {
	out, err := DecodeExternalSummaryOutput([]byte(`{"message":"已摘要","description":"已驗證步驟","backgroundSummary":"非秘密背景","name":"  名稱  ","suggestedTags":["登入","登入","表單"]}`))
	if err != nil || out.Name == nil || *out.Name != "名稱" || strings.Join(out.SuggestedTags, ",") != "登入,表單" {
		t.Fatalf("valid external summary rejected: %+v %v", out, err)
	}
	for _, raw := range []string{
		`{"message":"x","description":"d","backgroundSummary":"b","script":"fake"}`,
		`{"message":"x","description":"d","backgroundSummary":"b","requestValidation":true}`,
		`{"message":"x","description":"d","backgroundSummary":"b","partial":null}`,
		`{"message":"x","description":"d","backgroundSummary":"b","selfTestPassed":true}`,
		`{"message":"x","description":"d","backgroundSummary":"b","proof":{}}`,
		`{"message":"x","message":"y","description":"d","backgroundSummary":"b"}`,
		`{"message":"x","description":"","backgroundSummary":"b"}`,
		`{"message":"x","description":"d","backgroundSummary":"b","suggestedTags":"登入"}`,
		`{"message":"x","description":"d","backgroundSummary":"b","suggestedTags":[null]}`,
		`{"message":"x","description":"d","backgroundSummary":"b","suggestedTags":["有 空格"]}`,
		`{"message":"x","description":"d","backgroundSummary":"b","suggestedTags":[],"suggestedTags":["登入"]}`,
	} {
		if _, err := DecodeExternalSummaryOutput([]byte(raw)); err == nil {
			t.Fatalf("untrusted or invalid summary accepted: %s", raw)
		}
	}
}

func TestExternalToolBusyBeforeDispatchCanRetry(t *testing.T) {
	if externalToolCallState(ExternalToolReceipt{Error: "busy", Retryable: true}) != "pending" {
		t.Fatal("opening browser may return busy without consuming the logical call")
	}
	if externalToolCallState(ExternalToolReceipt{Error: "busy"}) != "replied" || externalToolCallState(ExternalToolReceipt{Error: "unknown_result"}) != "unknown" {
		t.Fatal("in-flight or unknown browser calls must remain tombstoned")
	}
}

func TestRepairGuard(t *testing.T) {
	id := "validation"
	d := testcase.DraftState{Draft: testcase.Draft{Script: "await page.locator('button[data-testid=save]').click(); await expect(total).toBe(5);", ValidationRunID: &id}}
	input := AuthorInput{Messages: []core.ChatMessage{{Role: "user", Content: "修復"}}, AllowedTools: []string{"update_draft", "request_validation"}, Validation: &AuthorValidation{RunID: id, Status: "failed", Error: "[wp09 selector button a save] Playwright exit=1: timeout"}}
	next, limit := repairPatch(d.Script, input.Validation.Error)
	input.Validation.Error = "reserved " + input.Validation.Error
	plan := authorPlan{changed: true, script: next}
	if limit != 2 || guardRepair(input, d, &plan) != nil || !plan.requestValidation {
		t.Fatal("missing formal validation")
	}
	for _, bad := range []string{strings.Replace(next, "5", "4", 1), strings.Split(next, ";")[1], next + ".catch(()=>{})"} {
		plan.script = bad
		if guardRepair(input, d, &plan) == nil {
			t.Fatal("allowed weakened candidate")
		}
	}
	for _, cause := range []string{"auth", "business", "environment", "network", "unknown"} {
		if _, limit := repairPatch(d.Script, "[wp09 "+cause+"] Playwright exit=1: timeout"); limit != 0 {
			t.Fatal(cause)
		}
	}
}
