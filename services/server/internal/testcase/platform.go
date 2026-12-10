package testcase

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/whippet/whippet/services/server/internal/core"
)

var moduleSlug = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)

func ValidModuleSlug(slug string) bool { return moduleSlug.MatchString(slug) }

func ValidExportName(name string) bool {
	if name == "" || strings.Contains(" await break case catch class const continue debugger default delete do else enum export extends false finally for function if implements import in instanceof interface let new null package private protected public return static super switch this throw true try typeof var void while with yield arguments eval ", " "+name+" ") {
		return false
	}
	for i, r := range name {
		if r == '_' || r == '$' || unicode.IsLetter(r) || (i > 0 && (unicode.IsDigit(r) || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Mc, r) || r == '\u200c' || r == '\u200d')) {
			continue
		}
		return false
	}
	return utf8.ValidString(name)
}

type ModuleArgumentValidator func(*Module) error

func ValidateModule(m *Module, slug string, validateArguments ModuleArgumentValidator) error {
	if m == nil || m.Slug != slug || !moduleSlug.MatchString(slug) || !ValidExportName(m.ExportName) {
		return fmt.Errorf("%w: invalid module identity", core.ErrInvalid)
	}
	if err := validateArguments(m); err != nil {
		return err
	}
	if m.ModuleKind != "setup" && m.ModuleKind != "step" && m.ModuleKind != "page" {
		return fmt.Errorf("%w: invalid module kind", core.ErrInvalid)
	}
	for _, s := range []string{m.Signature, m.Inputs, m.Returns, m.Preconditions, m.Postconditions} {
		if !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
			return core.ErrInvalid
		}
	}
	if strings.TrimSpace(m.Harness) == "" || len(m.Harness) > MaxScriptBytes || !utf8.ValidString(m.Harness) || strings.ContainsRune(m.Harness, 0) {
		return fmt.Errorf("%w: module harness required", core.ErrInvalid)
	}
	return nil
}
func ValidateStages(stages []Stage) error {
	seen := map[string]string{}
	versions := map[string]string{}
	for _, s := range stages {
		if s.ID == "" || len(s.ID) > 64 || s.Title == "" || len(s.Title) > 1024 || seen[s.ID] != "" {
			return core.ErrInvalid
		}
		switch s.Kind {
		case "inline":
			if strings.TrimSpace(s.Script) == "" || len(s.Script) > MaxScriptBytes || s.ModuleTestID != "" || s.ModuleVersionID != "" || len(s.Args) > 0 || s.Bind != "" {
				return core.ErrInvalid
			}
		case "module":
			if !core.ValidID(s.ModuleTestID) || !core.ValidID(s.ModuleVersionID) || s.Script != "" {
				return core.ErrInvalid
			}
			if prior := versions[s.ModuleTestID]; prior != "" && prior != s.ModuleVersionID {
				return fmt.Errorf("%w: one module version per bundle", core.ErrInvalid)
			}
			versions[s.ModuleTestID] = s.ModuleVersionID
			for key, arg := range s.Args {
				if key == "page" {
					return fmt.Errorf("%w: page is reserved", core.ErrInvalid)
				}
				switch arg.Kind {
				case "literal":
					if !json.Valid(arg.Value) || arg.StageID != "" || arg.Path != nil {
						return core.ErrInvalid
					}
				case "binding":
					if seen[arg.StageID] != "module" || arg.Value != nil {
						return fmt.Errorf("%w: binding must reference an earlier module stage", core.ErrInvalid)
					}
				default:
					return core.ErrInvalid
				}
			}
		default:
			return core.ErrInvalid
		}
		seen[s.ID] = s.Kind
	}
	return nil
}

// API keeps the original CreateTest path for older Store implementations.
func (s *Service) CreatePlatformTest(ctx context.Context, workspace, name, description, kind string, slug *string) (Test, error) {
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return Test{}, err
	}
	defer tx.Rollback()
	if err := s.workspaces.RequireActiveWorkspace(ctx, tx, workspace); err != nil {
		return Test{}, err
	}
	item, err := InsertPlatformTest(ctx, tx, workspace, name, description, kind, slug)
	if err != nil {
		return item, err
	}
	return item, tx.Commit()
}

func PlatformJSON(module *Module, stages []Stage) (string, string) {
	if stages == nil {
		stages = []Stage{}
	}
	m, _ := json.Marshal(module)
	s, _ := json.Marshal(stages)
	return string(m), string(s)
}

func (s *Service) SavePlatformDraft(ctx context.Context, test, session string, revision int, script string, module *Module, stages []Stage) (Draft, error) {
	if len(script) > MaxScriptBytes || !utf8.ValidString(script) || strings.ContainsRune(script, 0) {
		return Draft{}, core.ErrInvalid
	}
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return Draft{}, err
	}
	defer tx.Rollback()
	d, _, err := RequireEditingDraft(ctx, tx, test, session)
	if err != nil {
		return Draft{}, err
	}
	if err = core.CheckRevision(revision, d.Revision); err != nil {
		return Draft{}, err
	}
	kind, slug, err := readPlatformTestKind(ctx, tx, test)
	if err != nil {
		return Draft{}, err
	}
	switch kind {
	case "module":
		if len(stages) != 0 {
			return Draft{}, core.ErrInvalid
		}
		if err = ValidateModule(module, core.StringValue(slug), s.validateModule); err != nil {
			return Draft{}, err
		}
	case "usecase":
		return Draft{}, fmt.Errorf("%w: Use Case editing requires the Compose workflow", core.ErrConflict)
	default:
		return Draft{}, core.ErrInvalid
	}
	m, stageJSON := PlatformJSON(module, stages)
	oldM, oldS := PlatformJSON(d.Module, d.Stages)
	if script == d.Script && m == oldM && stageJSON == oldS {
		return d.Draft, nil
	}
	if err := savePlatformRevision(ctx, tx, d, script, m, stageJSON); err != nil {
		return Draft{}, err
	}
	d, err = ReadDraftState(ctx, tx, test)
	if err != nil {
		return Draft{}, err
	}
	if err = tx.Commit(); err != nil {
		return Draft{}, err
	}
	return d.Draft, nil
}

// Resolve exact immutable versions, never tests.published_version_id. The caller
// supplies the owning Workspace from its locked Use Case, not tool arguments.
func ResolveModuleDependencies(ctx context.Context, q core.QueryDB, readPinned PinnedModuleReader, workspace string, stages []Stage, planIDs ...string) ([]VersionDependency, error) {
	if err := ValidateStages(stages); err != nil {
		return nil, err
	}
	deps := []VersionDependency{}
	seen := map[string]bool{}
	for _, s := range stages {
		if s.Kind != "module" || seen[s.ModuleVersionID] {
			continue
		}
		plan := ""
		if len(planIDs) > 0 {
			plan = planIDs[0]
		}
		if _, err := readPinned(ctx, q, workspace, s.ModuleTestID, s.ModuleVersionID, plan); err != nil {
			return nil, err
		}
		seen[s.ModuleVersionID] = true
		deps = append(deps, VersionDependency{s.ModuleTestID, s.ModuleVersionID})
	}
	return deps, nil
}

func StagesJSON(stages []Stage) string { _, s := PlatformJSON(nil, stages); return s }

// Preserve the tagged wire shape, including an empty binding path (whole value).
