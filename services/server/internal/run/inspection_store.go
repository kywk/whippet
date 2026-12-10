package run

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"strings"

	"github.com/lib/pq"
	"github.com/whippet/whippet/services/server/internal/core"
)

func (s inspectionSchedule) prior(ctx context.Context, tx *sql.Tx) (string, error) {
	lock := strings.Join([]string{"whippet-inspection", s.source.WorkspaceID, s.source.Environment, s.RequestID}, "/")
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, lock); err != nil {
		return "", err
	}
	var run, test, version, target, project string
	err := tx.QueryRowContext(ctx, `SELECT i.run_id,r.test_id,r.version_id,i.target_origin,i.project_slug FROM inspection_runs i
		JOIN runs r ON r.id=i.run_id WHERE i.workspace_id=$1 AND i.environment=$2 AND i.request_id=$3`,
		s.source.WorkspaceID, s.source.Environment, s.RequestID).Scan(&run, &test, &version, &target, &project)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if test != s.test.TestID || version != s.VersionID || target != s.source.TargetOrigin || project != s.source.ProjectSlug {
		return "", core.ErrConflict
	}
	return run, nil
}

func (s inspectionSchedule) record(ctx context.Context, tx *sql.Tx, run string) error {
	expected := core.ScriptHash(s.test.TestTitle + "\x00" + s.test.AssertionTitle)
	_, err := tx.ExecContext(ctx, `INSERT INTO inspection_runs(run_id,workspace_id,environment,target_origin,project_slug,request_id,check_key,expected_assertion)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, run, s.source.WorkspaceID, s.source.Environment, s.source.TargetOrigin,
		s.source.ProjectSlug, s.RequestID, s.test.CheckKey, expected)
	return err
}

func (s retestSchedule) prior(ctx context.Context, tx *sql.Tx) (string, error) {
	key := core.JSONText([]string{"whippet-deployment-retest", s.target.ProjectSlug, s.target.Environment,
		s.target.DeploymentID, s.test.TestID, s.VersionID})
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, key); err != nil {
		return "", err
	}
	var run, workspace, revision, origin, proofPath string
	var raw []byte
	err := tx.QueryRowContext(ctx, `SELECT run_id,workspace_id,artifact_revision,target_origin,proof_path,check_plan
		FROM deployment_retests WHERE project_slug=$1 AND environment=$2 AND deployment_id=$3 AND test_id=$4 AND version_id=$5`,
		s.target.ProjectSlug, s.target.Environment, s.target.DeploymentID, s.test.TestID, s.VersionID).
		Scan(&run, &workspace, &revision, &origin, &proofPath, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var stored map[string]string
	if workspace != s.source.WorkspaceID || revision != s.target.ArtifactRevision || origin != s.target.Origin ||
		proofPath != s.target.ProofPath || json.Unmarshal(raw, &stored) != nil || !maps.Equal(stored, s.checkPlan) {
		return "", core.ErrConflict
	}
	return run, nil
}

func (s retestSchedule) record(ctx context.Context, tx *sql.Tx, run string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO deployment_retests
		(run_id,workspace_id,test_id,version_id,project_slug,environment,deployment_id,artifact_revision,target_origin,proof_path,check_plan)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, run, s.source.WorkspaceID, s.test.TestID, s.VersionID,
		s.target.ProjectSlug, s.target.Environment, s.target.DeploymentID, s.target.ArtifactRevision,
		s.target.Origin, s.target.ProofPath, core.JSONText(s.checkPlan))
	return err
}

const inspectionTerminalSelect = `SELECT r.workspace_id,r.test_id,r.id,r.attempt_id,r.version_id,i.environment,
	r.status,r.started_at,r.finished_at,i.terminal_seq,i.check_key,a.storage_key,a.size_bytes,
	COALESCE(i.observed_assertion,''),i.observed_target,
	COALESCE(r.authorization_revision=w.authorization_revision, false)
	FROM inspection_runs i JOIN runs r ON r.id=i.run_id AND r.workspace_id=i.workspace_id
	JOIN workspaces w ON w.id=i.workspace_id
	LEFT JOIN artifacts a ON a.run_id=r.id AND a.attempt_id=r.attempt_id AND a.name='report.html'
	WHERE i.workspace_id=$1 AND i.environment=$2 AND i.project_slug=$3 AND i.target_origin=$4
	  AND EXISTS (SELECT 1 FROM unnest($5::uuid[],$6::uuid[]) allowed(test_id,version_id)
	    WHERE allowed.test_id=r.test_id AND allowed.version_id=r.version_id)
	  AND i.terminal_seq IS NOT NULL
	  AND w.lifecycle='active' AND w.scope_status='confirmed'`

func (s *InspectionSource) queryArgs() []any {
	var tests, versions []string
	for _, test := range s.Tests {
		for _, version := range test.VersionIDs {
			tests = append(tests, test.TestID)
			versions = append(versions, version)
		}
	}
	return []any{s.WorkspaceID, s.Environment, s.ProjectSlug, s.TargetOrigin, pq.Array(tests), pq.Array(versions)}
}

func scanInspectionTerminal(row core.Scanner) (inspectionTerminalRow, error) {
	var item inspectionTerminalRow
	item.Purpose = "inspection"
	err := row.Scan(&item.WorkspaceID, &item.TestID, &item.RunID, &item.AttemptID, &item.VersionID, &item.Environment,
		&item.Status, &item.StartedAt, &item.FinishedAt, &item.serial, &item.checkKey, &item.reportKey, &item.reportSize,
		&item.assertion, &item.observedTarget, &item.hasCurrentScope)
	item.FinishedAt = item.FinishedAt.UTC()
	if item.StartedAt != nil {
		started := item.StartedAt.UTC()
		item.StartedAt = &started
	}
	return item, core.DBError(err)
}

func readInspectionPage(ctx context.Context, tx *sql.Tx, source *InspectionSource, after int64, limit int) ([]inspectionTerminalRow, error) {
	args := append(source.queryArgs(), after, limit)
	rows, err := tx.QueryContext(ctx, inspectionTerminalSelect+` AND i.terminal_seq>$7 ORDER BY i.terminal_seq LIMIT $8`, args...)
	if err != nil {
		return nil, err
	}
	var items []inspectionTerminalRow
	for rows.Next() {
		item, err := scanInspectionTerminal(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	return items, nil
}

func readInspectionResult(ctx context.Context, tx *sql.Tx, source *InspectionSource, id string, lock bool) (inspectionTerminalRow, error) {
	query := inspectionTerminalSelect + ` AND i.run_id=$7`
	if lock {
		query += ` FOR UPDATE OF i FOR SHARE OF w`
	}
	return scanInspectionTerminal(tx.QueryRowContext(ctx, query, append(source.queryArgs(), id)...))
}

func readInspectionLink(ctx context.Context, tx *sql.Tx, id string) (savedAttempt, savedReport string, err error) {
	err = tx.QueryRowContext(ctx, `SELECT attempt_id,report_public_id FROM inspection_report_links WHERE run_id=$1`, id).
		Scan(&savedAttempt, &savedReport)
	return
}

func writeInspectionLink(ctx context.Context, tx *sql.Tx, link InspectionLink, reportURL string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO inspection_report_links(run_id,attempt_id,report_public_id,report_url) VALUES ($1,$2,$3,$4)`,
		link.RunID, link.AttemptID, link.ReportPublicID, reportURL)
	return err
}
