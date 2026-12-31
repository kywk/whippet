package plan

import (
	"context"
	"database/sql"
	"errors"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/notice"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

func (p *Service) CompleteModule(ctx context.Context, tx *sql.Tx, run, attempt string, input author.AuthorInput, d testcase.DraftState, session testcase.EditingSession, externalOutput []byte) error {
	return p.completeModule(ctx, tx, run, attempt, input, d, session, externalOutput, false)
}
func (p *Service) completeModule(ctx context.Context, tx *sql.Tx, run, attempt string, input author.AuthorInput, d testcase.DraftState, session testcase.EditingSession, externalOutput []byte, hold bool) error {
	kind, slug, err := p.tests.ReadPlanTestKind(ctx, tx, d.TestID)
	if err != nil {
		return err
	}
	if author.ValidateAuthorPlatform(input, kind) != nil || input.Platform.Module.Slug != slug || input.EditingSessionID != session.ID || input.BaseRevision != d.Revision || input.ContextRevision != session.ContextRevision {
		return core.ErrConflict
	}
	if input.Platform.PlanID != nil {
		plan, err := readByID(ctx, tx, *input.Platform.PlanID)
		if err != nil || plan.Status != "running" {
			return core.ErrConflict
		}
		bound := false
		for _, stage := range plan.Stages {
			if stage.ID == *input.Platform.StageID && stage.ModuleTestID == d.TestID && stage.Status == "authoring" && stage.AuthorRunID != nil && *stage.AuthorRunID == run {
				bound = true
			}
		}
		if !bound {
			return core.ErrConflict
		}
	}
	registry, err := toolregistry.Load()
	if err != nil {
		return err
	}
	data := externalOutput
	if data == nil {
		data, err = p.runs.ReadArtifactBytes(ctx, tx, run, attempt, "author.json", rundomain.MaxModuleAuthorArtifactBytes)
		if err != nil {
			return err
		}
	}
	out, err := author.DecodeModuleAuthorOutput(data, input, registry)
	if err != nil || externalOutput != nil && out.Partial != nil {
		if err == nil {
			err = core.ErrInvalid
		}
		return err
	}
	next := d.Revision + 1
	if err := p.tests.SaveAuthoredModuleRevision(ctx, tx, d, *out.Script, out.Module); err != nil {
		return err
	}
	if err = p.authors.AppendPlanReply(ctx, tx, session.ConversationID, *out.Message, run, input.BaseRevision, &next); err != nil {
		return err
	}
	if err = p.authors.AdvancePlanRecap(ctx, tx, session.ID, out.ConversationSummary); err != nil {
		return err
	}
	if out.Partial != nil {
		partial := author.AuthorPartial{AuthorPartialOutput: *out.Partial, AppliedRevision: &next, Notices: notice.FromWorker(out.Partial.NextStep)}
		err = p.authors.SavePlanPartial(ctx, tx, run, core.JSONText(partial), session.ContextRevision+1)
		return err // No formal validation or Plan candidate from an unfinished Module.
	}
	if input.Platform.PlanID != nil {
		applied, err := p.tests.ReadDraftState(ctx, tx, d.TestID)
		if err != nil {
			return err
		}
		bundle, err := p.runs.BuildValidationBundle(ctx, tx, applied)
		if err != nil {
			return err
		}
		hash, err := bundle.Hash()
		if err != nil {
			return err
		}
		if err = insertModuleCandidate(ctx, tx, core.NewID(), *input.Platform.PlanID, *input.Platform.StageID, run, d.TestID, session.ID, next, session.ContextRevision+1, hash); err != nil {
			return err
		}
	}
	if hold {
		return nil
	}
	if *out.RequestValidation || input.Platform.PlanID != nil {
		status, err := p.workspaces.LockWorkStatus(ctx, tx, session.WorkspaceID)
		if err != nil {
			return err
		}
		skipped := status == workspace.Archiving
		if skipped {
			if err := p.runs.RecordArchiveProgress(ctx, tx, run); err != nil {
				return err
			}
		}
		err = insertModuleValidation(ctx, tx, run, d.TestID, session.ID, next, session.ContextRevision+1, skipped)
		return err
	}
	return err
}

// Schedule after the slot release commits to preserve the Workspace/Test/Draft/Run lock order.
func (p *Service) ScheduleModuleValidation(ctx context.Context, run, test, session string) error {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	d, s, scopeErr := p.tests.RequireEditingDraft(ctx, tx, test, session)
	if scopeErr != nil && !errors.Is(scopeErr, core.ErrConflict) && !errors.Is(scopeErr, core.ErrNotFound) {
		return scopeErr
	}
	var revision int
	var contextRevision int64
	var resolved, released bool
	var status string
	var standalone, planActive bool
	if err = lockModuleValidation(ctx, tx, run).
		Scan(&revision, &contextRevision, &resolved, &released, &status, &standalone, &planActive); err != nil {
		return err
	}
	if resolved || !released || status != "succeeded" {
		return nil
	}
	if errors.Is(scopeErr, workspace.ErrArchiving) {
		if err := p.runs.RecordArchiveProgress(ctx, tx, run); err != nil {
			return err
		}
	}
	var validation *string
	currentCandidate := planActive && scopeErr == nil && d.Revision == revision && s.ContextRevision == contextRevision
	if currentCandidate && standalone && d.ValidationRunID != nil {
		// A validation requested through the draft already covers this candidate.
		validation = d.ValidationRunID
	} else if currentCandidate {
		if err = startModuleValidation(ctx, tx); err != nil {
			return err
		}
		queued, e := p.tests.EnqueueValidation(ctx, tx, d, testcase.ValidationSource{AuthorRunID: run})
		if e == nil {
			_, e = p.runs.ReadRun(ctx, tx, queued)
		}
		if e != nil {
			if !errors.Is(e, workspace.ErrScopeConfirmation) && !errors.Is(e, core.ErrConflict) && !errors.Is(e, core.ErrAgentUnavailable) && !errors.Is(e, core.ErrForbidden) {
				return e
			}
			if err = rollbackModuleValidation(ctx, tx); err != nil {
				return err
			}
		} else {
			validation = &queued
		}
	}
	if err = resolveModuleValidation(ctx, tx, run, validation); err != nil {
		return err
	}
	return tx.Commit()
}

// HasPendingModuleValidation checks whether the source Run still holds its slot.
func (p *Service) HasPendingModuleValidation(ctx context.Context, q core.QueryDB, test string, revision int) (bool, error) {
	return hasPendingModuleValidation(ctx, q, test, revision)
}

// BindModuleValidation resolves pending requests when a caller queues validation.
func (p *Service) BindModuleValidation(ctx context.Context, q core.Execer, test string, revision int, run string) error {
	return bindModuleValidation(ctx, q, test, revision, run)
}
