package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
)

func (p *Postgres) applyCustomReportTool(ctx context.Context, tx *sql.Tx, draft draftState, frozen *customReportSession, authorRunID, tool string, args json.RawMessage) (any, error) {
	state, err := readCustomReportSession(ctx, tx, draft)
	if err != nil {
		return nil, err
	}
	if !state.BehaviorConfirmed || state.Decision != reportConfigure {
		return nil, ErrHistoryUnavailable
	}
	switch tool {
	case "propose_custom_report":
		var proposal customReportProposal
		if json.Unmarshal(args, &proposal) != nil || proposal.StateRevision != frozen.StateRevision {
			return nil, ErrHistoryUnavailable
		}
		proposal.Revision = draft.Revision
		return proposeCustomReport(ctx, tx, draft, state, proposal.customReportRevision, proposal.Settings)
	case "request_custom_report_preview":
		var request customReportPreviewRequest
		if json.Unmarshal(args, &request) != nil || request.StateRevision != frozen.StateRevision ||
			frozen.PreviewRequestID == nil || stringValue(frozen.PreviewRequestID) != strings.ToLower(request.RequestID) {
			return nil, ErrHistoryUnavailable
		}
		request.Revision = draft.Revision
		return p.createCustomReportPreview(ctx, tx, draft, state, request, authorRunID)
	case "read_custom_report_preview":
		var request struct {
			PreviewID string `json:"previewId"`
		}
		if json.Unmarshal(args, &request) != nil {
			return nil, ErrInvalid
		}
		preview, err := readCustomReportPreview(ctx, tx, draft.TestID, draft.EditingSessionID, request.PreviewID)
		if err != nil {
			return nil, err
		}
		if preview.DraftRevision != draft.Revision || preview.validationRunID != stringValue(draft.ValidationRunID) {
			return nil, ErrHistoryUnavailable
		}
		return preview, nil
	}
	return nil, ErrInvalid
}
