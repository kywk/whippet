package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/whippet/whippet/services/server/internal/agentgateway"
)

// CompanyAuthorSettings is guidance for one author attempt. Capabilities are
// represented by the existing Whippet skill pins, tool registry and budget.
type CompanyAuthorSettings struct {
	ID                 string `json:"id"`
	Harness            string `json:"harness"`
	DomainInstructions string `json:"domainInstructions"`
}

// The enqueue-time author_payload still owns all Whippet policy and is shared
// with completion and continuation. Only the attempt's author receives this overlay.
type gatewayAuthorSnapshot struct {
	SourceSHA256  string                 `json:"sourceSha256"`
	CompanyAgent  *CompanyAuthorSettings `json:"companyAgent,omitempty"`
	Skills        []SkillSnapshot        `json:"skills,omitempty"`
	SkillFiles    SkillFileSnapshot      `json:"skillFiles,omitempty"`
	ExternalTools *[]string              `json:"externalTools,omitempty"`
}

func gatewayAuthorSource(a agentgateway.Assignment) string {
	skills := slices.Clone(a.Skills)
	slices.Sort(skills)
	tools := slices.Clone(a.Tools)
	slices.Sort(tools)
	var resources struct {
		ManifestSHA256       string `json:"manifest_sha256"`
		PolicySnapshotDigest string `json:"policy_snapshot_digest"`
	}
	_ = json.Unmarshal(a.AgentResources, &resources)
	return scriptHash(jsonText(struct {
		AgentID, ModelID, ModelRoute, Harness, DomainInstructions string
		Skills, Tools                                             []string
		ModelRequests                                             int64
		ManifestSHA256, PolicySnapshotDigest                      string
	}{a.AgentID, a.ModelID, a.ModelRoute, a.Harness, a.DomainInstructions, skills, tools, a.ModelRequests,
		resources.ManifestSHA256, resources.PolicySnapshotDigest}))
}

func (d gatewayDispatch) matchesAuthorSource(a agentgateway.Assignment) bool {
	// Pre-upgrade attempts never gain a company snapshot during replay.
	return d.authorSource == "" || d.authorSource == gatewayAuthorSource(a)
}

func validCompanyAuthorText(value string) bool {
	return len(value) <= 32768 && utf8.ValidString(value) && !strings.ContainsRune(value, 0)
}

func gatewayAuthorSkill(primary, id string) (known, supplemental bool) {
	switch id {
	case "test-author", "workspace-author", "acceptance-summary", "module-authoring", "usecase-planner", "playwright-authoring":
		return true, false
	case "usecase-healer":
		return true, primary == "test-author" || primary == "module-authoring"
	case "catalog-reuse":
		return true, primary == "usecase-planner"
	}
	return false, false
}

func freezeGatewayAuthor(a agentgateway.Assignment, input *AuthorInput) (*gatewayAuthorSnapshot, error) {
	frozen := &gatewayAuthorSnapshot{SourceSHA256: gatewayAuthorSource(a)}
	if a.Capability == gatewayAuthorCapability && !slices.Contains([]string{"builtin", "vercel", "pi"}, a.Harness) {
		return nil, ErrSkillUnavailable
	}
	if a.Capability == gatewayExternalCapability && a.Tools != nil {
		frozen.ExternalTools = &a.Tools
	}
	if a.Harness == "" && a.DomainInstructions == "" && a.Skills == nil {
		return frozen, nil // Corgi v1 also omits an explicitly empty selection.
	}
	if !agentgateway.ValidID(a.AgentID) || !validCompanyAuthorText(a.Harness) || !validCompanyAuthorText(a.DomainInstructions) ||
		input == nil || len(input.Skills) == 0 || input.Skills[0].ID != input.SkillID {
		return nil, ErrSkillUnavailable
	}
	frozen.CompanyAgent = &CompanyAuthorSettings{a.AgentID, a.Harness, a.DomainInstructions}
	if a.Skills == nil {
		return frozen, nil
	}

	selected := make(map[string]bool, len(a.Skills))
	for _, id := range a.Skills {
		if selected[id] {
			return nil, ErrSkillUnavailable
		}
		selected[id] = true
	}
	for _, pin := range input.Skills {
		if !selected[pin.ID] {
			return nil, ErrSkillUnavailable
		}
		delete(selected, pin.ID)
	}
	for id := range selected {
		known, supplemental := gatewayAuthorSkill(input.SkillID, id)
		if !known {
			return nil, ErrSkillUnavailable
		}
		if !supplemental {
			delete(selected, id)
		}
	}
	if len(selected) == 0 {
		return frozen, nil
	}
	registry, err := loadToolRegistry()
	if err != nil || registry.Version != input.ToolRegistryVersion || registry.SHA256 != input.ToolRegistrySHA256 {
		return nil, ErrSkillUnavailable
	}
	root := authorSkillRoot()
	frozen.Skills = slices.Clone(input.Skills)
	frozen.SkillFiles = maps.Clone(input.SkillFiles)
	if frozen.SkillFiles == nil {
		// Older queued Runs may only have pins. Materialize their exact files
		// before extending the packet, with the same hash checks as the Worker.
		frozen.SkillFiles = make(SkillFileSnapshot)
		for _, existing := range frozen.Skills {
			_, _, files, err := loadSkill(root, existing.ID, registry)
			if err != nil {
				return nil, err
			}
			frozen.SkillFiles[existing.ID] = files
		}
	}
	for id := range selected {
		_, pin, files, err := loadSkill(root, id, registry)
		if err != nil {
			return nil, err
		}
		frozen.SkillFiles[id] = files
		frozen.Skills = append(frozen.Skills, pin)
	}
	// The primary controls model, budget and output; auxiliaries are ordered by ID.
	slices.SortFunc(frozen.Skills[1:], func(a, b SkillSnapshot) int { return strings.Compare(a.ID, b.ID) })
	effective := *input
	if err := applyGatewayAuthorSnapshot(&effective, frozen); err != nil {
		return nil, err
	}
	return frozen, nil
}

func applyGatewayAuthorSnapshot(input *AuthorInput, frozen *gatewayAuthorSnapshot) error {
	if frozen == nil {
		return nil
	}
	if input == nil || !sha256Hex(frozen.SourceSHA256) {
		return ErrSkillUnavailable
	}
	if frozen.Skills != nil {
		input.Skills, input.SkillFiles = frozen.Skills, frozen.SkillFiles
		if input.SkillFiles == nil || len(input.Skills) == 0 || input.Skills[0].ID != input.SkillID ||
			input.Skills[0].Version != input.SkillVersion || !validSkillFiles(*input) {
			return ErrSkillUnavailable
		}
	}
	input.CompanyAgent = frozen.CompanyAgent
	if agent := frozen.CompanyAgent; agent != nil && input.Runtime != nil && slices.Contains([]string{"builtin", "vercel", "pi"}, agent.Harness) {
		runtime := *input.Runtime
		runtime.Engine = agent.Harness
		if runtime.Engine != "builtin" && runtime.ContextWindowTokens == 0 {
			runtime.ContextWindowTokens = runtime.ContextInputTokens
		}
		runtime.SHA256 = runtimeDigest(runtime.AuthorRuntimeData)
		input.Runtime = &runtime
	}
	return nil
}

func decodeGatewayAuthorSnapshot(input *AuthorInput, raw []byte) error {
	if raw == nil {
		return nil
	}
	var snapshot gatewayAuthorSnapshot
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		return ErrSkillUnavailable
	}
	return applyGatewayAuthorSnapshot(input, &snapshot)
}

func rejectGatewayAuthor(ctx context.Context, q managementExecer, run, reason string) error {
	_, err := q.ExecContext(ctx, `UPDATE runs SET status='cancelling',error=$2
		WHERE id=$1 AND status IN ('queued','dispatched','running','collecting')`, run, reason)
	return err
}

// The caller locks the Run and its Gateway receipt. Commit a policy refusal
// with the lease identity so reconciliation can release the remote seat.
func pinGatewayAssignment(ctx context.Context, tx *sql.Tx, d gatewayDispatch, a agentgateway.Assignment, nodeID string, node *agentgateway.Node) (rejected, err error) {
	if d.rejectedCapability != "" || d.attempt != nil && !d.matchesLease(a.AttemptID, nodeID, a.Version) {
		return nil, ErrConflict
	}
	if !a.CancelRequested && !d.matchesAssignmentWork(a) {
		return nil, ErrNotFound
	}
	if err = d.verifyScope(ctx, tx); err != nil {
		return nil, err
	}
	if d.kind == "author" && !a.CancelRequested && !d.matchesAuthorSource(a) {
		return ErrConflict, rejectGatewayAuthor(ctx, tx, d.run, "gateway_assignment_changed")
	}
	if d.attempt == nil {
		var snapshot any
		reason := ""
		if d.status == "queued" && !a.CancelRequested {
			harness, domain, event := a.InlineResources()
			originalSource := gatewayAuthorSource(a)
			if event.Status == "loaded" && (len(harness) > 0 || len(domain) > 0) {
				if d.kind == "author" {
					a.DomainInstructions = joinGatewayInstructions(append(harness, domain...), a.DomainInstructions)
				}
				if d.kind != "author" || !validCompanyAuthorText(a.Harness) || !validCompanyAuthorText(a.DomainInstructions) {
					event.Status, event.ErrorCode = "failed", "unsupported_format"
				}
			}
			if event.Status == "failed" {
				rejected, reason = ErrSkillUnavailable, "gateway_resource_load_failed"
			}
			if rejected == nil && d.kind == "author" {
				var input *AuthorInput
				if a.Harness != "" || a.DomainInstructions != "" || a.Skills != nil {
					var raw string
					if err = tx.QueryRowContext(ctx, `SELECT COALESCE(author_payload::text,'') FROM runs WHERE id=$1`, d.run).Scan(&raw); err != nil {
						return nil, err
					}
					assignment := Assignment{Run: Run{Kind: "author"}}
					if decodeAssignmentAuthor(&assignment, raw) == nil {
						input = assignment.Author
					}
				}
				frozen, rejection := freezeGatewayAuthor(a, input)
				rejected = rejection
				if frozen != nil {
					frozen.SourceSHA256 = originalSource
					snapshot = jsonText(frozen)
				}
			}
			if event.Status != "" && sha256Hex(event.ManifestSHA256) && sha256Hex(event.PolicySnapshotDigest) {
				if rejected != nil && event.Status == "loaded" {
					event.Status, event.ErrorCode = "failed", "load_failed"
				}
				callCtx, cancel := gatewayCallContext(ctx)
				err = node.ReportResourcesLoaded(callCtx, a.Lease, event)
				cancel()
				if err != nil {
					return nil, err
				}
			}
		}
		if _, err = tx.ExecContext(ctx, `UPDATE gateway_author_dispatches SET gateway_attempt_id=$2,lease_version=$3,node_id=$4,
			assignment_model_id=NULLIF($5,''),author_snapshot=$6,assigned_agent_id=COALESCE(NULLIF($7,''),assigned_agent_id)
			WHERE run_id=$1`, d.run, a.AttemptID, a.Version, nodeID, a.ModelID, snapshot, a.AgentID); err != nil {
			return nil, err
		}
		if reason != "" {
			if _, err = tx.ExecContext(ctx, `UPDATE gateway_author_dispatches SET last_reason_code=$2 WHERE run_id=$1`, d.run, reason); err != nil {
				return nil, err
			}
			return rejected, rejectGatewayAuthor(ctx, tx, d.run, reason)
		}
	}
	if a.CancelRequested {
		_, err = tx.ExecContext(ctx, `UPDATE gateway_author_dispatches SET remote_cancelling=true WHERE run_id=$1`, d.run)
	}
	if rejected != nil {
		err = rejectGatewayAuthor(ctx, tx, d.run, rejected.Error())
	}
	return rejected, err
}

func joinGatewayInstructions(layer []string, prior string) string {
	if len(layer) == 0 {
		return prior
	}
	text := strings.Join(layer, "\n\n")
	if prior != "" {
		text += "\n\n" + prior
	}
	return text
}
