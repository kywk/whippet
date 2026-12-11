package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/customreport"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
)

const customReportRoute = "/api/tests/{id}/editing-sessions/{sessionId}/custom-report"

type customReportAPI interface {
	Session(context.Context, string, string) (customreport.SessionState, error)
	Decide(context.Context, string, string, customreport.Decision) (customreport.SessionState, error)
	Propose(context.Context, string, string, customreport.Proposal) (customreport.SessionState, error)
	Preview(context.Context, string, string, customreport.PreviewRequest) (customreport.Preview, error)
	ReadPreview(context.Context, string, string, string) (customreport.Preview, error)
	Adopt(context.Context, string, string, customreport.AdoptRequest) (customreport.SessionState, error)
	PreparePreviewPage(context.Context, string, string) (customreport.PreviewPage, error)
	RenderPreviewPage(context.Context, customreport.PreviewPage, rundomain.ArtifactStorage) ([]byte, error)
}

func decodeCustomReportBody(w http.ResponseWriter, r *http.Request, dst any) error {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, rundomain.MaxCustomReportIndexBytes))
	if err != nil || core.StrictJSONNoDuplicates(raw) != nil {
		return core.ErrInvalid
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || len(fields["revision"]) == 0 || len(fields["stateRevision"]) == 0 ||
		bytes.Equal(fields["stateRevision"], []byte("null")) {
		return core.ErrInvalid
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(dst) != nil {
		return core.ErrInvalid
	}
	return nil
}

func (a *API) customReportSessionHTTP(operation string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := a.id(w, r)
		if !ok {
			return
		}
		sessionID := r.PathValue("sessionId")
		if !core.ValidID(sessionID) {
			a.fail(w, core.ErrInvalid)
			return
		}
		reports := a.services.CustomReports
		if reports == nil {
			a.fail(w, core.ErrNotFound)
			return
		}
		ctx := r.Context()
		if operation == "adopt" {
			var args customreport.AdoptRequest
			if err := decodeCustomReportBody(w, r, &args); err != nil {
				a.fail(w, err)
				return
			}
			state, err := reports.Adopt(ctx, id, sessionID, args)
			if err != nil {
				a.fail(w, err)
				return
			}
			writeJSON(w, http.StatusOK, state)
			return
		}
		if operation == "read_preview" {
			previewID := r.PathValue("previewId")
			if !core.ValidID(previewID) {
				a.fail(w, core.ErrInvalid)
				return
			}
			preview, err := reports.ReadPreview(ctx, id, sessionID, previewID)
			if err != nil {
				a.fail(w, err)
				return
			}
			writeJSON(w, http.StatusOK, preview)
			return
		}
		var decision customreport.Decision
		var proposal customreport.Proposal
		var preview customreport.PreviewRequest
		var input any
		switch operation {
		case "decision":
			input = &decision
		case "proposal":
			input = &proposal
		case "preview":
			input = &preview
		}
		if input != nil {
			if err := decodeCustomReportBody(w, r, input); err != nil {
				a.fail(w, err)
				return
			}
		}
		var result any
		var err error
		status := http.StatusOK
		switch operation {
		case "decision":
			result, err = reports.Decide(ctx, id, sessionID, decision)
		case "proposal":
			result, err = reports.Propose(ctx, id, sessionID, proposal)
		case "preview":
			result, err = reports.Preview(ctx, id, sessionID, preview)
			status = http.StatusAccepted
		default:
			result, err = reports.Session(ctx, id, sessionID)
		}
		if err != nil {
			a.fail(w, err)
			return
		}
		if operation == "preview" && a.engine != nil {
			a.engine.Wake()
		}
		writeJSON(w, status, result)
	}
}

func setCustomReportPageHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Type", rundomain.ArtifactContentType(rundomain.CustomReportHTML))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'self'; base-uri 'none'; form-action 'none'")
}

func (a *API) customReportPreviewPage(w http.ResponseWriter, r *http.Request, runID, previewID, name string) {
	if a.services.CustomReports == nil {
		a.fail(w, core.ErrNotFound)
		return
	}
	ctx := r.Context()
	page, err := a.services.CustomReports.PreparePreviewPage(ctx, runID, previewID)
	if err != nil {
		a.fail(w, err)
		return
	}
	if a.redirectReport(w, r, runID, name) {
		return
	}
	body, err := a.services.CustomReports.RenderPreviewPage(ctx, page, a.artifacts)
	if err != nil {
		a.fail(w, err)
		return
	}
	setCustomReportPageHeaders(w)
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(body))
}
