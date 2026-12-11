package httpapi

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

func decodeBody(w http.ResponseWriter, r *http.Request, dst any) error {
	// JSON can escape one script byte as six bytes; apply the actual script limit later.
	r.Body = http.MaxBytesReader(w, r.Body, 6*testcase.MaxScriptBytes+(64<<10))
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return fmt.Errorf("%w: invalid JSON request", core.ErrInvalid)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("%w: request must contain one JSON object", core.ErrInvalid)
	}
	return nil
}

func (a *API) createTest(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	var body struct {
		Kind        string  `json:"kind"`
		Slug        *string `json:"slug"`
		Name        string  `json:"name"`
		Description string  `json:"description"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		a.fail(w, err)
		return
	}
	var item testcase.Test
	var err error
	if body.Kind == "" || body.Kind == "test" {
		if body.Slug != nil {
			a.fail(w, core.ErrInvalid)
			return
		}
		item, err = a.services.Tests.CreateTest(r.Context(), id, body.Name, body.Description)
	} else if store := a.services.Catalog; store != nil {
		item, err = store.CreatePlatformTest(r.Context(), id, body.Name, body.Description, body.Kind, body.Slug)
	} else {
		err = core.ErrInvalid
	}
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (a *API) draft(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	item, err := a.services.Tests.Draft(r.Context(), id)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (a *API) saveDraft(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	var body struct {
		EditingSessionID string           `json:"editingSessionId"`
		Revision         int              `json:"revision"`
		Script           *string          `json:"script"`
		Module           *testcase.Module `json:"module"`
		Stages           []testcase.Stage `json:"stages"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		a.fail(w, err)
		return
	}
	if body.Script == nil || body.Revision < 1 || !core.ValidID(body.EditingSessionID) {
		writeError(w, http.StatusBadRequest, "invalid_request", "positive revision and script are required")
		return
	}
	var item testcase.Draft
	var err error
	if body.Module != nil || body.Stages != nil {
		if store := a.services.Catalog; store != nil {
			item, err = store.SavePlatformDraft(r.Context(), id, body.EditingSessionID, body.Revision, *body.Script, body.Module, body.Stages)
		} else {
			err = core.ErrInvalid
		}
	} else {
		item, err = a.services.Tests.SaveDraft(r.Context(), id, body.EditingSessionID, body.Revision, *body.Script)
	}
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (a *API) validateDraft(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	var body struct {
		EditingSessionID string `json:"editingSessionId"`
		Revision         int    `json:"revision"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		a.fail(w, err)
		return
	}
	if body.Revision < 1 || !core.ValidID(body.EditingSessionID) {
		writeError(w, http.StatusBadRequest, "invalid_request", "positive revision is required")
		return
	}
	item, err := a.services.Tests.ValidateDraft(r.Context(), id, body.EditingSessionID, body.Revision)
	if err != nil {
		a.fail(w, err)
		return
	}
	a.engine.Wake()
	writeJSON(w, http.StatusAccepted, item)
}

func (a *API) publish(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	var body struct {
		EditingSessionID string `json:"editingSessionId"`
		SummaryRunID     string `json:"summaryRunId"`
		Revision         int    `json:"revision"`
		Confirmed        bool   `json:"confirmed"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		a.fail(w, err)
		return
	}
	if body.Revision < 1 || !body.Confirmed || !core.ValidID(body.EditingSessionID) || !core.ValidID(body.SummaryRunID) {
		writeError(w, http.StatusBadRequest, "invalid_request", "positive revision and confirmed:true are required")
		return
	}
	item, err := a.services.Tests.Publish(r.Context(), id, body.EditingSessionID, body.Revision, body.SummaryRunID, body.Confirmed)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}
