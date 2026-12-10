//go:build integration

package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/whippet/whippet/services/server/internal/customreport"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

func TestCustomReportAdoptionPostgres(t *testing.T) {
	f := newCR2Fixture(t)
	_, err := f.store.DB.ExecContext(f.ctx, `INSERT INTO workspace_memberships(workspace_id,user_id,role) VALUES($1,'dev-qa','qa')
 ON CONFLICT (workspace_id,user_id) DO UPDATE SET role=EXCLUDED.role`, f.owner.WorkspaceID)
	cr2Must(t, err)
	req := httptest.NewRequest("POST", fixtureOrigin+"/api/dev-login", bytes.NewReader([]byte(`{"userId":"dev-qa"}`)))
	req.Header.Set("Origin", fixtureOrigin)
	req.Header.Set("X-Whippet-Admin-Token", fixtureAdminKey)
	login := httptest.NewRecorder()
	f.handler.ServeHTTP(login, req)
	if login.Code != http.StatusOK || len(login.Result().Cookies()) == 0 {
		t.Fatal("QA could not log in", login.Code, login.Body.String())
	}
	cookie := login.Result().Cookies()[0]
	headers := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value}
	call := func(method, path string, body any, status int) []byte {
		t.Helper()
		return f.request(t, method, path, []byte(jsonText(body)), headers, status)
	}
	adopt := func(args customreport.AdoptRequest, status int, errorCode string) customreport.SessionState {
		t.Helper()
		var state customreport.SessionState
		raw := call("POST", f.api()+"/adopt", args, status)
		if status == 200 {
			cr2Must(t, json.Unmarshal(raw, &state))
		} else if !bytes.Contains(raw, []byte(`"code":"`+errorCode+`"`)) {
			t.Fatal("unexpected adoption error", string(raw))
		}
		return state
	}
	configure := func() customreport.SessionState {
		t.Helper()
		confirmed := f.decision(t, f.state(t), "confirm_behavior", nil, 200)
		return f.decision(t, confirmed, "configure", nil, 200)
	}
	runPreview := func(state customreport.SessionState, savePNG bool) customreport.Preview {
		t.Helper()
		var preview customreport.Preview
		args := customreport.PreviewRequest{ExpectedRevision: customreport.ExpectedRevision{Revision: state.DraftRevision, StateRevision: state.StateRevision}, RequestID: NewID(), SourcePreviewID: nil}
		cr2Must(t, json.Unmarshal(call("POST", f.api()+"/previews", args, 202), &preview))
		frame := f.dispatch(t, preview.EvidenceRunID)
		pngName, png := reportFixturePNG(t)
		items := make([]map[string]string, 0, len(state.Candidate.Items))
		for _, item := range state.Candidate.Items {
			record := map[string]string{"id": item.ID, "stepId": item.StepID, "timing": item.Timing, "status": "complete"}
			if item.Capture != "" && savePNG {
				f.upload(t, frame, pngName, png)
				record["artifact"] = pngName
			}
			items = append(items, record)
		}
		index := map[string]any{"schemaVersion": 1, "status": "complete", "runId": frame.RunID, "attemptId": frame.AttemptID, "items": items}
		f.upload(t, frame, customReportIndex, []byte(jsonText(index)))
		f.upload(t, frame, customReportHTML, []byte("<!doctype html><h1>Verified report preview</h1>"))
		f.succeed(t, frame)
		cr2Must(t, json.Unmarshal(call("GET", f.api()+"/previews/"+preview.ID, nil, 200), &preview))
		return preview
	}
	publish := func(validationID string) Version {
		t.Helper()
		path := "/api/tests/" + f.draft.TestID
		args := map[string]any{"editingSessionId": f.draft.EditingSessionID, "revision": f.draft.Revision, "validationRunId": validationID}
		var summary struct{ Run Run }
		cr2Must(t, json.Unmarshal(call("POST", path+"/draft/summary", args, 202), &summary))
		frame := f.dispatch(t, summary.Run.ID)
		output := summaryOutput{Message: "驗收摘要已完成", Description: "確認訂單金額", BackgroundSummary: "提交前後確認金額"}
		f.upload(t, frame, "author.json", []byte(jsonText(output)))
		f.finish(t, frame)
		var version Version
		body := map[string]any{"editingSessionId": f.draft.EditingSessionID, "revision": f.draft.Revision, "summaryRunId": summary.Run.ID, "confirmed": true}
		cr2Must(t, json.Unmarshal(call("POST", path+"/publish", body, 201), &version))
		return version
	}

	f.validate(t)
	state := f.proposal(t, configure(), cr2Settings(), 200)
	missing := runPreview(state, false)
	state = f.state(t)
	missingReq := customreport.AdoptRequest{ExpectedRevision: customreport.ExpectedRevision{Revision: state.DraftRevision, StateRevision: state.StateRevision}, PreviewID: missing.ID, RequestID: NewID()}
	adopt(missingReq, 409, "custom_report_preview_incomplete")
	ready := runPreview(state, true)
	state = f.state(t)
	old := customreport.AdoptRequest{ExpectedRevision: customreport.ExpectedRevision{Revision: state.DraftRevision, StateRevision: state.StateRevision}, PreviewID: ready.ID, RequestID: NewID()}
	_, err = f.store.SaveDraft(f.ctx, f.draft.TestID, f.draft.EditingSessionID, f.draft.Revision, cr2Script+"\n// another tab")
	cr2Must(t, err)
	adopt(old, 409, "custom_report_preview_stale")
	f.draft, err = testcase.ReadDraftState(f.ctx, f.store.DB, f.draft.TestID)
	cr2Must(t, err)
	validationID := f.validate(t)
	state = f.proposal(t, configure(), cr2Settings(), 200)
	current := runPreview(state, true)
	display := cr2Settings()
	display.Items[0], display.Items[1] = display.Items[1], display.Items[0]
	display.Items[0].Title = "採用調整後的訂單金額"
	state = f.proposal(t, f.state(t), display, 200)
	var regenerated customreport.Preview
	regenerate := customreport.PreviewRequest{ExpectedRevision: customreport.ExpectedRevision{Revision: state.DraftRevision, StateRevision: state.StateRevision}, RequestID: NewID(), SourcePreviewID: &current.ID}
	cr2Must(t, json.Unmarshal(call("POST", f.api()+"/previews", regenerate, 202), &regenerated))
	if regenerated.ID == current.ID || regenerated.EvidenceRunID != current.EvidenceRunID {
		t.Fatal("display edit failed to preserve the preview evidence", regenerated)
	}
	state = f.state(t)
	adopt(customreport.AdoptRequest{ExpectedRevision: customreport.ExpectedRevision{Revision: state.DraftRevision, StateRevision: state.StateRevision}, PreviewID: current.ID, RequestID: NewID()}, 409, "custom_report_preview_stale")
	args := customreport.AdoptRequest{ExpectedRevision: customreport.ExpectedRevision{Revision: state.DraftRevision, StateRevision: state.StateRevision}, PreviewID: regenerated.ID, RequestID: NewID()}
	_, agentToken, err := f.store.CreateAgentToken(f.ctx, f.owner.WorkspaceID, "Agent cannot adopt")
	cr2Must(t, err)
	f.request(t, "POST", f.api()+"/adopt", []byte(jsonText(args)), map[string]string{"Authorization": "Bearer " + agentToken}, 403)
	f.qa(t, "POST", f.api()+"/adopt", args, 403)
	adopted := adopt(args, 200, "")
	if stringValue(adopted.AdoptedPreviewID) != regenerated.ID || adopted.StateRevision != state.StateRevision+1 {
		t.Fatal("adoption missed the candidate or CAS", adopted)
	}
	if repeated := adopt(args, 200, ""); jsonText(repeated) != jsonText(adopted) {
		t.Fatal("same adoption request changed the receipt", repeated)
	}
	conflicting := args
	conflicting.PreviewID = ready.ID
	adopt(conflicting, 409, "conflict")

	published := publish(validationID)
	if !published.HasCustomReport || stringValue(published.CustomReportPreviewID) != regenerated.ID {
		t.Fatal("published version lost the adopted preview", published)
	}
	if repeated := adopt(args, 200, ""); jsonText(repeated) != jsonText(adopted) {
		t.Fatal("publishing lost the adoption receipt", repeated)
	}
	next, _, err := f.store.StartEditingSession(f.ctx, f.draft.TestID)
	cr2Must(t, err)
	f.draft, err = testcase.ReadDraftState(f.ctx, f.store.DB, next.TestID)
	cr2Must(t, err)
	nextValidation := f.validate(t)
	inherited := configure()
	if inherited.Candidate == nil || jsonText(inherited.Candidate) != jsonText(adopted.Candidate) || inherited.AdoptedPreviewID != nil {
		t.Fatal("new editing session did not inherit only the version settings", inherited)
	}
	f.decision(t, inherited, "skip", nil, 200)
	ordinary := publish(nextValidation)
	if ordinary.HasCustomReport || ordinary.CustomReportPreviewID != nil {
		t.Fatal("skipped report was attached to the new version", ordinary)
	}
	oldVersion, err := f.store.Version(f.ctx, f.draft.TestID, published.ID)
	cr2Must(t, err)
	if !oldVersion.HasCustomReport || stringValue(oldVersion.CustomReportPreviewID) != regenerated.ID {
		t.Fatal("ordinary publication changed the older version", oldVersion)
	}
	oldRun, err := f.store.CreateRunWithOptions(f.ctx, f.draft.TestID, RunOptions{VersionID: published.ID})
	cr2Must(t, err)
	newRun, err := f.store.CreateRun(f.ctx, f.draft.TestID)
	cr2Must(t, err)
	if !oldRun.CustomReportEnabled || newRun.CustomReportEnabled {
		t.Fatal("formal report defaults drifted across publication", oldRun, newRun)
	}
}
