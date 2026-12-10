package run

import (
	"bytes"
	"encoding/json"
	"io"

	"github.com/whippet/whippet/services/server/internal/core"
)

// Worker-owned counters, never model-reported tokens or a monetary invoice.
// A missing receipt consumes the entire allocation; it cannot mint new credit.
type AuthorUsage struct {
	ModelRequests int `json:"modelRequests"`
	ToolCalls     int `json:"toolCalls"`
	DurationMS    int `json:"durationMs"`
}

func (u *AuthorUsage) UnmarshalJSON(raw []byte) error {
	if core.StrictJSONNoDuplicates(raw) != nil || !core.RequiredJSONFields(raw, "modelRequests", "toolCalls", "durationMs") {
		return core.ErrInvalid
	}
	type plain AuthorUsage
	var value plain
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&value) != nil || d.Decode(new(any)) != io.EOF || value.ModelRequests < 0 || value.ToolCalls < 0 || value.DurationMS < 0 {
		return core.ErrInvalid
	}
	*u = AuthorUsage(value)
	return nil
}
