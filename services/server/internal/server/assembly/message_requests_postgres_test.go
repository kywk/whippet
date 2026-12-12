//go:build integration

package assembly

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
)

type messageFixture struct {
	cr2Fixture
	t                                    *testing.T
	workspace, path, body, key, location string
}

func newMessages(t *testing.T, settings bool) messageFixture {
	f := newCR2Fixture(t)
	workspace := "/api/workspaces/" + f.owner.WorkspaceID
	key := core.NewID()
	path := "/api/tests/" + f.owner.TestID + "/messages"
	body := map[string]any{"content": " 驗證登入 ", "revision": f.draft.Revision, "editingSessionId": f.owner.ID}
	if settings {
		path = workspace + "/messages"
		body = map[string]any{"content": " 驗證登入 ", "revision": 1, "contextRevision": 0}
	}
	return messageFixture{f, t, workspace, path, core.JSONText(body), key, workspace + "/message-requests/" + key}
}

func (f messageFixture) call(method, path, key, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, fixtureOrigin+path, strings.NewReader(body))
	req.Header.Set("X-Whippet-Admin-Token", fixtureAdminKey)
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	out := httptest.NewRecorder()
	f.handler.ServeHTTP(out, req)
	return out
}
func (f messageFixture) check(out *httptest.ResponseRecorder, status int, state string) author.MessageReceipt {
	f.t.Helper()
	if out.Code != status {
		f.t.Fatalf("got %d want %d: %s", out.Code, status, out.Body)
	}
	var r author.MessageReceipt
	if state != "" {
		cr2Must(f.t, json.Unmarshal(out.Body.Bytes(), &r))
		if r.RequestID != f.key || r.State != state || r.Sequence < 1 {
			f.t.Fatalf("want %s: %s", state, out.Body)
		}
	}
	return r
}
func (f messageFixture) submit() {
	f.t.Helper()
	out := f.call("POST", f.path, f.key, f.body)
	r := f.check(out, 202, "accepted")
	if out.Header().Get("Location") != f.location || r.Sequence != 1 || r.RunID != nil || r.Actions[0] != "cancel" {
		f.t.Fatal(out.Header(), r)
	}
}
func (f messageFixture) process() {
	f.t.Helper()
	ok, err := f.store.AuthorService.ProcessMessage(f.ctx)
	if !ok || err != nil {
		f.t.Fatalf("worker: %v %v", ok, err)
	}
}
func (f messageFixture) count(runs int) {
	f.t.Helper()
	var n, requests, raw, dispatch int
	cr2Must(f.t, f.store.DB.QueryRow(`SELECT (SELECT count(*) FROM runs WHERE workspace_id=$1),
 (SELECT count(*) FROM message_requests WHERE workspace_id=$1),
 (SELECT count(content) FROM message_requests WHERE workspace_id=$1),
 (SELECT count(*) FROM gateway_author_dispatches WHERE workspace_id=$1)`, f.owner.WorkspaceID).Scan(&n, &requests, &raw, &dispatch))
	f.t.Logf("requests=%d raw=%d runs=%d dispatches=%d", requests, raw, n, dispatch)
	if n != runs || dispatch != runs || raw != 0 || requests != 1 {
		f.t.FailNow()
	}
}

func TestMessageRequests(t *testing.T) {
	for _, settings := range []bool{true, false} {
		name := "test"
		if settings {
			name = "workspace"
		}
		t.Run(name+"/race", func(t *testing.T) {
			f := newMessages(t, settings)
			f.check(f.call("POST", f.path, "", f.body), 400, "")
			f.check(f.call("POST", f.path, "invalid", f.body), 400, "")
			f.check(f.call("POST", f.path, f.key, strings.Replace(f.body, "驗證登入", "password=fixture", 1)), 400, "")
			results := make(chan *httptest.ResponseRecorder, 2)
			for i := 0; i < 2; i++ {
				go func() { results <- f.call("POST", f.path, f.key, f.body) }()
			}
			for i := 0; i < 2; i++ {
				f.check(<-results, 202, "accepted")
			}
			f.check(f.call("POST", f.path, f.key, strings.Replace(f.body, " 驗證登入 ", "驗證登入", 1)), 409, "")
			f.check(f.call("POST", f.path, core.NewID(), f.body), 409, "")
			f.store.WithAuthor() // restart with persisted work only
			f.process()
			r := f.check(f.call("GET", f.location, "", ""), 200, "dispatched")
			replay := f.check(f.call("POST", f.path, f.key, f.body), 200, "dispatched")
			if r.RunID == nil || r.ConversationID == nil || r.Sequence != 3 || *replay.RunID != *r.RunID {
				t.Fatal(r)
			}
			f.count(1)
			f.check(f.call("POST", f.location+"/cancel", "", ""), 202, "dispatched")
		})
		t.Run(name+"/rate-limit", func(t *testing.T) {
			f := newMessages(t, settings)
			f.submit()
			f.process()
			r := f.check(f.call("GET", f.location, "", ""), 200, "dispatched")
			_, err := f.store.DB.Exec("UPDATE gateway_author_dispatches SET last_reason_code='rate_limited', retry_after=now()+interval '20 seconds' WHERE run_id=$1", *r.RunID)
			cr2Must(t, err)
			other := f.workspace + "/messages"
			body := `{"revision":1,"contextRevision":0,"content":"設定網站"}`
			if settings {
				other = "/api/tests/" + f.owner.TestID + "/messages"
				body = core.JSONText(map[string]any{"content": "驗證登入", "revision": f.draft.Revision, "editingSessionId": f.owner.ID})
			}
			throttled := f.call("POST", other, core.NewID(), body)
			f.check(throttled, 429, "")
			if throttled.Header().Get("Retry-After") == "" {
				t.Fatal(throttled.Header())
			}

		})
		t.Run(name+"/missing-route", func(t *testing.T) {
			f := newMessages(t, settings)
			_, err := f.store.DB.Exec("DELETE FROM workspace_gateway_configs WHERE workspace_id=$1", f.owner.WorkspaceID)
			cr2Must(t, err)
			f.store.AuthorIntent = func(context.Context, string, []core.ChatMessage) error { t.Fatal("unexpected intent"); return nil }
			out := f.call("POST", f.path, f.key, f.body)
			f.check(out, 503, "")
			if !strings.Contains(out.Body.String(), "gateway_unavailable") {
				t.Fatal(out.Body)
			}
			f.check(f.call("GET", f.location, "", ""), 404, "")
		})
	}
	for _, tc := range []struct {
		name   string
		err    error
		reason string
	}{
		{"needs_input", author.ErrAuthorClarification, "author_clarification_required"},
		{"rejected", author.ErrAuthorOffTopic, "author_off_topic"},
		{"failed", errors.New("private provider response"), "author_policy_unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newMessages(t, false)
			f.store.AuthorIntent = func(context.Context, string, []core.ChatMessage) error { return tc.err }
			f.submit()
			f.process()
			out := f.call("GET", f.location, "", "")
			r := f.check(out, 200, tc.name)
			if core.StringValue(r.Reason) != tc.reason || r.Message == "" || strings.Contains(out.Body.String(), "private") {
				t.Fatal(out.Body)
			}
			f.count(0)
		})
	}
	t.Run("similar", func(t *testing.T) {
		f := newMessages(t, false)
		item, err := f.store.TestcaseService.CreateTest(f.ctx, f.owner.WorkspaceID, "登入測試", "")
		cr2Must(t, err)
		version := core.NewID()
		_, err = f.store.DB.Exec(`INSERT INTO test_versions(description,background_summary,script_origin,id,test_id,version,script,timeout_ms,workspace_settings)
 VALUES('Fixture version','Fixture background','manual',$1,$2,1,'fixture',30000,'{}')`, version, item.ID)
		cr2Must(t, err)
		_, err = f.store.DB.Exec("UPDATE tests SET published_version_id=$1 WHERE id=$2", version, item.ID)
		cr2Must(t, err)
		f.store.NewTestReview = func(_ context.Context, _ []core.ChatMessage, c []author.SimilarTestCandidate) (string, error) {
			return c[0].ID, nil
		}
		f.submit()
		f.process()
		r := f.check(f.call("GET", f.location, "", ""), 200, "similar")
		if r.SimilarTest == nil || r.SimilarTest.TestID != item.ID || r.SimilarTest.Content != " 驗證登入 " {
			t.Fatal(r)
		}
		f.count(0)
	})
	t.Run("owner-and-reply", func(t *testing.T) {
		f := newMessages(t, false)
		f.submit()
		login := f.call("POST", "/api/dev-login", "", core.JSONText(map[string]string{"userId": access.DevelopmentWorkspaceAdmin}))
		f.check(login, 200, "")
		for _, method := range []string{"GET", "POST"} {
			path := f.location
			if method == "POST" {
				path += "/cancel"
			}
			req := httptest.NewRequest(method, fixtureOrigin+path, nil)
			req.Header.Set("Origin", fixtureOrigin)
			req.AddCookie(login.Result().Cookies()[0])
			out := httptest.NewRecorder()
			f.handler.ServeHTTP(out, req)
			f.check(out, 404, "")
		}
		chat := f.call("GET", "/api/tests/"+f.owner.TestID+"/conversation?view=page&editingSessionId="+f.owner.ID, "", "")
		if !strings.Contains(chat.Body.String(), f.key) {
			t.Fatal(chat.Body)
		}
		for i := 0; i < 2; i++ {
			f.check(f.call("POST", f.location+"/cancel", "", ""), 200, "cancelled")
		}
		f.count(0)
		old := f.key
		f.key = core.NewID()
		r := f.check(f.call("POST", f.path, f.key, f.body), 202, "accepted")
		if core.StringValue(r.Previous) != old {
			t.Fatal(r)
		}
	})
	t.Run("retry-limit", func(t *testing.T) {
		f := newMessages(t, true)
		f.store.AuthorIntent, _ = author.NewManagerIntentBroker(nil).Gates()
		f.submit()
		f.process()
		_, err := f.store.DB.Exec("UPDATE message_requests SET next_check_at=now() WHERE retry_safe")
		cr2Must(t, err)
		f.process()
		f.check(f.call("GET", f.location, "", ""), 200, "failed")
		f.count(0)
	})
	t.Run("safe-retry", func(t *testing.T) {
		f := newMessages(t, false)
		f.store.AuthorIntent, _ = author.NewManagerIntentBroker(nil).Gates()
		f.submit()
		f.process()
		f.check(f.call("GET", f.location, "", ""), 200, "classifying")
		_, err := f.store.DB.Exec("UPDATE message_requests SET next_check_at=now() WHERE retry_safe")
		cr2Must(t, err)
		f.store.AuthorIntent = allowFixtureAuthorIntent
		f.process()
		f.check(f.call("GET", f.location, "", ""), 200, "dispatched")
		var attempts int
		cr2Must(t, f.store.DB.QueryRow("SELECT intent_attempts FROM message_requests").Scan(&attempts))
		if attempts != 2 {
			t.Fatal(attempts)
		}
		f.count(1)
	})
	for _, op := range []string{"cancel", "revoke", "stale", "restart", "slow"} {
		t.Run(op, func(t *testing.T) {
			f := newMessages(t, true)
			entered, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
			f.store.AuthorIntent = func(ctx context.Context, _ string, _ []core.ChatMessage) error {
				close(entered)
				select {
				case <-release:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			start := time.Now()
			f.submit()
			accepted := time.Since(start)
			go func() { _, err := f.store.AuthorService.ProcessMessage(f.ctx); done <- err }()
			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("no classification")
			}
			f.check(f.call("GET", f.location, "", ""), 200, "classifying")
			chat := f.call("GET", f.workspace+"/conversation", "", "")
			if !strings.Contains(chat.Body.String(), f.key) {
				t.Fatal(chat.Body)
			}
			state := "failed"
			switch op {
			case "cancel":
				state = "cancelled"
				f.check(f.call("POST", f.location+"/cancel", "", ""), 200, state)
			case "revoke":
				_, err := f.store.DB.Exec("UPDATE platform_users SET site_role='none' WHERE id=$1", access.DevelopmentAdmin)
				cr2Must(t, err)
				_, err = f.store.DB.Exec("DELETE FROM workspace_memberships WHERE user_id=$1", access.DevelopmentAdmin)
				cr2Must(t, err)
			case "stale":
				_, err := f.store.DB.Exec("UPDATE workspaces SET authorization_revision=authorization_revision+1 WHERE id=$1", f.owner.WorkspaceID)
				cr2Must(t, err)
			case "restart":
				_, err := f.store.DB.Exec("UPDATE message_requests SET claim_until=now(),next_check_at=now()")
				cr2Must(t, err)
				f.process()
			case "slow":
				time.Sleep(15 * time.Second)
				if accepted > 2*time.Second {
					t.Fatal(accepted)
				}
			}
			close(release)
			cr2Must(t, <-done)
			f.check(f.call("GET", f.location, "", ""), 200, state)
			t.Logf("accepted=%s total=%s", accepted, time.Since(start))
			f.count(0)
		})
	}
}
