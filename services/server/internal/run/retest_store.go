package run

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
)

func LookupRetestTarget(ctx context.Context, q core.QueryDB, run string) (*RetestTarget, error) {
	var target RetestTarget
	err := q.QueryRowContext(ctx, `SELECT project_slug,environment,deployment_id,artifact_revision,target_origin,proof_path
		FROM deployment_retests WHERE run_id=$1`, run).Scan(&target.ProjectSlug, &target.Environment, &target.DeploymentID,
		&target.ArtifactRevision, &target.Origin, &target.ProofPath)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &target, err
}

type retestRow struct {
	result         RetestResult
	ended          *time.Time
	reportKey      sql.NullString
	reportSize     sql.NullInt64
	scopeCurrent   bool
	plan, observed []byte
}

func readRetest(ctx context.Context, tx *sql.Tx, source *InspectionSource, runID string) (retestRow, error) {
	var r retestRow
	item := &r.result
	item.Purpose = "deployment_retest"
	err := tx.QueryRowContext(ctx, `SELECT r.workspace_id,r.test_id,r.id,r.attempt_id,r.version_id,d.environment,r.status,
		r.started_at,r.finished_at,d.deployment_id,d.artifact_revision,d.check_plan,d.observation,a.storage_key,a.size_bytes,
		COALESCE(r.authorization_revision=w.authorization_revision,false)
		FROM deployment_retests d JOIN runs r ON r.id=d.run_id AND r.workspace_id=d.workspace_id
		  AND r.test_id=d.test_id AND r.version_id=d.version_id
		JOIN workspaces w ON w.id=d.workspace_id
		LEFT JOIN artifacts a ON a.run_id=r.id AND a.attempt_id=r.attempt_id AND a.name='report.html'
		WHERE d.run_id=$1 AND d.workspace_id=$2 AND d.environment=$3 AND d.project_slug=$4 AND d.target_origin=$5
		  AND d.proof_path=$6 AND w.lifecycle='active' AND w.scope_status='confirmed'`,
		runID, source.WorkspaceID, source.Environment, source.ProjectSlug, source.TargetOrigin, source.DeploymentProofPath).
		Scan(&item.WorkspaceID, &item.TestID, &item.RunID, &item.AttemptID, &item.VersionID, &item.Environment, &item.Status,
			&item.StartedAt, &r.ended, &item.DeploymentID, &item.ArtifactRevision, &r.plan, &r.observed, &r.reportKey, &r.reportSize, &r.scopeCurrent)
	return r, err
}
