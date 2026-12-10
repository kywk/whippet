package customreport

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	textscanner "text/scanner"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

const (
	Undecided = "undecided"
	Configure = "configure"
	Skip      = "skip"
)

var customReportID = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)

type SessionState struct {
	DraftRevision     int                       `json:"draftRevision"`
	StateRevision     int64                     `json:"stateRevision"`
	ValidationReady   bool                      `json:"validationReady"`
	BehaviorConfirmed bool                      `json:"behaviorConfirmed"`
	Decision          string                    `json:"decision"`
	Candidate         *run.CustomReportSettings `json:"candidate,omitempty"`
	LatestPreviewID   *string                   `json:"latestPreviewId,omitempty"`
	AdoptedPreviewID  *string                   `json:"adoptedPreviewId,omitempty"`
	PreviewRequestID  *string                   `json:"previewRequestId,omitempty"`
}

type ExpectedRevision struct {
	Revision      int   `json:"revision"`
	StateRevision int64 `json:"stateRevision"`
}

type Decision struct {
	ExpectedRevision
	Action    string  `json:"action"`
	RequestID *string `json:"requestId"`
}

func checkCustomReportRevision(state SessionState, expected ExpectedRevision) error {
	if err := core.CheckRevision(expected.Revision, state.DraftRevision); err != nil {
		return err
	}
	if expected.StateRevision < 0 {
		return core.ErrInvalid
	}
	if state.StateRevision != expected.StateRevision {
		return fmt.Errorf("%w: custom report settings changed; reload the editing session", core.ErrConflict)
	}
	return nil
}

func (s *Service) decide(ctx context.Context, tx *sql.Tx, draft testcase.DraftState, state SessionState, args Decision) (SessionState, error) {
	if args.Action != "authorize_preview" && args.RequestID != nil {
		return state, core.ErrInvalid
	}
	if args.Action == "authorize_preview" && (args.RequestID == nil || !core.ValidID(*args.RequestID)) {
		return state, core.ErrInvalid
	}
	if args.RequestID != nil {
		id := strings.ToLower(*args.RequestID)
		args.RequestID = &id
	}
	if state.BehaviorConfirmed && args.Action == "authorize_preview" && state.PreviewRequestID != nil &&
		*state.PreviewRequestID == *args.RequestID && args.Revision == state.DraftRevision {
		return state, nil
	}
	if err := checkCustomReportRevision(state, args.ExpectedRevision); err != nil {
		return state, err
	}
	if !state.ValidationReady {
		return state, fmt.Errorf("%w: validate the current draft before setting up a custom report", core.ErrConflict)
	}
	switch args.Action {
	case "confirm_behavior":
		if state.BehaviorConfirmed {
			return state, nil
		}
		if err := s.checkValidation(ctx, tx, draft); err != nil {
			return state, err
		}
		state.BehaviorConfirmed = true
	case "configure", "skip", "discard":
		if !state.BehaviorConfirmed {
			return state, fmt.Errorf("%w: confirm the current draft behavior first", core.ErrConflict)
		}
		if args.Action == "configure" {
			if state.Candidate == nil {
				raw, err := s.drafts.SourceReportSettings(ctx, tx, draft.EditingSessionID)
				if err != nil {
					return state, err
				}
				state.Candidate, err = run.DecodeCustomReport(raw)
				if err != nil {
					return state, err
				}
			}
			state.Decision = Configure
		} else {
			state.Decision, state.Candidate, state.LatestPreviewID = Skip, nil, nil
			state.AdoptedPreviewID = nil
		}
		state.PreviewRequestID = nil
	case "authorize_preview":
		if !state.BehaviorConfirmed || state.Decision != Configure || state.Candidate == nil {
			return state, core.ErrConflict
		}
		consumed, err := s.store.previewRequestConsumed(ctx, tx, draft.EditingSessionID, args.RequestID)
		if err != nil {
			return state, err
		}
		if consumed {
			return state, core.ErrConflict
		}
		state.PreviewRequestID = args.RequestID
	default:
		return state, core.ErrInvalid
	}
	err := s.store.saveSession(ctx, tx, draft, &state)
	return state, err
}

func (s *Service) checkValidation(ctx context.Context, tx *sql.Tx, draft testcase.DraftState) error {
	proof, err := s.evidence.ReadValidationProof(ctx, tx, draft, false)
	if err != nil {
		return err
	}
	return testcase.CheckPublication(draft.Revision, true, draft, proof)
}

func (s *Service) propose(ctx context.Context, tx *sql.Tx, draft testcase.DraftState, state SessionState, expected ExpectedRevision, raw json.RawMessage) (SessionState, error) {
	if err := checkCustomReportRevision(state, expected); err != nil {
		return state, err
	}
	if !state.BehaviorConfirmed || state.Decision != Configure {
		return state, core.ErrConflict
	}
	if len(raw) == 0 || len(raw) > run.MaxCustomReportCandidateBytes {
		return state, core.ErrInvalid
	}
	candidate, err := run.DecodeCustomReport(raw)
	if err != nil {
		return state, err
	}
	if err := checkCustomReportSteps(draft.Script, candidate); err != nil {
		return state, err
	}
	if core.JSONText(state.Candidate) != core.JSONText(candidate) {
		state.AdoptedPreviewID = nil
	}
	state.Candidate = candidate
	state.PreviewRequestID = nil
	if len(core.JSONText(candidate)) > run.MaxCustomReportCandidateBytes {
		return state, core.ErrInvalid
	}
	err = s.store.saveSession(ctx, tx, draft, &state)
	return state, err
}

// The runner's reportStep API uses a literal step ID. Tokenize supports the
// documented await reportStep(page, "id", ...) form and skips comments/strings.
func checkCustomReportSteps(script string, settings *run.CustomReportSettings) error {
	if len(settings.Items) == 0 {
		return nil
	}
	var s textscanner.Scanner
	s.Init(strings.NewReader(script))
	s.Error = func(*textscanner.Scanner, string) {}
	s.Mode = textscanner.ScanIdents | textscanner.ScanStrings | textscanner.ScanRawStrings | textscanner.ScanChars | textscanner.ScanComments | textscanner.SkipComments
	known := make(map[string]bool)
	for token := s.Scan(); token != textscanner.EOF; {
		if token != textscanner.Ident || s.TokenText() != "await" {
			token = s.Scan()
			continue
		}
		token = s.Scan()
		if token != textscanner.Ident || s.TokenText() != "reportStep" {
			continue
		}
		if token = s.Scan(); token != '(' {
			continue
		}
		if token = s.Scan(); token != textscanner.Ident {
			continue
		}
		if token = s.Scan(); token != ',' {
			continue
		}
		token = s.Scan()
		if token != textscanner.String && token != textscanner.Char {
			continue
		}
		literal := s.TokenText()
		token = s.Scan()
		if len(literal) >= 2 {
			id := literal[1 : len(literal)-1]
			if token == ',' && customReportID.MatchString(id) {
				known[id] = true
			}
		}
	}
	for _, item := range settings.Items {
		if !known[item.StepID] {
			return fmt.Errorf("%w: unknown custom report step %q", core.ErrInvalid, item.StepID)
		}
	}
	return nil
}

func customReportCaptureHash(settings *run.CustomReportSettings) string {
	items := make([]run.CustomReportItem, 0, len(settings.Items))
	for _, item := range settings.Items {
		item.Title, item.Description = "", ""
		items = append(items, item)
	}
	slices.SortFunc(items, func(a, b run.CustomReportItem) int { return strings.Compare(a.ID, b.ID) })
	return core.ScriptHash(core.JSONText(items))
}
