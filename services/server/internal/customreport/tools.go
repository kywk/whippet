package customreport

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

func (s *Service) ApplyTool(ctx context.Context, tx *sql.Tx, draft testcase.DraftState, frozen *SessionState, authorRunID, tool string, args json.RawMessage) (any, error) {
	state, err := s.store.readSession(ctx, tx, draft)
	if err != nil {
		return nil, err
	}
	if !state.BehaviorConfirmed || state.Decision != Configure {
		return nil, core.ErrHistoryUnavailable
	}
	switch tool {
	case "propose_custom_report":
		var proposal Proposal
		if json.Unmarshal(args, &proposal) != nil || proposal.StateRevision != frozen.StateRevision {
			return nil, core.ErrHistoryUnavailable
		}
		proposal.Revision = draft.Revision
		return s.propose(ctx, tx, draft, state, proposal.ExpectedRevision, proposal.Settings)
	case "request_custom_report_preview":
		var request PreviewRequest
		if json.Unmarshal(args, &request) != nil || request.StateRevision != frozen.StateRevision ||
			frozen.PreviewRequestID == nil || core.StringValue(frozen.PreviewRequestID) != strings.ToLower(request.RequestID) {
			return nil, core.ErrHistoryUnavailable
		}
		request.Revision = draft.Revision
		return s.createPreview(ctx, tx, draft, state, request, authorRunID)
	case "read_custom_report_preview":
		var request struct {
			PreviewID string `json:"previewId"`
		}
		if json.Unmarshal(args, &request) != nil {
			return nil, core.ErrInvalid
		}
		preview, err := s.readPreview(ctx, tx, draft.TestID, draft.EditingSessionID, request.PreviewID)
		if err != nil {
			return nil, err
		}
		if preview.DraftRevision != draft.Revision || preview.validationRunID != core.StringValue(draft.ValidationRunID) {
			return nil, core.ErrHistoryUnavailable
		}
		return preview, nil
	}
	return nil, core.ErrInvalid
}
