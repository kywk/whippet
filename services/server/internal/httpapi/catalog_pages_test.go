package httpapi

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
)

func TestM102CatalogHandlerAndMinLength(t *testing.T) {
	registry, err := toolregistry.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range []string{`{"query":"setup","limit":1,"cursor":null}`, `{"query":"setup","limit":1,"cursor":""}`} {
		raw, _ := json.Marshal(author.HarnessToolRequest{CallID: core.NewID(), Name: "catalog_search", Arguments: json.RawMessage(args)})
		req := httptest.NewRequest("POST", "https://localhost/tools", bytes.NewReader(raw))
		req.TLS = &tls.ConnectionState{}
		req.SetPathValue("id", core.NewID())
		req.SetPathValue("attemptId", core.NewID())
		rec := httptest.NewRecorder()
		(&API{}).harnessTool(rec, req)
		if rec.Code != 400 || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("extra cursor not rejected before store")
		}
	}
	next, _ := registry.Tool("catalog_next_page")
	if _, err := toolregistry.ValidateArguments(next, []byte(`{"cursor":"","limit":1}`)); err == nil {
		t.Fatal("empty cursor accepted")
	}
	schema := map[string]any{"type": "string", "minLength": float64(2), "x-maxUtf8Bytes": float64(8)}
	if toolregistry.MatchesToolSchema(schema, "😀") || !toolregistry.MatchesToolSchema(schema, "😀😀") || toolregistry.MatchesToolSchema(schema, "😀😀a") {
		t.Fatal("rune minimum/UTF8 maximum conflated")
	}
}
