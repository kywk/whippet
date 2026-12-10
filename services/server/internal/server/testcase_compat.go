package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/testcase"

	"github.com/whippet/whippet/services/server/internal/workspace"
)

// The existing transports and remaining domains share the testcase DTOs.
type (
	TestcaseService      = testcase.Service
	Test                 = testcase.Test
	Draft                = testcase.Draft
	Version              = testcase.Version
	ActiveEditingSession = testcase.ActiveEditingSession
	EditingSession       = testcase.EditingSession
	EditingSummary       = testcase.EditingSummary
	TestReplacement      = testcase.TestReplacement
	TestMetadataPatch    = testcase.TestMetadataPatch
	Module               = testcase.Module
	Stage                = testcase.Stage
	StageArgument        = testcase.StageArgument
	VersionDependency    = testcase.VersionDependency
	CatalogModule        = testcase.CatalogModule
	CatalogReference     = testcase.CatalogReference
	draftState           = testcase.DraftState
	validationEvidence   = testcase.PublicationProof
)

const (
	MaxScriptBytes        = testcase.MaxScriptBytes
	existingWorkspaceWork = testcase.ExistingWorkspaceWork
)

func scriptHash(script string) string { return core.ScriptHash(script) }

func (p *Postgres) WithTestcase() *Postgres {
	p.TestcaseService = testcase.NewService(p.DB, testcaseWorkspace{}, testcaseRuns{p}, p.admitTestcaseValidation, testcaseAuthor{p}, p.modulePublicationEvidence, p.customReportForPublication, validateModuleArguments)
	return p
}

type testcaseWorkspace struct{}

func (testcaseWorkspace) ForTest(ctx context.Context, q queryDB, id string) (Workspace, error) {
	return workspace.ForTest(ctx, q, id)
}

func (testcaseWorkspace) ContextForTest(ctx context.Context, q queryDB, id string) (*WorkspaceContext, error) {
	return workspace.ContextForTest(ctx, q, id)
}

func (testcaseWorkspace) CurrentWorkspace(ctx context.Context, q queryDB, id string, secrets bool) (Workspace, error) {
	w, proposal, err := workspace.ReadCore(ctx, q, id, false)
	if err != nil {
		return Workspace{}, err
	}
	return workspace.FillWorkspace(ctx, q, w, proposal, secrets)
}

func (testcaseWorkspace) RequireActiveWorkspace(ctx context.Context, tx *sql.Tx, id string) error {
	return workspace.RequireActiveWorkspace(ctx, tx, id)
}

type testcaseAuthor struct{ store *Postgres }

func (testcaseAuthor) ReplacementPrompt(ctx context.Context, tx *sql.Tx, session EditingSession, replyID string, revision int) (string, error) {
	var prompt string
	var flag bool
	err := tx.QueryRowContext(ctx, `SELECT requested.content,reply.new_test_needed
 FROM messages reply JOIN messages requested ON requested.conversation_id=reply.conversation_id
  AND requested.run_id=reply.run_id AND requested.role='user'
 WHERE reply.id=$1 AND reply.conversation_id=$2 AND reply.role='assistant' AND reply.base_revision=$3
  AND reply.applied_revision IS NULL AND reply.proposed_script IS NULL AND reply.validation_run_id IS NULL
  AND reply.sequence=(SELECT MAX(sequence) FROM messages WHERE conversation_id=$2)`,
		replyID, session.ConversationID, revision).Scan(&prompt, &flag)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !flag) {
		return "", fmt.Errorf("%w: the recommendation no longer matches the conversation", ErrConflict)
	}
	if err != nil {
		return "", err
	}
	return prompt, validateUserMessage(prompt)
}

func (testcaseAuthor) CreateEditingConversation(ctx context.Context, tx *sql.Tx, testID, sessionID, conversationID string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO conversations(id,test_id,editing_session_id,workspace_id) SELECT $1,id,$3,workspace_id FROM tests WHERE id=$2`, conversationID, testID, sessionID)
	return err
}

func (a testcaseAuthor) StartReplacementAuthor(ctx context.Context, tx *sql.Tx, draft draftState, session EditingSession, prompt string) error {
	_, err := a.store.createAuthorInTx(ctx, tx, draft, session, prompt)
	return err
}

func (testcaseAuthor) ReadEditingSummary(ctx context.Context, q queryDB, session EditingSession, draft draftState) (*EditingSummary, error) {
	return readEditingSummary(ctx, q, session, draft)
}

func (testcaseAuthor) AcceptedSummary(ctx context.Context, tx *sql.Tx, session EditingSession, draft draftState, id string, proof validationEvidence) (testcase.PublicationSummary, error) {
	output, err := acceptedSummary(ctx, tx, session, draft, id, proof)
	return testcase.PublicationSummary{
		Description: output.Description, BackgroundSummary: output.BackgroundSummary,
		Name: output.Name, SuggestedTags: output.SuggestedTags,
	}, err
}

func (p *Postgres) modulePublicationEvidence(ctx context.Context, tx *sql.Tx, d draftState) (string, error) {
	_, hash, err := p.batchEvidence(ctx, tx, d)
	return hash, err
}

func validateModule(m *Module, slug string) error {
	return testcase.ValidateModule(m, slug, validateModuleArguments)
}

func validateModuleArguments(m *Module) error {
	registry, err := loadToolRegistry()
	if err != nil {
		return ErrSkillUnavailable
	}
	tool, ok := registry.tool("update_module_candidate")
	if !ok {
		return ErrInvalid
	}
	raw, err := json.Marshal(map[string]any{"script": "", "module": m})
	if err != nil {
		return ErrInvalid
	}
	_, err = validateToolArguments(tool, raw)
	return err
}

func readPinnedModule(ctx context.Context, q queryDB, workspace, test, version, plan string) (testcase.PinnedModule, error) {
	return testcase.ReadPinnedModule(ctx, q, workspace, test, version, plan, validateModuleArguments, func(m testcase.PinnedModule) (string, error) {
		bundle := RunBundle{SchemaVersion: 1, Module: &m.Module, Files: []RunFile{{Path: "tests/test.spec.ts", Content: m.Module.Harness, Origin: m.Origin}, {Path: "lib/" + m.Module.Slug + ".ts", Content: m.Script, Origin: m.Origin}}}
		return bundle.hash()
	})
}

func resolveModuleDependencies(ctx context.Context, q queryDB, workspace string, stages []Stage, planIDs ...string) ([]VersionDependency, error) {
	return testcase.ResolveModuleDependencies(ctx, q, readPinnedModule, workspace, stages, planIDs...)
}

func checkRevision(expected, current int) error  { return core.CheckRevision(expected, current) }
func validMetadataText(s string, limit int) bool { return core.ValidMetadataText(s, limit) }

func validateStages(stages []Stage) error   { return testcase.ValidateStages(stages) }
func validExportName(name string) bool      { return testcase.ValidExportName(name) }
func moduleCheckpointHash(m *Module) string { return testcase.ModuleCheckpointHash(m) }
func stagesJSON(stages []Stage) string      { return testcase.StagesJSON(stages) }
func cleanTestTags(tags []string, limit int) ([]string, error) {
	return testcase.CleanTestTags(tags, limit)
}

func lockEditingTest(ctx context.Context, tx *sql.Tx, id string, access ...testcase.WorkspaceEditingAccess) (*WorkspaceSettings, error) {
	return testcase.LockEditingTest(ctx, tx, id, access...)
}

func readEditing(ctx context.Context, q queryDB, testID, id string) (EditingSession, error) {
	return testcase.ReadEditing(ctx, q, testID, id)
}

func requireEditingDraft(ctx context.Context, tx *sql.Tx, testID, id string, access ...testcase.WorkspaceEditingAccess) (draftState, EditingSession, error) {
	return testcase.RequireEditingDraft(ctx, tx, testID, id, access...)
}

func saveDraftScript(ctx context.Context, tx *sql.Tx, d draftState, script, origin string) (draftState, error) {
	return testcase.SaveDraftScript(ctx, tx, d, script, origin)
}

func insertPlatformTest(ctx context.Context, q queryDB, workspace, name, description, kind string, slug *string) (Test, error) {
	return testcase.InsertPlatformTest(ctx, q, workspace, name, description, kind, slug)
}

func summaryTargetKind(ctx context.Context, q queryDB, id string) (string, error) {
	return testcase.SummaryTargetKind(ctx, q, id)
}

func checkPublication(revision int, confirmed bool, draft draftState, proof validationEvidence) error {
	return testcase.CheckPublication(revision, confirmed, draft, proof)
}
