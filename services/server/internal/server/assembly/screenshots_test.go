package assembly

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"io"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"path"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/core"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
)

type screenshotStore struct {
	*flowStore
	kind string
}

func (s *screenshotStore) UploadAllowed(ctx context.Context, runID, attemptID, name string) error {
	if !rundomain.ArtifactAllowed(s.kind, name) {
		return core.ErrInvalid
	}
	return s.flowStore.UploadAllowed(ctx, runID, attemptID, name)
}

func (s *screenshotStore) Artifact(ctx context.Context, runID, name string) (rundomain.Artifact, error) {
	if !rundomain.ArtifactAllowed(s.kind, name) {
		return rundomain.Artifact{}, core.ErrInvalid
	}
	return s.flowStore.Artifact(ctx, runID, name)
}

func TestScreenshotHTTPRelativeReportAndSandbox(t *testing.T) {
	ctx := context.Background()
	store := &screenshotStore{flowStore: newFlowStore(), kind: "validation"}
	run, _ := store.CreateRun(ctx, store.testID)
	assignment, err := store.Claim(ctx, "manager-test", 1)
	if err != nil {
		t.Fatal(err)
	}
	files, err := rundomain.NewLocalArtifacts(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler := newFixtureAPI(store, files, newFixtureEngine(store, log), "token", log).WithAdminAccess(fixtureAdminKey, "").Handler(nil)
	request := func(method, target string, body []byte, length int64) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, target, bytes.NewReader(body))
		if strings.HasPrefix(r.URL.Path, "/api/manager/") {
			r.Header.Set("Authorization", "Bearer token")
		} else {
			r.Header.Set("X-Whippet-Admin-Token", fixtureAdminKey)
		}
		r.Header.Set("X-Attempt-Id", assignment.AttemptID)
		if length >= 0 {
			r.ContentLength = length
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	name := "data/" + strings.Repeat("a", 40) + ".png"
	uploadPath := "/api/manager/runs/" + run.ID + "/artifacts/" + name
	if w := request("POST", uploadPath, encoded.Bytes(), -1); w.Code != 200 {
		t.Fatalf("PNG upload: %d %s", w.Code, w.Body)
	}
	report := []byte(`<!doctype html><html><head></head><body><img src="` + name + `"></body></html>`)
	if w := request("POST", "/api/manager/runs/"+run.ID+"/artifacts/report.html", report, -1); w.Code != 200 {
		t.Fatalf("report upload: %d %s", w.Code, w.Body)
	}
	reportURL, _ := url.Parse("/api/runs/" + run.ID + "/artifacts/report.html")
	relative, _ := url.Parse(name)
	w := request("GET", reportURL.ResolveReference(relative).String(), nil, -1)
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/png" || w.Header().Get("X-Content-Type-Options") != "nosniff" || !bytes.Equal(w.Body.Bytes(), encoded.Bytes()) {
		t.Fatalf("relative PNG download: %d %s", w.Code, w.Body)
	}
	a, err := store.Artifact(ctx, run.ID, name)
	if err != nil {
		t.Fatal(err)
	}
	if path.Base(a.StorageKey) != path.Base(name) {
		t.Fatal("native screenshot name was not retained")
	}
	w = request("GET", reportURL.String(), nil, -1)
	csp := w.Header().Get("Content-Security-Policy")
	if w.Code != 200 || !strings.Contains(csp, "img-src 'self' data: blob:") ||
		!strings.Contains(csp, "connect-src 'none'") || !strings.Contains(csp, "script-src 'unsafe-inline';") ||
		strings.Contains(csp, "allow-same-origin") || !strings.Contains(w.Body.String(), "data-whippet-storage-shim") ||
		!strings.Contains(w.Body.String(), `src="`+name+`"`) {
		t.Fatal("report isolation, storage shim or relative screenshot path changed")
	}
	if w := request("POST", uploadPath, []byte("<svg>not PNG</svg>"), -1); w.Code != 400 {
		t.Fatalf("non-PNG accepted: %d", w.Code)
	}
	if w := request("POST", uploadPath, encoded.Bytes(), rundomain.MaxScreenshotBytes+1); w.Code != 413 {
		t.Fatalf("oversized PNG accepted: %d", w.Code)
	}
	store.kind = "author"
	if w := request("POST", uploadPath, encoded.Bytes(), -1); w.Code != 400 {
		t.Fatalf("author PNG upload accepted: %d", w.Code)
	}
	if w := request("GET", reportURL.ResolveReference(relative).String(), nil, -1); w.Code != 400 {
		t.Fatalf("author PNG read accepted: %d", w.Code)
	}
}
