package author

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/testcase"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

// Ordered fields are the cross-language digest input. Keys/credentials are never
// part of this object. Model remains the packaged skill default; Runtime is the
// effective control-plane selection when present.
type AuthorRuntimeData struct {
	SchemaVersion       int    `json:"schemaVersion"`
	ProfileID           string `json:"profileId"`
	Engine              string `json:"engine"`
	Provider            string `json:"provider"`
	BaseURL             string `json:"baseURL"`
	Model               string `json:"model"`
	ReasoningEffort     string `json:"reasoningEffort"`
	ContextWindowTokens int    `json:"contextWindowTokens"`
	ContextInputTokens  int    `json:"contextInputTokens"`
}
type AuthorRuntime struct {
	AuthorRuntimeData
	SHA256 string `json:"sha256"`
}
type RuntimeSelection struct {
	ProfileID     string            `json:"profileId"`
	SkillProfiles map[string]string `json:"skillProfiles"`
}
type RuntimeProfile struct {
	ID                  string `json:"id"`
	Engine              string `json:"engine"`
	Provider            string `json:"provider"`
	BaseURL             string `json:"baseURL"`
	Model               string `json:"model"`
	ReasoningEffort     string `json:"reasoningEffort"`
	ContextWindowTokens int    `json:"contextWindowTokens"`
	ContextInputTokens  int    `json:"contextInputTokens"`
}

func RuntimeDigest(data AuthorRuntimeData) string {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	_ = e.Encode(data)
	return core.ScriptHash(strings.TrimSuffix(b.String(), "\n"))
}
func validRuntimeURL(value string) bool {
	if len(value) > 2048 || value == "" || strings.ContainsAny(value, "\\\"<>?#") || strings.HasSuffix(value, "/") {
		return false
	}
	for _, c := range value {
		if c < 0x21 || c > 0x7e {
			return false
		}
	}
	u, err := url.Parse(value)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && u.Opaque == "" && !strings.HasSuffix(u.Path, "/responses") && workspacedomain.ValidWebsiteURL(value)
}
func ValidRuntimeData(r AuthorRuntimeData) bool {
	return r.SchemaVersion == 1 && testcase.ValidModuleSlug(r.ProfileID) && len(r.ProfileID) <= 63 &&
		(r.Engine == "builtin" || r.Engine == "vercel" || r.Engine == "pi") && (r.Provider == "opencode" || r.Provider == "openai-responses") && validRuntimeURL(r.BaseURL) &&
		modelName.MatchString(r.Model) && !strings.HasPrefix(r.Model, "opencode-go/") &&
		(r.ReasoningEffort == "low" || r.ReasoningEffort == "medium" || r.ReasoningEffort == "high" || r.ReasoningEffort == "xhigh") &&
		(r.ContextWindowTokens >= 1024 && r.ContextWindowTokens <= 2097152 || r.ContextWindowTokens == 0 && r.Engine == "builtin") &&
		r.ContextInputTokens >= 1024 && r.ContextInputTokens <= 2097152 && (r.ContextWindowTokens == 0 || r.ContextInputTokens <= r.ContextWindowTokens) &&
		!(r.Provider == "opencode" && r.Model == "muse-spark-1.3-contributor" && r.BaseURL == "https://opencode.ai/inference/go/openai/v1" && r.ContextWindowTokens > 1048576)
}
func ValidAuthorRuntime(r *AuthorRuntime) bool {
	return r != nil && ValidRuntimeData(r.AuthorRuntimeData) && r.SHA256 == RuntimeDigest(r.AuthorRuntimeData)
}
func RuntimeProfiles() (map[string]RuntimeProfile, error) {
	out := map[string]RuntimeProfile{"builtin": {ID: "builtin", Engine: "builtin"}, "vercel": {ID: "vercel", Engine: "vercel"}}
	raw := os.Getenv("WHIPPET_AI_RUNTIME_PROFILES_JSON")
	var profiles []RuntimeProfile
	if raw != "" {
		if len(raw) > 65536 || core.StrictJSONNoDuplicates([]byte(raw)) != nil {
			return nil, core.ErrInvalid
		}
		d := json.NewDecoder(strings.NewReader(raw))
		d.DisallowUnknownFields()
		if d.Decode(&profiles) != nil || d.Decode(new(any)) != io.EOF || profiles == nil || len(profiles) > 16 {
			return nil, core.ErrInvalid
		}
	}
	for _, p := range profiles {
		r := AuthorRuntimeData{1, p.ID, p.Engine, p.Provider, p.BaseURL, p.Model, p.ReasoningEffort, p.ContextWindowTokens, p.ContextInputTokens}
		if _, exists := out[p.ID]; exists || !ValidRuntimeData(r) || p.ContextWindowTokens == 0 {
			return nil, core.ErrInvalid
		}
		out[p.ID] = p
	}
	if _, exists := out["pi"]; !exists {
		out["pi"] = RuntimeProfile{ID: "pi", Engine: "pi"}
	}
	return out, nil
}
func sortedRuntimeProfileIDs(profiles map[string]RuntimeProfile) []string {
	ids := make([]string, 0, len(profiles))
	for id := range profiles {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}
func ValidRuntimeSelection(s RuntimeSelection, profiles map[string]RuntimeProfile) bool {
	if _, ok := profiles[s.ProfileID]; !ok || s.SkillProfiles == nil || len(s.SkillProfiles) > 5 {
		return false
	}
	for skill, id := range s.SkillProfiles {
		if skill != "test-author" && skill != "workspace-author" && skill != "acceptance-summary" && skill != "module-authoring" && skill != "usecase-planner" {
			return false
		}
		if _, ok := profiles[id]; !ok {
			return false
		}
	}
	return true
}
func ResolveAuthorRuntime(input AuthorInput, selection RuntimeSelection) (*AuthorRuntime, error) {
	profiles, err := RuntimeProfiles()
	if err != nil || !ValidRuntimeSelection(selection, profiles) || input.Model == nil {
		return nil, ErrSkillUnavailable
	}
	id := selection.ProfileID
	if override := selection.SkillProfiles[input.SkillID]; override != "" {
		id = override
	}
	p := profiles[id]
	if p.Provider == "" {
		p.Provider, p.Model, p.ReasoningEffort = input.Model.Provider, input.Model.Model, input.Model.ReasoningEffort
		p.BaseURL = strings.TrimRight(os.Getenv("WHIPPET_AI_BASE_URL"), "/")
		if p.BaseURL == "" {
			p.BaseURL = "https://opencode.ai/inference/go/openai/v1"
		}
		if p.Model == "muse-spark-1.3-contributor" && p.BaseURL == "https://opencode.ai/inference/go/openai/v1" {
			p.ContextWindowTokens = 1048576
		}
		if text, present := os.LookupEnv("WHIPPET_AI_CONTEXT_WINDOW_TOKENS"); present {
			p.ContextWindowTokens, err = strconv.Atoi(text)
			if err != nil {
				return nil, ErrSkillUnavailable
			}
		}
		p.ContextInputTokens = 256 * 1024
		if p.ContextWindowTokens > 0 && p.ContextWindowTokens < p.ContextInputTokens {
			p.ContextInputTokens = p.ContextWindowTokens
		}
		if text, present := os.LookupEnv("WHIPPET_AI_CONTEXT_INPUT_TOKENS"); present {
			p.ContextInputTokens, err = strconv.Atoi(text)
			if err != nil {
				return nil, ErrSkillUnavailable
			}
		}
	}
	r := &AuthorRuntime{AuthorRuntimeData: AuthorRuntimeData{1, id, p.Engine, p.Provider, p.BaseURL, p.Model, p.ReasoningEffort, p.ContextWindowTokens, p.ContextInputTokens}}
	if !ValidRuntimeData(r.AuthorRuntimeData) {
		return nil, ErrSkillUnavailable
	}
	r.SHA256 = RuntimeDigest(r.AuthorRuntimeData)
	return r, nil
}

func SnapshotRuntime(ctx context.Context, tx *sql.Tx, workspace string, input *AuthorInput) error {
	// A controlled continuation carries the original immutable choice. Never
	// rebuild it from the current Workspace policy or an operator's new profile.
	if input.Runtime != nil {
		if !ValidAuthorRuntime(input.Runtime) {
			return core.ErrInvalid
		}
		return nil
	}
	var raw []byte
	if err := lockRuntimeSelection(ctx, tx, workspace).Scan(&raw); err != nil {
		return core.DBError(err)
	}
	var selection RuntimeSelection
	if json.Unmarshal(raw, &selection) != nil {
		return core.ErrInvalid
	}
	runtime, err := ResolveAuthorRuntime(*input, selection)
	if err != nil {
		return err
	}
	input.Runtime = runtime
	return nil
}
func (p *Service[R]) AgentRuntime(ctx context.Context, workspace string) (any, error) {
	var revision int
	var raw []byte
	if err := readRuntimeSettings(ctx, p.store.db, workspace).Scan(&revision, &raw); err != nil {
		return nil, core.DBError(err)
	}
	profiles, err := RuntimeProfiles()
	if err != nil {
		return nil, err
	}
	// Public descriptors omit endpoint and all credentials. Default model/effort
	// follow the primary skill, rather than overriding its frozen package policy.
	public := []map[string]any{}
	for _, id := range sortedRuntimeProfileIDs(profiles) {
		profile := profiles[id]
		public = append(public, map[string]any{"id": id, "engine": profile.Engine, "provider": profile.Provider, "model": profile.Model, "reasoningEffort": profile.ReasoningEffort})
	}
	return map[string]any{"workspaceId": workspace, "revision": revision, "selection": json.RawMessage(raw), "profiles": public}, nil
}
func (p *Service[R]) SetAgentRuntime(ctx context.Context, workspace string, revision int, selection RuntimeSelection) (any, error) {
	profiles, err := RuntimeProfiles()
	if !core.ValidID(workspace) || revision < 1 || err != nil || !ValidRuntimeSelection(selection, profiles) {
		return nil, core.ErrInvalid
	}
	tx, err := p.store.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	w, currentProposal, err := workspacedomain.ReadCore(ctx, tx, workspace, true)
	if err != nil {
		return nil, err
	}
	if err := w.Management.State.WorkError(); err != nil {
		return nil, err
	}
	if err = core.CheckRevision(revision, w.Revision); err != nil {
		return nil, err
	}
	var prior []byte
	if err = readRuntimeSelection(ctx, tx, workspace).Scan(&prior); err != nil {
		return nil, err
	}
	var previous RuntimeSelection
	if json.Unmarshal(prior, &previous) != nil {
		return nil, core.ErrInvalid
	}
	if core.JSONText(previous) != core.JSONText(selection) {
		if _, err = updateRuntimeSelection(ctx, tx, workspace, core.JSONText(selection), revision+1); err != nil {
			return nil, err
		}
		if err := p.workspaces.InvalidateLoginProposal(ctx, tx, workspace, currentProposal); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return p.AgentRuntime(ctx, workspace)
}
