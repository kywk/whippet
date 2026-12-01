package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
)

const customReportRoute = "/api/tests/{id}/editing-sessions/{sessionId}/custom-report"

type customReportProposal struct {
	customReportRevision
	Settings json.RawMessage `json:"settings"`
}

func decodeCustomReportBody(w http.ResponseWriter, r *http.Request, dst any) error {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxCustomReportIndexBytes))
	if err != nil || strictJSONNoDuplicates(raw) != nil {
		return ErrInvalid
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || len(fields["revision"]) == 0 || len(fields["stateRevision"]) == 0 ||
		bytes.Equal(fields["stateRevision"], []byte("null")) {
		return ErrInvalid
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(dst) != nil {
		return ErrInvalid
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
		if !ValidID(sessionID) {
			a.fail(w, ErrInvalid)
			return
		}
		p, ok := a.store.(*Postgres)
		if !ok {
			a.fail(w, ErrNotFound)
			return
		}
		ctx := r.Context()
		if operation == "adopt" {
			var args customReportAdoptRequest
			if err := decodeCustomReportBody(w, r, &args); err != nil {
				a.fail(w, err)
				return
			}
			state, err := p.adoptCustomReport(ctx, id, sessionID, args)
			if err != nil {
				a.fail(w, err)
				return
			}
			writeJSON(w, http.StatusOK, state)
			return
		}
		if operation == "read_preview" {
			previewID := r.PathValue("previewId")
			if !ValidID(previewID) {
				a.fail(w, ErrInvalid)
				return
			}
			preview, err := readCustomReportPreview(ctx, p.DB, id, sessionID, previewID)
			if err != nil {
				a.fail(w, err)
				return
			}
			writeJSON(w, http.StatusOK, preview)
			return
		}
		var decision customReportDecision
		var proposal customReportProposal
		var preview customReportPreviewRequest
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
		tx, err := p.DB.BeginTx(ctx, nil)
		if err != nil {
			a.fail(w, err)
			return
		}
		defer tx.Rollback()
		draft, _, err := requireEditingDraft(ctx, tx, id, sessionID)
		if err == nil {
			err = requireCustomReportTest(ctx, tx, id)
		}
		if err != nil {
			a.fail(w, err)
			return
		}
		state, err := readCustomReportSession(ctx, tx, draft)
		if err != nil {
			a.fail(w, err)
			return
		}
		var result any = state
		status := http.StatusOK
		switch operation {
		case "decision":
			result, err = p.decideCustomReport(ctx, tx, draft, state, decision)
		case "proposal":
			result, err = proposeCustomReport(ctx, tx, draft, state, proposal.customReportRevision, proposal.Settings)
		case "preview":
			result, err = p.createCustomReportPreview(ctx, tx, draft, state, preview, "")
			status = http.StatusAccepted
		}
		if err == nil {
			err = tx.Commit()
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
