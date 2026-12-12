package plan

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

type PlanPublication struct {
	UseCaseVersion testcase.Version   `json:"usecaseVersion"`
	ModuleVersions []testcase.Version `json:"moduleVersions"`
}

func (p *Service) PublishPlan(ctx context.Context, id string, revision int, summary string) (PlanPublication, error) {
	empty := PlanPublication{}
	if revision < 1 || !core.ValidID(summary) {
		return empty, core.ErrInvalid
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	var test string
	if err = readTestID(ctx, tx, id).Scan(&test); err != nil {
		return empty, core.DBError(err)
	}
	if _, err = p.tests.LockEditingTest(ctx, tx, test); err != nil {
		return empty, err
	}
	plan, err := lockByID(ctx, tx, id)
	if err != nil {
		return empty, err
	}
	workspace, err := p.tests.ReadPlanWorkspace(ctx, tx, test)
	if err != nil {
		return empty, err
	}
	if err = checkPlanActor(ctx, tx, workspace); err != nil {
		return empty, err
	}
	var oldRevision int
	var oldSummary string
	var prior []byte
	err = readPublication(ctx, tx, id).Scan(&oldRevision, &oldSummary, &prior)
	if err == nil {
		if oldRevision != revision || oldSummary != summary {
			return empty, core.ErrConflict
		}
		var result PlanPublication
		if json.Unmarshal(prior, &result) != nil {
			return empty, core.ErrConflict
		}
		return result, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return empty, err
	}
	if plan.Revision != revision || plan.Status != "composed" {
		return empty, core.ErrConflict
	}
	d, s, err := p.tests.RequireEditingDraft(ctx, tx, test, plan.EditingSessionID)
	if err != nil {
		return empty, err
	}
	batch, err := p.buildPlanBatch(ctx, tx, plan, d, s)
	// The caller already owns the locked Plan. Missing dependencies mean
	// its reviewed snapshot is stale, not that the Plan disappeared.
	if errors.Is(err, core.ErrNotFound) || errors.Is(err, sql.ErrNoRows) {
		return empty, core.ErrConflict
	}
	if err != nil {
		return empty, err
	}
	var output, inputRaw []byte
	var hash, status string
	var released bool
	err = lockPublicationSummary(ctx, tx, summary, id).Scan(&output, &hash, &status, &released, &inputRaw)
	if err != nil || hash != batch.BatchHash || status != "succeeded" || !released || len(output) == 0 {
		return empty, core.ErrConflict
	}
	var input author.AuthorInput
	out, err := author.DecodeSummaryOutput(output)
	if err != nil || json.Unmarshal(inputRaw, &input) != nil || input.Batch == nil || input.Batch.BatchHash != hash {
		return empty, core.ErrConflict
	}
	snapshotHash, err := input.Batch.Hash()
	if err != nil || snapshotHash != hash {
		return empty, core.ErrConflict
	}
	if err = checkBatchReports(ctx, tx, batch); err != nil {
		return empty, err
	}
	result := PlanPublication{ModuleVersions: []testcase.Version{}}
	for _, module := range batch.Modules {
		if module.Mode != "candidate" {
			continue
		}
		md, ms, err := p.tests.RequireEditingDraft(ctx, tx, module.TestID, *module.EditingSessionID)
		if err != nil {
			return empty, err
		}
		if err = p.checkExecutionScope(ctx, tx, md); err != nil {
			return empty, err
		}
		description := ""
		if module.Description != nil {
			description = *module.Description
		}
		version, err := p.versions.PublishBatchVersion(ctx, tx, module.VersionID, md, ms, summary, hash, module.BundleHash, description, out.BackgroundSummary, module.Name, nil)
		if err != nil {
			return empty, err
		}
		result.ModuleVersions = append(result.ModuleVersions, version)
	}
	// All Module IDs exist before inserting immutable Use Case dependencies.
	name := out.Name
	if name == nil {
		current, err := p.tests.ReadPlanTestName(ctx, tx, test)
		if err != nil {
			return empty, err
		}
		name = &current
	}
	version, err := p.versions.PublishBatchVersion(ctx, tx, core.NewID(), d, s, summary, hash, batch.UseCase.BundleHash, out.Description, out.BackgroundSummary, *name, out.SuggestedTags)
	if err != nil {
		return empty, err
	}
	result.UseCaseVersion = version
	for _, m := range batch.Modules {
		if err = p.versions.InsertVersionDependency(ctx, tx, version.ID, m.VersionID); err != nil {
			return empty, err
		}
	}
	if err = finishPublication(ctx, tx, id); err != nil {
		return empty, err
	}
	if err = insertPublication(ctx, tx, id, revision, summary, core.JSONText(result)); err != nil {
		return empty, err
	}
	return result, tx.Commit()
}
