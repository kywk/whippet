package author

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/notice"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

func TestReplyNamesThePlatformSentencesItAdds(t *testing.T) {
	reply, validation := "已更新登入步驟。", false
	plan, err := planAuthorResult(testcase.Draft{Revision: 3}, 2, AuthorOutput{Message: &reply, RequestValidation: &validation})
	if err != nil {
		t.Fatal(err)
	}
	if plan.message != "已更新登入步驟。\n\n草稿已在此回合後修改，建議未自動套用或驗證；請先檢視差異。" ||
		len(plan.notices) != 1 || plan.notices[0].Code != notice.DraftChangedAfterTurn {
		t.Fatalf("got %+v", plan)
	}
	reply = "候選稿已通過自我試跑，接續正式驗證。"
	if plan, err = planAuthorResult(testcase.Draft{Revision: 2}, 2, AuthorOutput{Message: &reply, RequestValidation: &validation}); err != nil ||
		plan.message != reply || len(plan.notices) != 1 || plan.notices[0].Code != notice.WorkerCandidatePassed {
		t.Fatalf("got %+v, %v", plan, err)
	}
}

func TestMessageReceiptsNameTheirSentence(t *testing.T) {
	for _, c := range []struct {
		state, reason, message string
		code                   notice.Code
	}{
		{"accepted", "", "", ""},
		{"needs_input", "", "請補充頁面、操作或預期結果。", notice.MessageNeedsInput},
		{"rejected", "", "請描述要驗證的測試行為。", notice.MessageRejected},
		{"failed", "", "無法確認分類結果，請檢查後再送出。", notice.MessageFailed},
		{"failed", "target_changed", "權限、路由或對話版本已變更，請重新載入。", notice.MessageTargetChanged},
	} {
		r := MessageReceipt{State: c.state, Reason: core.StringPointer(c.reason)}
		r.present()
		if r.Message != c.message || r.MessageCode != c.code {
			t.Errorf("%s %s: got %q %q", c.state, c.reason, r.Message, r.MessageCode)
		}
	}
}

// The interface sends its repair prompts in the chosen language. Both have to
// read as the same request here.
func TestRepairPromptsReadTheSameInEveryLanguage(t *testing.T) {
	body, err := os.ReadFile("../../../../contracts/testdata/repair-prompts.json")
	if err != nil {
		t.Fatal(err)
	}
	var prompts map[string]struct{ Validation, Plan string }
	if err = json.Unmarshal(body, &prompts); err != nil || len(prompts) < 2 {
		t.Fatal(prompts, err)
	}
	for tag, prompt := range prompts {
		input := func(content string) AuthorInput {
			return AuthorInput{Messages: []core.ChatMessage{{Role: "user", Content: content}}}
		}
		if !requestsRepair(input(prompt.Validation)) || requestsRepair(input(prompt.Plan)) {
			t.Fatal(tag)
		}
	}
}
