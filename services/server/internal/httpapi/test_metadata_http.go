package httpapi

import (
	"net/http"

	"github.com/whippet/whippet/services/server/internal/testcase"
)

func (a *API) patchTestMetadata(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	var patch testcase.TestMetadataPatch
	if err := decodeBody(w, r, &patch); err != nil {
		a.fail(w, err)
		return
	}
	test, err := a.services.Tests.PatchTestMetadata(r.Context(), id, patch)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, test)
}
