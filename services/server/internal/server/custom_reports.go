package server

import (
	"bytes"
	"io"
	"net/http"
	"regexp"
)

var customReportID = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)

func readRunOptions(w http.ResponseWriter, r *http.Request) (RunOptions, error) {
	var options RunOptions
	if r.Body == nil || r.Body == http.NoBody {
		return options, nil
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, managementBodyLimit))
	if err != nil {
		return options, ErrInvalid
	}
	if len(bytes.TrimSpace(raw)) > 0 && decodeManagementJSON(raw, &options) != nil {
		return options, ErrInvalid
	}
	return options, nil
}
