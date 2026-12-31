package plan

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/notice"
	"github.com/whippet/whippet/services/server/internal/testcase"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
)

type PlannedModule struct {
	Slug        string `json:"slug"`
	ModuleKind  string `json:"moduleKind"`
	Description string `json:"description"`
}
type PlanStageInput struct {
	ID              string                            `json:"id"`
	Title           string                            `json:"title"`
	Action          string                            `json:"action"`
	ModuleTestID    string                            `json:"moduleTestId,omitempty"`
	ModuleVersionID string                            `json:"moduleVersionId,omitempty"`
	Module          *PlannedModule                    `json:"module,omitempty"`
	Args            map[string]testcase.StageArgument `json:"args"`
	Bind            string                            `json:"bind,omitempty"`
}
type PlanStage struct {
	PlanStageInput
	Decomposition      *StageDecomposition `json:"decomposition,omitempty"`
	Status             string              `json:"status"`
	DraftRevision      *int                `json:"draftRevision,omitempty"`
	CandidateVersionID *string             `json:"candidateVersionId,omitempty"`
	AuthorRunID        *string             `json:"authorRunId,omitempty"`
	ValidationRunID    *string             `json:"validationRunId,omitempty"`
	Error              *string             `json:"error,omitempty"`
}
type Plan struct {
	Workflow         *Workflow   `json:"workflow,omitempty"`
	ThroughStageID   *string     `json:"throughStageId,omitempty"`
	ID               string      `json:"id"`
	TestID           string      `json:"testId"`
	EditingSessionID string      `json:"editingSessionId"`
	Revision         int         `json:"revision"`
	BaseRevision     int         `json:"baseRevision"`
	ContextRevision  int64       `json:"contextRevision"`
	Status           string      `json:"status"`
	Stages           []PlanStage `json:"stages"`
	ValidationRunID  *string     `json:"validationRunId,omitempty"`
	Error            *string     `json:"error,omitempty"`
	// ErrorCode is set when Error is a platform sentence.
	ErrorCode notice.Code `json:"errorCode,omitempty"`
}

func (p *Service) requireUseCase(ctx context.Context, q core.QueryDB, test string) error {
	kind, err := p.tests.TestKind(ctx, q, test)
	if err != nil {
		return core.DBError(err)
	}
	if kind != "usecase" {
		return core.ErrConflict
	}
	return nil
}
func (p *Service) PrepareStages(ctx context.Context, q core.QueryDB, workspace string, inputs []PlanStageInput) ([]PlanStage, error) {
	registry, err := toolregistry.Load()
	if err != nil {
		return nil, err
	}
	tool, ok := registry.Tool("propose_plan")
	if !ok {
		return nil, core.ErrInvalid
	}
	raw, err := json.Marshal(map[string]any{"stages": inputs})
	if err != nil {
		return nil, core.ErrInvalid
	}
	if _, err = toolregistry.ValidateArguments(tool, raw); err != nil {
		return nil, err
	}
	if len(inputs) < 1 || len(inputs) > 32 {
		return nil, core.ErrInvalid
	}
	stages := []PlanStage{}
	seen := map[string]bool{}
	for _, input := range inputs {
		if input.ID == "" || len(input.ID) > 64 || !core.ValidOutputText(input.Title, 1024) || seen[input.ID] || input.Args == nil {
			return nil, core.ErrInvalid
		}
		seen[input.ID] = true
		switch input.Action {
		case "reuse", "modify":
			if !core.ValidID(input.ModuleVersionID) || input.Module != nil {
				return nil, core.ErrInvalid
			}
			// Reuse reads a fixed version. Modifying a Module opens a new editing session.
			testID, err := p.tests.FindPlannableModule(ctx, q, input.ModuleVersionID, workspace, input.Action)
			if err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return nil, core.ErrInvalid
				}
				return nil, err
			}
			if input.ModuleTestID != "" && input.ModuleTestID != testID {
				return nil, core.ErrInvalid
			}
			input.ModuleTestID = testID
		case "create":
			if input.ModuleVersionID != "" || input.ModuleTestID != "" || input.Module == nil || !testcase.ValidModuleSlug(input.Module.Slug) || len(input.Module.Description) > 16384 {
				return nil, core.ErrInvalid
			}
			if input.Module.ModuleKind != "setup" && input.Module.ModuleKind != "step" && input.Module.ModuleKind != "page" {
				return nil, core.ErrInvalid
			}
		default:
			return nil, core.ErrInvalid
		}
		stages = append(stages, PlanStage{PlanStageInput: input, Status: "pending"})
	}
	// Validate all bindings without assigning persistent candidate/version IDs.
	shapes := []testcase.Stage{}
	identities := map[string]string{}
	for _, s := range stages {
		test, version := s.ModuleTestID, s.ModuleVersionID
		if s.Action == "create" {
			test = core.NewID()
			version = core.NewID()
		}
		if s.Action == "modify" {
			version = identities[test]
			if version == "" {
				version = core.NewID()
				identities[test] = version
			}
		}
		shapes = append(shapes, testcase.Stage{ID: s.ID, Title: s.Title, Kind: "module", ModuleTestID: test, ModuleVersionID: version, Args: s.Args, Bind: s.Bind})
	}
	if err := testcase.ValidateStages(shapes); err != nil {
		return nil, err
	}
	return stages, nil
}
func (p *Service) Plan(ctx context.Context, test, session string) (*Plan, error) {
	tx, err := p.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// Resolve ownership through the Test before choosing the historical branch.
	// Workspace is inherited from that same Test; a foreign session cannot match.
	kind, status, err := p.tests.ReadPlanEditingStatus(ctx, tx, test, session)
	if err != nil {
		return nil, core.DBError(err)
	}
	if kind != "usecase" {
		return nil, core.ErrConflict
	}
	if status == "published" || status == "discarded" {
		plan, err := readByEditingSession(ctx, tx, test, session)
		if errors.Is(err, core.ErrNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		s, err := p.tests.ReadEditing(ctx, tx, test, session)
		if err != nil {
			return nil, err
		}
		plan.Workflow, err = p.workflow(ctx, tx, s, testcase.DraftState{}, plan)
		return plan, err
	}
	d, s, err := p.tests.RequireEditingDraft(ctx, tx, test, session, testcase.ExistingWorkspaceWork)
	if err != nil {
		return nil, err
	}
	if err = p.requireUseCase(ctx, tx, test); err != nil {
		return nil, err
	}
	if err = p.RefreshOutcomesInTx(ctx, tx, test); err != nil {
		return nil, err
	}
	plan, err := readByEditingSession(ctx, tx, test, session)
	if errors.Is(err, core.ErrNotFound) {
		return nil, tx.Commit()
	}
	if err != nil {
		return nil, err
	}
	plan.Workflow, err = p.workflow(ctx, tx, s, d, plan)
	if err != nil {
		return nil, err
	}
	return plan, tx.Commit()
}
func (p *Service) SavePlan(ctx context.Context, test, session string, revision, planRevision int, inputs []PlanStageInput) (*Plan, error) {
	if revision < 1 || planRevision < 0 {
		return nil, core.ErrInvalid
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	result, err := p.saveInTx(ctx, tx, test, session, revision, planRevision, inputs, nil)
	if err != nil {
		return nil, err
	}
	return result, tx.Commit()
}

// ProposeInTx shares manual edit guards but binds AI provenance and context.
func (p *Service) ProposeInTx(ctx context.Context, tx *sql.Tx, test, session string, revision, planRevision int, contextRevision int64, inputs []PlanStageInput) (*Plan, error) {
	return p.saveInTx(ctx, tx, test, session, revision, planRevision, inputs, &contextRevision)
}
func (p *Service) saveInTx(ctx context.Context, tx *sql.Tx, test, session string, revision, planRevision int, inputs []PlanStageInput, expected *int64) (*Plan, error) {
	d, s, err := p.tests.RequireEditingDraft(ctx, tx, test, session)
	if err != nil {
		return nil, err
	}
	if err = p.requireUseCase(ctx, tx, test); err != nil {
		return nil, err
	}
	origin := "manual"
	if expected != nil {
		if d.ScriptOrigin != "ai" || s.ContextRevision != *expected {
			return nil, core.ErrConflict
		}
		origin = "ai"
	}
	if err = core.CheckRevision(revision, d.Revision); err != nil {
		return nil, err
	}
	if err = p.RefreshOutcomesInTx(ctx, tx, test); err != nil {
		return nil, err
	}
	current, err := lockBySessionID(ctx, tx, session)
	id := core.NewID()
	if errors.Is(err, core.ErrNotFound) {
		if planRevision != 0 {
			return nil, core.ErrConflict
		}
	} else if err != nil {
		return nil, err
	} else {
		if current.Revision != planRevision || (current.Status != "draft" && current.Status != "stopped") {
			return nil, core.ErrConflict
		}
		id = current.ID
		if _, err = tx.ExecContext(ctx, "DELETE FROM interactive_execution WHERE plan_id=$1", id); err != nil {
			return nil, err
		}
		if split, e := hasStageSplits(ctx, tx, id); e != nil {
			return nil, e
		} else if split {
			return nil, core.ErrConflict
		}
	}
	if expected != nil {
		// The delegated catalog excludes archived and deleted modules, even for reuse.
		for _, stage := range inputs {
			if stage.Action == "create" {
				continue
			}
			var module string
			if err = tx.QueryRowContext(ctx, `SELECT t.id FROM tests t JOIN test_versions v ON v.test_id=t.id
 WHERE v.id=$1 AND t.workspace_id=$2 AND t.kind='module' AND t.deleted_at IS NULL
 AND t.archived_at IS NULL AND v.module IS NOT NULL FOR SHARE OF t`, stage.ModuleVersionID, s.WorkspaceID).Scan(&module); err != nil {
				return nil, core.DBError(err)
			}
			if stage.ModuleTestID != "" && !strings.EqualFold(module, stage.ModuleTestID) {
				return nil, core.ErrInvalid
			}
		}
	}
	stages, err := p.PrepareStages(ctx, tx, s.WorkspaceID, inputs)
	if err != nil {
		return nil, err
	}
	if err = p.tests.AdvancePlanContext(ctx, tx, session); err != nil {
		return nil, err
	}
	plan, err := saveEditedPlan(ctx, tx, id, test, session, planRevision+1, d.Revision, s.ContextRevision+1, core.JSONText(stages), origin)
	if err != nil {
		return nil, err
	}
	if err = p.tests.ClearDraftSummary(ctx, tx, test); err != nil {
		return nil, err
	}
	return plan, nil
}

// Stable identifier-free templates: only JSON literals or generated local names
// enter code. Computed object keys avoid __proto__ object-literal semantics.
func (p *Service) composeUseCase(ctx context.Context, q core.QueryDB, workspace string, stages []PlanStage, planIDs ...string) (string, []testcase.Stage, error) {
	shape := []testcase.Stage{}
	for _, s := range stages {
		if s.Action != "reuse" {
			if s.Status != "ready" || s.CandidateVersionID == nil {
				return "", nil, core.ErrConflict
			}
			s.ModuleVersionID = *s.CandidateVersionID
		}
		shape = append(shape, testcase.Stage{ID: s.ID, Title: s.Title, Kind: "module", ModuleTestID: s.ModuleTestID, ModuleVersionID: s.ModuleVersionID, Args: s.Args, Bind: s.Bind})
	}
	deps, err := p.versions.ResolveModuleDependencies(ctx, q, workspace, shape, planIDs...)
	if err != nil {
		return "", nil, err
	}
	var code strings.Builder
	code.WriteString("import { test } from '@playwright/test';\n")
	aliases := map[string]string{}
	for i, dep := range deps {
		plan := ""
		if len(planIDs) > 0 {
			plan = planIDs[0]
		}
		pinned, err := p.versions.ReadPinnedModule(ctx, q, workspace, dep.ModuleTestID, dep.ModuleVersionID, plan)
		if err != nil {
			return "", nil, err
		}
		m := pinned.Module
		alias := fmt.Sprintf("_module%d", i)
		aliases[dep.ModuleVersionID] = alias
		fmt.Fprintf(&code, "import { %s as %s } from %s;\n", m.ExportName, alias, core.JSONText("@lib/"+m.Slug))
	}
	code.WriteString("test('Use Case', async ({page}) => {\n")
	results := map[string]string{}
	for i, s := range shape {
		args := []string{}
		keys := []string{}
		for key := range s.Args {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			arg := s.Args[key]
			expression := ""
			if arg.Kind == "literal" {
				var literal any
				if json.Unmarshal(arg.Value, &literal) != nil {
					return "", nil, core.ErrInvalid
				}
				expression = "JSON.parse(" + core.JSONText(core.JSONText(literal)) + ")"
			} else {
				expression = results[arg.StageID]
				if expression == "" {
					return "", nil, core.ErrInvalid
				}
				for _, part := range arg.Path {
					expression += "[" + core.JSONText(part) + "]"
				}
			}
			args = append(args, "["+core.JSONText(key)+"]: "+expression)
		}
		local := fmt.Sprintf("_stage%d", i)
		results[s.ID] = local
		fmt.Fprintf(&code, "const %s = await test.step(%s, async () => %s({page, ...{%s}}));\n", local, core.JSONText(s.Title), aliases[s.ModuleVersionID], strings.Join(args, ", "))
	}
	code.WriteString("});\n")
	if code.Len() > testcase.MaxScriptBytes {
		return "", nil, core.ErrInvalid
	}
	return code.String(), shape, nil
}

// ReadForEditing reads the Plan in the caller's interaction transaction.
func (p *Service) ReadForEditing(ctx context.Context, q core.QueryDB, testID, sessionID string) (*Plan, error) {
	return readByEditingSession(ctx, q, testID, sessionID)
}

func (p *Service) LockForEditing(ctx context.Context, tx *sql.Tx, testID, sessionID string) (*Plan, error) {
	return lockByEditingSession(ctx, tx, testID, sessionID)
}
