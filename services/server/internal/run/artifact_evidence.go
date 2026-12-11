package run

import (
	"context"
	"database/sql"
	"fmt"
	"io"

	"github.com/whippet/whippet/services/server/internal/core"
)

func (p *Service) ReportReady(key sql.NullString, size sql.NullInt64) bool {
	if p.artifacts == nil || !key.Valid || !size.Valid || size.Int64 <= 0 {
		return false
	}
	f, err := p.artifacts.Open(key.String)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	return err == nil && info.Mode().IsRegular() && info.Size() == size.Int64
}
func (p *Service) ReadArtifactBytes(ctx context.Context, tx *sql.Tx, runID, attemptID, name string, limit int64) ([]byte, error) {
	key, hash, size, err := readArtifactIntegrity(ctx, tx, runID, attemptID, name)
	if err != nil {
		return nil, err
	}
	if p.artifacts == nil || size <= 0 || size > limit {
		return nil, fmt.Errorf("artifact unavailable")
	}
	f, err := p.artifacts.Open(key)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) != size || core.ScriptHash(string(data)) != hash {
		return nil, fmt.Errorf("artifact integrity mismatch")
	}
	return data, nil
}

func (p *Service) PreviewScreenshotReady(ctx context.Context, tx *sql.Tx, runID, attemptID, name string) (bool, error) {
	key, size, err := p.previewScreenshot(ctx, tx, runID, attemptID, name)
	if err != nil {
		return false, err
	}
	return p.ReportReady(key, size), nil
}

func (p *Service) ReadPreviewIndex(files ArtifactStorage, artifact Artifact) ([]byte, error) {
	if files == nil || artifact.Size < 1 || artifact.Size > MaxCustomReportIndexBytes {
		return nil, core.ErrNotFound
	}
	f, err := files.Open(artifact.StorageKey)
	if err != nil {
		return nil, core.ErrNotFound
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, artifact.Size+1))
	if err != nil || int64(len(data)) != artifact.Size {
		return nil, core.ErrNotFound
	}
	return data, nil
}
