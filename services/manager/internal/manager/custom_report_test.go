package manager

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCustomReportDispatchAndArtifacts(t *testing.T) {
	for _, tc := range []struct {
		name          string
		enabled       bool
		rejectIndex   bool
		status        string
		exitCode      int
		expectedError string
	}{
		{name: "enabled", enabled: true, status: "succeeded"},
		{name: "assertion failure with rejected index", enabled: true, rejectIndex: true, status: "failed", exitCode: 1, expectedError: "fixture assertion failed"},
		{name: "disabled", status: "succeeded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, docker, ctx := lifecycleManager(t, 1)
			m.customReportSchemaVersion = customReportSchemaVersion
			dispatch := Dispatch{Kind: "run", Script: "fixture", ScriptOrigin: "manual", TimeoutMS: 1000, WorkspaceID: newID(), TestID: json.RawMessage(`"` + newID() + `"`)}
			if tc.enabled {
				dispatch.CustomReport = json.RawMessage(`{"schemaVersion":1,"items":[{"id":"total","stepId":"submit","timing":"after","title":"訂單金額","capture":"element","target":"#summary","highlight":"#total"}]}`)
				dispatch.VersionID = newID()
			}
			env := message(m.cfg.ManagerID, "dispatch", newID(), newID(), dispatch)
			r := record{RunID: env.RunID, AttemptID: env.AttemptID}
			taskDir := m.taskDir(r)
			uploads := make(chan string, 8)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				name, ok := strings.CutPrefix(req.URL.Path, "/api/manager/runs/"+env.RunID+"/artifacts/")
				if !ok || req.Method != http.MethodPost || req.Header.Get("Authorization") != "Bearer synthetic" || req.Header.Get("X-Attempt-Id") != env.AttemptID {
					t.Error("upload lost Run, attempt, or authorization")
				}
				contentType := "application/json"
				switch {
				case name == "report.html" || name == customReportHTML:
					contentType = "text/html; charset=utf-8"
				case screenshotPattern.MatchString(name):
					contentType = "image/png"
				}
				got, err := io.ReadAll(req.Body)
				want, readErr := os.ReadFile(filepath.Join(taskDir, "output", name))
				if err != nil || readErr != nil || string(got) != string(want) || req.Header.Get("Content-Type") != contentType {
					t.Errorf("upload changed %s bytes or media type", name)
				}
				uploads <- name
				if tc.rejectIndex && name == customReportIndex {
					w.WriteHeader(http.StatusRequestEntityTooLarge)
					return
				}
				w.WriteHeader(http.StatusCreated)
			}))
			defer server.Close()
			m.cfg.ServerURL = server.URL
			task := docker.add(env)
			_ = m.accept(ctx, env) // With no WS connection the ACK fails, but the accepted task still executes.
			awaitAttempt(t, docker.started, env.AttemptID)
			raw, err := os.ReadFile(filepath.Join(taskDir, "input.json"))
			var worker WorkerInput
			if err != nil || json.Unmarshal(raw, &worker) != nil || worker.RunID != env.RunID || worker.AttemptID != env.AttemptID ||
				worker.VersionID != dispatch.VersionID || string(worker.TestID) != string(dispatch.TestID) || string(worker.CustomReport) != string(dispatch.CustomReport) {
				t.Fatal("Worker input lost dispatch context or changed the customReport object")
			}
			name := writeScreenshot(t, taskDir, 1)
			write := func(name, content string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(taskDir, "output", name), []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			result := Result{Status: tc.status, Error: tc.expectedError}
			if err := atomicJSON(filepath.Join(taskDir, "output", "result.json"), result); err != nil {
				t.Fatal(err)
			}
			write("report.html", `<html>Playwright</html>`)
			write("results.json", `{"stats":{"expected":1,"unexpected":0},"errors":[]}`)
			write(customReportHTML, `<img src="`+name+`" alt="訂單金額">`)
			write(customReportIndex, `{"schemaVersion":1,"status":"complete","items":[{"status":"complete","artifact":"`+name+`"}]}`)
			task.finish <- execution{ExitCode: tc.exitCode}
			close(task.reclaim)
			eventually(t, func() bool { return journalRecord(m, r.AttemptID).Phase == "complete" })
			wantUploads := []string{name, "report.html", "results.json"}
			if tc.enabled {
				wantUploads = append(wantUploads, customReportHTML, customReportIndex)
			}
			var gotUploads []string
			for len(uploads) > 0 {
				gotUploads = append(gotUploads, <-uploads)
			}
			if !slices.Equal(gotUploads, wantUploads) {
				t.Fatalf("uploads = %v, want %v", gotUploads, wantUploads)
			}
			if tc.rejectIndex {
				wantUploads = wantUploads[:len(wantUploads)-1]
			}
			loaded, err := loadRecords(m.cfg.WorkDir)
			saved := loaded[r.AttemptID]
			if err != nil || saved.CustomReport != tc.enabled || saved.Result == nil || saved.Result.Status != tc.status ||
				saved.Result.Error != tc.expectedError || !slices.Equal(saved.Artifacts, wantUploads) {
				t.Fatalf("journal changed the test outcome or artifact state: %+v, %v", saved, err)
			}
		})
	}
}

func TestCustomReportRequiresValidOptInAndCapableImage(t *testing.T) {
	m, _, ctx := lifecycleManager(t, 1)
	if strings.Contains(string(m.hello().Payload), "customReportSchemaVersion") {
		t.Fatal("hello advertised capability without a supported Worker image")
	}
	dispatch := Dispatch{Kind: "run", ScriptOrigin: "manual", Script: "fixture", TimeoutMS: 1000}
	for _, bad := range []string{`null`, `true`, `{}`, `{"schemaVersion":2,"items":[]}`, `{"schemaVersion":1,"items":null}`} {
		dispatch.CustomReport = json.RawMessage(bad)
		if err := validDispatch(dispatch); !errors.Is(err, errCustomReport) {
			t.Fatalf("accepted invalid customReport %s: %v", bad, err)
		}
	}
	dispatch.CustomReport = json.RawMessage(`{"schemaVersion":1,"items":[]}`)
	env := message(m.cfg.ManagerID, "dispatch", newID(), newID(), dispatch)
	if err := m.accept(ctx, env); err == nil || len(m.snapshot()) != 0 {
		t.Fatal("accepted a custom report dispatch with an unsupported Worker image")
	}
	m.customReportSchemaVersion = customReportSchemaVersion
	var hello struct {
		CustomReportSchemaVersion int `json:"customReportSchemaVersion"`
	}
	if json.Unmarshal(m.hello().Payload, &hello) != nil || hello.CustomReportSchemaVersion != 1 {
		t.Fatal("hello lost the Worker image capability")
	}
}
