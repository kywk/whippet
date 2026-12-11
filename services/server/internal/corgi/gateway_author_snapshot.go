package corgi

import (
	"context"
	"database/sql"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/whippet/whippet/services/server/internal/agentgateway"
	"github.com/whippet/whippet/services/server/internal/core"
)

type CompanyAuthorSettings struct {
	ID                 string `json:"id"`
	Harness            string `json:"harness"`
	DomainInstructions string `json:"domainInstructions"`
}

func AuthorSource(a agentgateway.Assignment) string {
	skills := slices.Clone(a.Skills)
	slices.Sort(skills)
	tools := slices.Clone(a.Tools)
	slices.Sort(tools)
	var resources struct {
		ManifestSHA256       string `json:"manifest_sha256"`
		PolicySnapshotDigest string `json:"policy_snapshot_digest"`
	}
	_ = json.Unmarshal(a.AgentResources, &resources)
	return core.ScriptHash(core.JSONText(struct {
		AgentID, ModelID, ModelRoute, Harness, DomainInstructions string
		Skills, Tools                                             []string
		ModelRequests                                             int64
		ManifestSHA256, PolicySnapshotDigest                      string
	}{a.AgentID, a.ModelID, a.ModelRoute, a.Harness, a.DomainInstructions, skills, tools, a.ModelRequests,
		resources.ManifestSHA256, resources.PolicySnapshotDigest}))
}

func (d Dispatch) matchesAuthorSource(a agentgateway.Assignment) bool {
	// Pre-upgrade attempts never gain a company snapshot during replay.
	return d.authorSource == "" || d.authorSource == AuthorSource(a)
}

func ValidCompanyAuthorText(value string) bool {
	return len(value) <= 32768 && utf8.ValidString(value) && !strings.ContainsRune(value, 0)
}

// The caller locks the Run and its Gateway receipt. Commit a policy refusal
// with the lease identity so reconciliation can release the remote seat.
func (p *Service) pinGatewayAssignment(ctx context.Context, tx *sql.Tx, d Dispatch, a agentgateway.Assignment, nodeID string, node *agentgateway.Node) (rejected, err error) {
	if d.rejectedCapability != "" || d.attempt != nil && !d.matchesLease(a.AttemptID, nodeID, a.Version) {
		return nil, core.ErrConflict
	}
	if !a.CancelRequested && !d.matchesAssignmentWork(a) {
		return nil, core.ErrNotFound
	}
	if err = d.verifyScope(ctx, tx); err != nil {
		return nil, err
	}
	if d.kind == "author" && !a.CancelRequested && !d.matchesAuthorSource(a) {
		return core.ErrConflict, rejectGatewayAuthor(ctx, tx, d.RunID, "gateway_assignment_changed")
	}
	if d.attempt == nil {
		var snapshot any
		reason := ""
		if d.status == "queued" && !a.CancelRequested {
			harness, instructions, event := a.InlineResources()
			originalSource := AuthorSource(a)
			if event.Status == "loaded" && (harness != "" || len(instructions) > 0) {
				if d.kind == "author" {
					if harness != "" {
						a.Harness = harness
					}
					a.DomainInstructions = joinGatewayInstructions(instructions, a.DomainInstructions)
				}
				if (d.kind != "author" && len(instructions) > 0) || !ValidCompanyAuthorText(a.Harness) || !ValidCompanyAuthorText(a.DomainInstructions) {
					event.Status, event.ErrorCode = "failed", "unsupported_format"
				}
			}
			if event.Status == "failed" {
				rejected, reason = core.ErrSkillUnavailable, "gateway_resource_load_failed"
			}
			if rejected == nil && d.kind == "author" {
				var raw string
				if a.Harness != "" || a.DomainInstructions != "" || a.Skills != nil {
					if raw, err = loadAuthorPayload(ctx, tx, d.RunID); err != nil {
						return nil, err
					}
				}
				snapshot, rejected = p.author.FreezeAssignment(a, raw, originalSource)
			}
			if event.Status != "" && sha256Digest.MatchString(event.ManifestSHA256) && sha256Digest.MatchString(event.PolicySnapshotDigest) {
				if rejected != nil && event.Status == "loaded" {
					event.Status, event.ErrorCode = "failed", "load_failed"
				}
				callCtx, cancel := CallContext(ctx)
				err = node.ReportResourcesLoaded(callCtx, a.Lease, event)
				cancel()
				if err != nil {
					return nil, err
				}
			}
		}
		if err = pinAssignment(ctx, tx, d.RunID, a.AttemptID, a.Version, nodeID, a.ModelID, snapshot, a.AgentID); err != nil {
			return nil, err
		}
		if reason != "" {
			if err = recordRejectionReason(ctx, tx, d.RunID, reason); err != nil {
				return nil, err
			}
			return rejected, rejectGatewayAuthor(ctx, tx, d.RunID, reason)
		}
	}
	if a.CancelRequested {
		err = markRemoteCancelling(ctx, tx, d.RunID)
	}
	if rejected != nil {
		err = rejectGatewayAuthor(ctx, tx, d.RunID, rejected.Error())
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

var sha256Digest = regexp.MustCompile(`^[a-f0-9]{64}$`)
