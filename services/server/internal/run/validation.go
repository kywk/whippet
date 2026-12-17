package run

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/testcase"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

func (p *Service) ReadValidationProof(ctx context.Context, tx *sql.Tx, d testcase.DraftState, lock bool) (testcase.PublicationProof, error) {
	var v testcase.PublicationProof
	if d.ValidationRunID == nil {
		return v, fmt.Errorf("%w: current revision needs validation", core.ErrConflict)
	}
	row, err := readValidationSnapshot(ctx, tx, *d.ValidationRunID, lock)
	v = row.proof
	if err != nil {
		return v, err
	}
	bundle, err := DecodeBundle(row.files, row.metadata, row.bundleHash, v.Script, v.ScriptOrigin, p.validateModule)
	if bundle != nil {
		v.Bundle = bundle
	}
	if err != nil {
		return v, err
	}
	expectedBundle, err := BuildBundle(ctx, tx, d, p.validateModule)
	if expectedBundle != nil {
		v.ExpectedBundle = expectedBundle
	}
	if err != nil {
		return v, err
	}
	v.Settings, err = workspace.DecodeSettings(row.settings)
	if err == nil {
		v.WorkspaceContext, err = workspace.DecodeContext(row.scope)
	}
	v.ReportReady = p.ReportReady(row.key, row.size)
	if err == nil {
		err = workspace.LoadRunRoles(ctx, tx, v.ID)
	}
	if err == nil {
		// A validation executed by a delegated Bridge is publishable only on accepted evidence (AA-11).
		err = p.checkDelegatedEvidence(ctx, tx, d, v, lock)
	}
	return v, err
}
