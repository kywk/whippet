package assembly

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"path"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/core"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
)

func evidenceName(body []byte, extension string) string {
	return fmt.Sprintf("data/%x.%s", sha1.Sum(body), extension)
}

func TestEvidenceHTTPDownloadHeadersAndKind(t *testing.T) {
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
	request := func(method, name string, body []byte, attempt string, length int64) *httptest.ResponseRecorder {
		prefix := "/api/runs/"
		if method == "POST" {
			prefix = "/api/manager/runs/"
		}
		r := httptest.NewRequest(method, prefix+run.ID+"/artifacts/"+name, bytes.NewReader(body))
		if strings.HasPrefix(r.URL.Path, "/api/manager/") {
			r.Header.Set("Authorization", "Bearer token")
		} else {
			r.Header.Set("X-Whippet-Admin-Token", fixtureAdminKey)
		}
		r.Header.Set("X-Attempt-Id", attempt)
		if length >= 0 {
			r.ContentLength = length
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	for _, tc := range []struct {
		body             []byte
		ext, contentType string
	}{
		{[]byte("PK\x03\x04trace"), "zip", "application/zip"},
		{[]byte("# Failure\n<script>untrusted</script>"), "md", "text/markdown; charset=utf-8"},
	} {
		name := evidenceName(tc.body, tc.ext)
		if w := request("POST", name, tc.body, core.NewID(), -1); w.Code != 409 {
			t.Fatalf("stale attempt accepted: %d", w.Code)
		}
		for i := 0; i < 2; i++ {
			if w := request("POST", name, tc.body, assignment.AttemptID, -1); w.Code != 200 {
				t.Fatalf("upload/retry: %d %s", w.Code, w.Body)
			}
		}
		w := request("GET", name, nil, "", -1)
		if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), tc.body) || w.Header().Get("Content-Type") != tc.contentType ||
			w.Header().Get("Content-Disposition") != `attachment; filename="`+path.Base(name)+`"` ||
			w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Header().Get("Content-Security-Policy") != "sandbox; default-src 'none'" {
			t.Fatalf("unsafe evidence response: %d %+v", w.Code, w.Header())
		}
		if w := request("POST", name, tc.body, assignment.AttemptID, rundomain.ArtifactLimit(name)+1); w.Code != 413 {
			t.Fatalf("declared oversize accepted: %d", w.Code)
		}
		store.kind = "author"
		for _, method := range []string{"POST", "GET"} {
			if w := request(method, name, tc.body, assignment.AttemptID, -1); w.Code != 400 {
				t.Fatalf("author %s accepted evidence: %d", method, w.Code)
			}
		}
		store.kind = "validation"
	}
}

type artifactListHTTPStore struct {
	fixtureRuns
	runID string
	items []rundomain.ArtifactInfo
}

func (s artifactListHTTPStore) ListArtifacts(_ context.Context, id string) ([]rundomain.ArtifactInfo, error) {
	if id != s.runID {
		return nil, core.ErrNotFound
	}
	return s.items, nil
}

func TestArtifactsListHTTPEmptyAndUnknownRun(t *testing.T) {
	store := artifactListHTTPStore{runID: core.NewID(), items: []rundomain.ArtifactInfo{}}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler := newFixtureAPI(store, nil, newFixtureEngine(store, log), "token", log).WithAdminAccess(fixtureAdminKey, "").Handler(nil)
	for _, tc := range []struct {
		id     string
		status int
	}{{store.runID, 200}, {core.NewID(), 404}, {"invalid", 400}} {
		w := httptest.NewRecorder()
		request := httptest.NewRequest("GET", "/api/runs/"+tc.id+"/artifacts", nil)
		request.Header.Set("X-Whippet-Admin-Token", fixtureAdminKey)
		handler.ServeHTTP(w, request)
		if w.Code != tc.status {
			t.Fatalf("artifact list: expected %d got %d %s", tc.status, w.Code, w.Body)
		}
		if tc.status == 200 {
			var body struct {
				Items []rundomain.ArtifactInfo `json:"items"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Items == nil || len(body.Items) != 0 {
				t.Fatalf("known Run without artifacts must return []: %s %v", w.Body, err)
			}
		}
	}
}
