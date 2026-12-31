package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/node"
	"github.com/whippet/whippet/services/server/internal/notice"
	"github.com/whippet/whippet/services/server/internal/testcase"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

// Status, code and sentence are the published behavior. Reason only adds to it.
func TestErrorsKeepTheirSentenceAndNameTheReason(t *testing.T) {
	retryable := agentaccess.Noticed(503, "provider_unavailable", notice.ProbeDisabled.Text())
	retryable.Retryable = true
	for _, c := range []struct {
		err     error
		status  int
		code    string
		message string
		reason  any
		params  any
	}{
		{core.ErrForbidden, 403, "forbidden", "權限不足", "permission_denied", nil},
		{fmt.Errorf("%w: members only", core.ErrForbidden), 403, "forbidden", "權限不足: members only", nil, nil},
		{core.ErrNotFound, 404, "not_found", "resource not found", nil, nil},
		{core.ErrConflict, 409, "conflict", "state conflict", nil, nil},
		{core.ErrInvalid, 400, "invalid_request", "invalid input", nil, nil},
		{errors.New("secret detail"), 500, "internal_error", "request failed", nil, nil},
		{testcase.ErrTestArchived, 409, "conflict", "state conflict: 此測試資產已封存", "test_archived", nil},
		{access.ErrLastSuper, 409, "last_super_admin", "至少需要保留一位 Super Admin。", "last_super_admin", nil},
		{workspacedomain.ErrArchived, 409, "workspace_archived", "工作區已封存。", "workspace_archived", nil},
		{author.ErrAuthorOffTopic, 422, "author_off_topic", "這裡只處理 Playwright 測試、執行結果與測試相關的 Workspace 設定。請描述你要驗證的行為。", "author_off_topic", nil},
		{node.ErrManagementBusy, 409, "resource_busy", "請等候既有工作完成並確認資源回收。", "resource_busy", nil},
		{retryable, 503, "provider_unavailable", "測試功能尚未啟用", "probe_disabled", nil},
		{agentaccess.Noticed(409, "corgi_mapping_impact", notice.CorgiMappingImpact.Text("workspaces", "a、b")), 409, "corgi_mapping_impact",
			"此變更會影響既有工作區映射，請先處理：a、b", "corgi_mapping_impact", map[string]any{"workspaces": "a、b"}},
		{&agentaccess.Error{Code: "revision_conflict", Status: 409, Reason: "stale"}, 409, "revision_conflict", "stale", nil, nil},
	} {
		w := httptest.NewRecorder()
		(&API{log: slog.Default()}).failAgent(w, c.err)
		var body struct {
			Error map[string]any `json:"error"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		got := body.Error
		if w.Code != c.status || got["code"] != c.code || got["message"] != c.message || got["reason"] != c.reason || !reflect.DeepEqual(got["params"], c.params) {
			t.Errorf("%v: got %d %v", c.err, w.Code, got)
		}
	}
}

func TestHealthActionsCarryTheirCode(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		observed, action string
		code             notice.Code
	}{
		{"ok", "無需處理", notice.HealthNoAction},
		{"busy", "席位使用中，等待回收", notice.HealthWaitCapacity},
		{"offline", "確認資料庫連線與權限", notice.HealthDB},
	} {
		item := classifyHealth(1, HealthObservation{c.observed, now}, now)
		if item.Action != c.action || item.ActionCode != c.code || item.Reason != c.observed {
			t.Errorf("%s: got %+v", c.observed, item)
		}
	}
}
