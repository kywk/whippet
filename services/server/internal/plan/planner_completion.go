package plan

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
)

// Called inside the author completion transaction, after the live attempt lock.
// Only saved canonical stages are used; the artifact supplies no editable Plan.
func (p *Service) CompletePlanner(ctx context.Context, tx *sql.Tx, run, attempt string, input author.AuthorInput, d testcase.DraftState, session testcase.EditingSession, externalOutput []byte) error {
	kind, err := p.tests.TestKind(ctx, tx, d.TestID)
	if err != nil {
		return err
	}
	if author.ValidateAuthorPlatform(input, kind) != nil || input.EditingSessionID != session.ID || input.BaseRevision != d.Revision || input.ContextRevision != session.ContextRevision {
		return core.ErrConflict
	}
	registry, err := toolregistry.Load()
	if err != nil {
		return err
	}
	data := externalOutput
	if data == nil {
		data, err = p.runs.ReadArtifactBytes(ctx, tx, run, attempt, "author.json", rundomain.MaxAuthorArtifactBytes)
		if err != nil {
			return err
		}
	}
	out, err := author.DecodePlannerAuthorOutput(data, input, registry)
	if err != nil {
		return err
	}
	if out.PlanCandidate == nil {
		var count int
		if err = countCandidates(ctx, tx, run, attempt).Scan(&count); err != nil {
			return err
		}
		if count != 0 {
			return core.ErrConflict
		}
		return p.savePlannerConversation(ctx, tx, run, input, d, session, out)
	}
	var ref, hash string
	var raw []byte
	err = readLatestCandidate(ctx, tx, run, attempt, session.ID, input.BaseRevision, input.ContextRevision).Scan(&ref, &hash, &raw)
	if err != nil || ref != out.PlanCandidate.CandidateRef {
		return core.ErrConflict
	}
	var stages []PlanStageInput
	if json.Unmarshal(raw, &stages) != nil {
		return core.ErrInvalid
	}
	canonical, err := json.Marshal(stages)
	if err != nil || core.ScriptHash(string(canonical)) != hash {
		return core.ErrInvalid
	}
	current, err := lockBySessionID(ctx, tx, session.ID)
	id := core.NewID()
	revision := 1
	if errors.Is(err, core.ErrNotFound) {
		if input.Platform.PlanID != nil {
			return core.ErrConflict
		}
	} else if err != nil {
		return err
	} else {
		if input.Platform.PlanID == nil || *input.Platform.PlanID != current.ID || (current.Status != "draft" && current.Status != "stopped") {
			return core.ErrConflict
		}
		id = current.ID
		if split, e := hasStageSplits(ctx, tx, id); e != nil {
			return e
		} else if split {
			return core.ErrConflict
		}
		revision = current.Revision + 1
	}
	prepared, err := p.PrepareStages(ctx, tx, session.WorkspaceID, stages)
	if err != nil {
		return err
	}
	if err = saveAuthoredPlan(ctx, tx, id, d.TestID, session.ID, revision, d.Revision, session.ContextRevision+1, core.JSONText(prepared)); err != nil {
		return err
	}
	return p.savePlannerConversation(ctx, tx, run, input, d, session, out)
}

func (p *Service) savePlannerConversation(ctx context.Context, tx *sql.Tx, run string, input author.AuthorInput, d testcase.DraftState, session testcase.EditingSession, out author.PlannerAuthorOutput) error {
	if err := p.authors.AppendPlanReply(ctx, tx, session.ConversationID, *out.Message, run, input.BaseRevision, nil); err != nil {
		return err
	}
	if err := p.authors.AdvancePlanRecap(ctx, tx, session.ID, out.ConversationSummary); err != nil {
		return err
	}
	return p.tests.ClearDraftSummary(ctx, tx, d.TestID)
}
