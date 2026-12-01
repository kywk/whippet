package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	textscanner "text/scanner"
)

const (
	reportUndecided = "undecided"
	reportConfigure = "configure"
	reportSkip      = "skip"
)

var errReportGatewayPreview = errors.New("custom report preview requires a compatible managed execution route")

type customReportSession struct {
	DraftRevision     int                   `json:"draftRevision"`
	StateRevision     int64                 `json:"stateRevision"`
	ValidationReady   bool                  `json:"validationReady"`
	BehaviorConfirmed bool                  `json:"behaviorConfirmed"`
	Decision          string                `json:"decision"`
	Candidate         *customReportSettings `json:"candidate,omitempty"`
	LatestPreviewID   *string               `json:"latestPreviewId,omitempty"`
	AdoptedPreviewID  *string               `json:"adoptedPreviewId,omitempty"`
	PreviewRequestID  *string               `json:"previewRequestId,omitempty"`
}

type customReportRevision struct {
	Revision      int   `json:"revision"`
	StateRevision int64 `json:"stateRevision"`
}

type customReportDecision struct {
	customReportRevision
	Action    string  `json:"action"`
	RequestID *string `json:"requestId"`
}

func readCustomReportSession(ctx context.Context, q queryDB, d draftState) (customReportSession, error) {
	state := customReportSession{
		DraftRevision: d.Revision, ValidationReady: d.ValidationRunID != nil && d.ValidationStatus == "succeeded" && d.ReportURL != "",
		Decision: reportUndecided,
	}
	var revision int
	var decision, validation string
	var raw []byte
	var preview, adopted, request *string
	err := q.QueryRowContext(ctx, `SELECT state_revision,draft_revision,validation_run_id,decision,candidate,latest_preview_id,adopted_preview_id,preview_request_id
 FROM custom_report_sessions WHERE editing_session_id=$1`, d.EditingSessionID).
		Scan(&state.StateRevision, &revision, &validation, &decision, &raw, &preview, &adopted, &request)
	if errors.Is(err, sql.ErrNoRows) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	if state.ValidationReady && revision == d.Revision && validation == stringValue(d.ValidationRunID) {
		state.BehaviorConfirmed, state.Decision = true, decision
		state.LatestPreviewID, state.PreviewRequestID = preview, request
		state.AdoptedPreviewID = adopted
		state.Candidate, err = decodeCustomReport(raw)
	}
	return state, err
}

func checkCustomReportRevision(state customReportSession, expected customReportRevision) error {
	if err := checkRevision(expected.Revision, state.DraftRevision); err != nil {
		return err
	}
	if expected.StateRevision < 0 {
		return ErrInvalid
	}
	if state.StateRevision != expected.StateRevision {
		return fmt.Errorf("%w: custom report settings changed; reload the editing session", ErrConflict)
	}
	return nil
}

func requireCustomReportTest(ctx context.Context, q queryDB, testID string) error {
	var kind string
	err := q.QueryRowContext(ctx, `SELECT kind FROM tests WHERE id=$1`, testID).Scan(&kind)
	if err != nil {
		return dbError(err)
	}
	if kind != "test" {
		return ErrNotFound
	}
	return nil
}

func saveCustomReportSession(ctx context.Context, tx *sql.Tx, d draftState, state *customReportSession) error {
	var candidate any
	if state.Candidate != nil {
		candidate = jsonText(state.Candidate)
	}
	state.StateRevision++
	_, err := tx.ExecContext(ctx, `INSERT INTO custom_report_sessions(editing_session_id,state_revision,draft_revision,validation_run_id,decision,candidate,latest_preview_id,preview_request_id,adopted_preview_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT(editing_session_id) DO UPDATE SET
 state_revision=EXCLUDED.state_revision,draft_revision=EXCLUDED.draft_revision,validation_run_id=EXCLUDED.validation_run_id,
 decision=EXCLUDED.decision,candidate=EXCLUDED.candidate,latest_preview_id=EXCLUDED.latest_preview_id,preview_request_id=EXCLUDED.preview_request_id,
 adopted_preview_id=EXCLUDED.adopted_preview_id`,
		d.EditingSessionID, state.StateRevision, d.Revision, d.ValidationRunID, state.Decision, candidate, state.LatestPreviewID, state.PreviewRequestID, state.AdoptedPreviewID)
	return err
}

func (p *Postgres) decideCustomReport(ctx context.Context, tx *sql.Tx, draft draftState, state customReportSession, args customReportDecision) (customReportSession, error) {
	if args.Action != "authorize_preview" && args.RequestID != nil {
		return state, ErrInvalid
	}
	if args.Action == "authorize_preview" && (args.RequestID == nil || !ValidID(*args.RequestID)) {
		return state, ErrInvalid
	}
	if args.RequestID != nil {
		id := strings.ToLower(*args.RequestID)
		args.RequestID = &id
	}
	if state.BehaviorConfirmed && args.Action == "authorize_preview" && state.PreviewRequestID != nil &&
		*state.PreviewRequestID == *args.RequestID && args.Revision == state.DraftRevision {
		return state, nil
	}
	if err := checkCustomReportRevision(state, args.customReportRevision); err != nil {
		return state, err
	}
	if !state.ValidationReady {
		return state, fmt.Errorf("%w: validate the current draft before setting up a custom report", ErrConflict)
	}
	switch args.Action {
	case "confirm_behavior":
		if state.BehaviorConfirmed {
			return state, nil
		}
		if err := p.checkCustomReportValidation(ctx, tx, draft); err != nil {
			return state, err
		}
		state.BehaviorConfirmed = true
	case "configure", "skip", "discard":
		if !state.BehaviorConfirmed {
			return state, fmt.Errorf("%w: confirm the current draft behavior first", ErrConflict)
		}
		if args.Action == "configure" {
			if state.Candidate == nil {
				var raw []byte
				err := tx.QueryRowContext(ctx, `SELECT v.custom_report FROM editing_sessions e
 LEFT JOIN test_versions v ON v.id=e.source_version_id AND v.test_id=e.test_id
 WHERE e.id=$1`, draft.EditingSessionID).Scan(&raw)
				if err != nil {
					return state, err
				}
				state.Candidate, err = decodeCustomReport(raw)
				if err != nil {
					return state, err
				}
			}
			state.Decision = reportConfigure
		} else {
			state.Decision, state.Candidate, state.LatestPreviewID = reportSkip, nil, nil
			state.AdoptedPreviewID = nil
		}
		state.PreviewRequestID = nil
	case "authorize_preview":
		if !state.BehaviorConfirmed || state.Decision != reportConfigure || state.Candidate == nil {
			return state, ErrConflict
		}
		var consumed bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM custom_report_previews WHERE editing_session_id=$1 AND request_id=$2)`,
			draft.EditingSessionID, args.RequestID).Scan(&consumed); err != nil {
			return state, err
		}
		if consumed {
			return state, ErrConflict
		}
		state.PreviewRequestID = args.RequestID
	default:
		return state, ErrInvalid
	}
	err := saveCustomReportSession(ctx, tx, draft, &state)
	return state, err
}

func (p *Postgres) checkCustomReportValidation(ctx context.Context, tx *sql.Tx, draft draftState) error {
	proof, err := p.readValidationProof(ctx, tx, draft, false)
	if err != nil {
		return err
	}
	return checkPublication(draft.Revision, true, draft, proof)
}

func proposeCustomReport(ctx context.Context, tx *sql.Tx, draft draftState, state customReportSession, expected customReportRevision, raw json.RawMessage) (customReportSession, error) {
	if err := checkCustomReportRevision(state, expected); err != nil {
		return state, err
	}
	if !state.BehaviorConfirmed || state.Decision != reportConfigure {
		return state, ErrConflict
	}
	if len(raw) == 0 || len(raw) > maxCustomReportCandidateBytes {
		return state, ErrInvalid
	}
	candidate, err := decodeCustomReport(raw)
	if err != nil {
		return state, err
	}
	if err := checkCustomReportSteps(draft.Script, candidate); err != nil {
		return state, err
	}
	if jsonText(state.Candidate) != jsonText(candidate) {
		state.AdoptedPreviewID = nil
	}
	state.Candidate = candidate
	state.PreviewRequestID = nil
	if len(jsonText(candidate)) > maxCustomReportCandidateBytes {
		return state, ErrInvalid
	}
	err = saveCustomReportSession(ctx, tx, draft, &state)
	return state, err
}

// The runner's reportStep API uses a literal step ID. Tokenize supports the
// documented await reportStep(page, "id", ...) form and skips comments/strings.
func checkCustomReportSteps(script string, settings *customReportSettings) error {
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
			return fmt.Errorf("%w: unknown custom report step %q", ErrInvalid, item.StepID)
		}
	}
	return nil
}

func customReportCaptureHash(settings *customReportSettings) string {
	items := make([]customReportItem, 0, len(settings.Items))
	for _, item := range settings.Items {
		item.Title, item.Description = "", ""
		items = append(items, item)
	}
	slices.SortFunc(items, func(a, b customReportItem) int { return strings.Compare(a.ID, b.ID) })
	return scriptHash(jsonText(items))
}

func readCustomReportIndexBody(files ArtifactStorage, artifact Artifact) ([]byte, error) {
	if files == nil || artifact.Size < 1 || artifact.Size > maxCustomReportIndexBytes {
		return nil, ErrNotFound
	}
	f, err := files.Open(artifact.StorageKey)
	if err != nil {
		return nil, ErrNotFound
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, artifact.Size+1))
	if err != nil || int64(len(data)) != artifact.Size {
		return nil, ErrNotFound
	}
	return data, nil
}
