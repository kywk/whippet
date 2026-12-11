package httpapi

import (
	"bytes"
	"io"
	"net/http"

	"github.com/whippet/whippet/services/server/internal/core"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
)

func readRunOptions(w http.ResponseWriter, r *http.Request) (rundomain.RunOptions, error) {
	var options rundomain.RunOptions
	if r.Body == nil || r.Body == http.NoBody {
		return options, nil
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, managementBodyLimit))
	if err != nil {
		return options, core.ErrInvalid
	}
	if len(bytes.TrimSpace(raw)) > 0 && decodeManagementJSON(raw, &options) != nil {
		return options, core.ErrInvalid
	}
	return options, nil
}
