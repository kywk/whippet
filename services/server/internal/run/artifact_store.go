package run

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/lib/pq"
	"github.com/whippet/whippet/services/server/internal/core"
)

func (p *store) AuthorArtifactLimit(ctx context.Context, runID, attemptID string) (int64, error) {
	var kind, primary string
	err := p.db.QueryRowContext(ctx, `SELECT kind,COALESCE(author_payload->>'skillId','') FROM runs WHERE id=$1 AND attempt_id=$2`, runID, attemptID).Scan(&kind, &primary)
	if err != nil {
		return 0, err
	}
	return RunArtifactLimit("author.json", kind, primary), nil
}

func (p *store) UploadAllowed(ctx context.Context, runID, attemptID, name string) error {
	var status, kind string
	var customReportEnabled bool
	err := p.db.QueryRowContext(ctx, `SELECT status,kind,custom_report IS NOT NULL FROM runs WHERE id=$1 AND attempt_id=$2`, runID, attemptID).Scan(&status, &kind, &customReportEnabled)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return core.ErrConflict
		}
		return err
	}
	if core.Terminal(status) {
		return fmt.Errorf("%w: run is terminal", core.ErrConflict)
	}
	if !ArtifactAllowedForRun(kind, name, customReportEnabled) {
		return fmt.Errorf("%w: artifact name does not match run kind", core.ErrInvalid)
	}
	return nil
}

func (p *store) SaveArtifact(ctx context.Context, a Artifact) error {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var status, kind, primary string
	var customReportEnabled bool
	if err := tx.QueryRowContext(ctx, `SELECT status,kind,COALESCE(author_payload->>'skillId',''),custom_report IS NOT NULL FROM runs WHERE id=$1 AND attempt_id=$2 FOR UPDATE`, a.RunID, a.AttemptID).Scan(&status, &kind, &primary, &customReportEnabled); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return core.ErrConflict
		}
		return err
	}
	if core.Terminal(status) {
		return core.ErrConflict
	}
	if !ArtifactAllowedForRun(kind, a.Name, customReportEnabled) || a.Size < 0 || a.Size > RunArtifactLimit(a.Name, kind, primary) {
		return fmt.Errorf("%w: invalid artifact for run kind", core.ErrInvalid)
	}
	var complete, pngs any
	if a.Name == CustomReportIndex {
		if a.customReportIndex == nil {
			return fmt.Errorf("%w: custom report index requires validated metadata", core.ErrInvalid)
		}
		complete, pngs = a.customReportIndex.complete, pq.Array(a.customReportIndex.pngs)
	}
	if IsScreenshotArtifact(a.Name) {
		// The Run row remains locked, serializing the quota check with all uploads.
		// Exclude this name so an identical upload retry does not consume another slot.
		var count, total int64
		if err := tx.QueryRowContext(ctx, `SELECT count(*),COALESCE(sum(size_bytes),0) FROM artifacts
            WHERE run_id=$1 AND name ~ '^data/[0-9a-f]{40}[.]png$' AND name<>$2`, a.RunID, a.Name).Scan(&count, &total); err != nil {
			return err
		}
		if err := checkScreenshotQuota(count, total, a.Size); err != nil {
			return err
		}
	}
	if IsEvidenceArtifact(a.Name) {
		var count, total int64
		if err := tx.QueryRowContext(ctx, `SELECT count(*),COALESCE(sum(size_bytes),0) FROM artifacts
            WHERE run_id=$1 AND name ~ '^data/[0-9a-f]{40}[.](zip|md)$' AND name<>$2`, a.RunID, a.Name).Scan(&count, &total); err != nil {
			return err
		}
		if err := checkEvidenceQuota(count, total, a.Size); err != nil {
			return err
		}
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO artifacts(run_id,name,attempt_id,storage_key,size_bytes,sha256,custom_report_index_complete,custom_report_index_pngs)
        VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT (run_id,name) DO UPDATE SET uploaded_at=artifacts.uploaded_at
        WHERE artifacts.attempt_id=EXCLUDED.attempt_id AND artifacts.sha256=EXCLUDED.sha256`,
		a.RunID, a.Name, a.AttemptID, a.StorageKey, a.Size, a.SHA256, complete, pngs)
	if err := affected(res, err); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE runs SET status='collecting' WHERE id=$1 AND status IN ('dispatched','running')`, a.RunID); err != nil {
		return err
	}
	return tx.Commit()
}

func (p *store) Artifact(ctx context.Context, runID, name string) (Artifact, error) {
	a := Artifact{RunID: runID, Name: name}
	var kind string
	var customReportEnabled bool
	if err := p.db.QueryRowContext(ctx, `SELECT kind,custom_report IS NOT NULL FROM runs WHERE id=$1`, runID).Scan(&kind, &customReportEnabled); err != nil {
		return a, core.DBError(err)
	}
	if !ArtifactAllowedForRun(kind, name, customReportEnabled) {
		if CustomReportArtifactKind(name) != "" {
			return a, core.ErrNotFound
		}
		return a, fmt.Errorf("%w: artifact name does not match run kind", core.ErrInvalid)
	}
	err := p.db.QueryRowContext(ctx, `SELECT a.attempt_id,a.storage_key,a.size_bytes,a.sha256 FROM artifacts a
        JOIN runs r ON r.id=a.run_id AND r.attempt_id=a.attempt_id WHERE a.run_id=$1 AND a.name=$2`, runID, name).
		Scan(&a.AttemptID, &a.StorageKey, &a.Size, &a.SHA256)
	return a, core.DBError(err)
}

func (p *store) ListArtifacts(ctx context.Context, runID string) ([]ArtifactInfo, error) {
	// LEFT JOIN distinguishes an unknown Run from a known Run with no saved
	// attachments, and never returns another attempt's metadata or storage paths.
	rows, err := p.db.QueryContext(ctx, `SELECT r.kind,r.custom_report IS NOT NULL,a.name,a.size_bytes FROM runs r
        LEFT JOIN artifacts a ON a.run_id=r.id AND a.attempt_id=r.attempt_id
        WHERE r.id=$1 ORDER BY a.name`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []ArtifactInfo{}
	found := false
	for rows.Next() {
		found = true
		var kind string
		var customReportEnabled bool
		var name sql.NullString
		var size sql.NullInt64
		if err := rows.Scan(&kind, &customReportEnabled, &name, &size); err != nil {
			return nil, err
		}
		if name.Valid && ArtifactAllowedForRun(kind, name.String, customReportEnabled) {
			items = append(items, ArtifactInfo{Name: name.String, Kind: CustomReportArtifactKind(name.String), Size: size.Int64, ContentType: ArtifactContentType(name.String),
				URL: "/api/runs/" + runID + "/artifacts/" + name.String})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if !found {
		return nil, core.ErrNotFound
	}
	return items, nil
}

func readArtifactIntegrity(ctx context.Context, tx *sql.Tx, runID, attemptID, name string) (key, hash string, size int64, err error) {
	err = tx.QueryRowContext(ctx, `SELECT storage_key,size_bytes,sha256 FROM artifacts WHERE run_id=$1 AND attempt_id=$2 AND name=$3`, runID, attemptID, name).Scan(&key, &size, &hash)
	return
}
