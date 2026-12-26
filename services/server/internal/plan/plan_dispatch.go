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
	"github.com/whippet/whippet/services/server/internal/workspace"
)

// Called only with the owning Plan locked. Never adopts an existing Module
// editing session, and modify starts from the exact requested version.
func (p *Service) DispatchModule(ctx context.Context, tx *sql.Tx, plan *Plan, workspaceID string, index int) (string, error) {
	return p.prepareModule(ctx, tx, plan, workspaceID, index, nil)
}
func (p *Service) prepareModule(ctx context.Context, tx *sql.Tx, plan *Plan, workspaceID string, index int, external *ExternalModule) (string, error) {
	if index < 0 || index >= len(plan.Stages) || plan.Status != "running" {
		return "", core.ErrConflict
	}
	for _, prior := range plan.Stages[:index] {
		if prior.Status != "ready" {
			return "", core.ErrConflict
		}
	}
	stage := &plan.Stages[index]
	if stage.Status != "pending" || (stage.Action != "create" && stage.Action != "modify") {
		return "", core.ErrConflict
	}
	test := stage.ModuleTestID
	var source *string
	var script string
	var module *testcase.Module
	if stage.Action == "create" {
		if stage.Module == nil {
			return "", core.ErrInvalid
		}
		test = core.NewID()
		if err := p.tests.InsertPlannedModule(ctx, tx, test, workspaceID, stage.Module.Slug, stage.Module.Description); err != nil {
			return "", core.DBError(err)
		}
		module = &testcase.Module{Slug: stage.Module.Slug, ModuleKind: stage.Module.ModuleKind, ExportName: "run"}
	} else {
		var raw []byte
		var err error
		test, script, raw, err = p.tests.ReadPlanModuleVersion(ctx, tx, stage.ModuleVersionID, workspaceID)
		if err != nil {
			return "", core.DBError(err)
		}
		if test != stage.ModuleTestID || json.Unmarshal(raw, &module) != nil || module == nil {
			return "", core.ErrInvalid
		}
		source = &stage.ModuleVersionID
	}
	settings, err := p.tests.LockEditingTest(ctx, tx, test)
	if err != nil {
		return "", err
	}
	if _, err = p.tests.ReadEditing(ctx, tx, test, ""); err == nil {
		return "", core.ErrConflict
	} else if !errors.Is(err, core.ErrNotFound) {
		return "", err
	}
	session, conversation := core.NewID(), core.NewID()
	if err = p.tests.InsertPlannedEditingSession(ctx, tx, session, test, source, conversation); err != nil {
		return "", err
	}
	if err = p.authors.CreatePlanConversation(ctx, tx, conversation, test, session, workspaceID); err != nil {
		return "", err
	}
	contextSnapshot, err := p.workspaces.ContextForTest(ctx, tx, test)
	if err != nil {
		return "", err
	}
	revision, err := p.tests.InsertPlannedRevision(ctx, tx, test, script, core.ScriptHash(script), settings.TimeoutMS, workspace.SettingsJSON(settings), core.JSONText(contextSnapshot), core.JSONText(module))
	if err != nil {
		return "", err
	}
	if err = p.tests.InsertPlannedDraft(ctx, tx, test, revision, session); err != nil {
		return "", err
	}
	d, s, err := p.tests.RequireEditingDraft(ctx, tx, test, session)
	if err != nil {
		return "", err
	}
	if external != nil {
		stage.ModuleTestID = test
		return p.receiveModule(ctx, tx, plan, stage, d, s, external)
	}
	message := "Implement this Module for the approved Use Case stage: " + stage.Title
	if stage.Module != nil {
		message += "\n" + stage.Module.Description
	}
	run, err := p.enqueuePlanModuleAuthor(ctx, tx, plan, stage, d, s, message)
	if err != nil {
		return "", err
	}
	stage.ModuleTestID = test
	stage.Status = "authoring"
	stage.DraftRevision = &revision
	stage.AuthorRunID = &run.ID
	if err = saveStages(ctx, tx, plan.ID, plan.Stages); err != nil {
		return "", err
	}
	return run.ID, nil
}

func (p *Service) enqueuePlanModuleAuthor(ctx context.Context, tx *sql.Tx, plan *Plan, stage *PlanStage, d testcase.DraftState, s testcase.EditingSession, message string) (rundomain.Run, error) {
	if external, err := externalPlan(ctx, tx, plan.ID); err != nil || external {
		if err != nil {
			return rundomain.Run{}, err
		}
		return rundomain.Run{}, core.ErrConflict
	}
	contextData, err := p.planAuthorContext(ctx, tx, plan, stage)
	if err != nil {
		return rundomain.Run{}, err
	}
	s.ContextRevision++
	input := author.EditingAuthorInput(s, d, "module-authoring", []core.ChatMessage{{Role: "user", Content: message}, {Role: "user", Content: contextData}})
	input.Platform = &author.AuthorPlatform{PlanID: &plan.ID, StageID: &stage.ID, Module: d.Module}
	// A ready last Module is being repaired for a failed whole-Use-Case run.
	// Its own passing harness report is not the failure the author must fix.
	if plan.Status == "stopped" && stage.Status == "ready" && plan.ValidationRunID != nil {
		id, status, detail, err := p.runs.ReadPlanComposeFailure(ctx, tx, *plan.ValidationRunID, plan.TestID, plan.EditingSessionID, s.WorkspaceID, plan.BaseRevision)
		if err != nil {
			return rundomain.Run{}, err
		}
		input.Validation = author.ValidationSnapshot(id, status, detail)
	}

	input.AllowedTools = []string{"read_module_draft", "read_validation_report", "stage_module_candidate_part", "commit_module_candidate", "read_module_candidate_part", "edit_module_candidate", "request_module_validation"}
	auth, proposal, err := p.authors.PrepareAuthor(ctx, tx, d, &input)
	if err != nil {
		return rundomain.Run{}, err
	}
	if err = author.SnapshotAuthor(&input); err != nil {
		return rundomain.Run{}, err
	}
	split, err := applyStageSplit(ctx, tx, plan, stage, &input)
	if err != nil {
		return rundomain.Run{}, err
	}
	run, err := p.authors.EnqueueAuthorSnapshot(ctx, tx, d, input, author.EnqueueBinding{AuthorizationRevision: auth, ScopeProposalID: proposal})
	if err != nil {
		return rundomain.Run{}, err
	}
	if err = savePlanStageBinding(ctx, tx, plan, stage, d.TestID, run.ID); err != nil {
		return rundomain.Run{}, err
	}
	if split {
		if err = recordSplitRun(ctx, tx, plan.ID, stage.ID, run.ID); err != nil {
			return rundomain.Run{}, err
		}
	}
	if err = p.authors.AppendPlanRequest(ctx, tx, core.NewID(), s.ConversationID, message, run.ID, d.Revision); err != nil {
		return rundomain.Run{}, err
	}
	if err = p.tests.SetPlanContext(ctx, tx, s.ID, s.ContextRevision); err != nil {
		return rundomain.Run{}, err
	}
	return run, nil
}
