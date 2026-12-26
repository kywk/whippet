package run

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/access/audit"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/testcase"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

func (p *Service) CreateRun(ctx context.Context, testID string) (Run, error) {
	return p.CreateRunWithOptions(ctx, testID, RunOptions{})
}

func (p *Service) createRun(ctx context.Context, testID string, extension publishedRunExtension) (Run, error) {
	return p.createPublishedRun(ctx, testID, RunOptions{}, extension)
}

func (p *Service) CreateRunWithOptions(ctx context.Context, testID string, options RunOptions) (Run, error) {
	return p.createPublishedRun(ctx, testID, options, nil)
}

func (p *Service) createPublishedRun(ctx context.Context, testID string, options RunOptions, extension publishedRunExtension) (Run, error) {
	if options.VersionID != "" && !core.ValidID(options.VersionID) {
		return Run{}, core.ErrInvalid
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return Run{}, err
	}
	defer tx.Rollback()
	if extension != nil {
		prior, err := extension.prior(ctx, tx)
		if err != nil {
			return Run{}, err
		}
		if prior != "" {
			return Run{ID: prior}, tx.Commit()
		}
	}
	r, err := p.queuePublished(ctx, tx, testID, options, extension)
	if err != nil {
		return r, err
	}
	return r, tx.Commit()
}

func (p *Service) QueueApproved(ctx context.Context, tx *sql.Tx, testID, version string) (Run, error) {
	if !core.ValidID(version) {
		return Run{}, core.ErrInvalid
	}
	return p.queuePublished(ctx, tx, testID, RunOptions{VersionID: version}, nil)
}
func (p *Service) queuePublished(ctx context.Context, tx *sql.Tx, testID string, options RunOptions, extension publishedRunExtension) (Run, error) {
	if _, err := p.tests.LockForRun(ctx, tx, testID); err != nil {
		return Run{}, err
	}
	w, err := p.workspaces.ForTest(ctx, tx, testID)
	if err != nil {
		return Run{}, err
	}
	v, err := p.tests.VersionForRun(ctx, tx, testID, options.VersionID)
	if err != nil {
		if err == core.ErrNotFound && options.VersionID == "" {
			return Run{}, core.ErrConflict
		}
		return Run{}, err
	}
	var customReport any
	if extension == nil {
		enabled := v.HasCustomReport
		if options.CustomReport != nil {
			enabled = *options.CustomReport
		}
		if enabled {
			if !v.HasCustomReport {
				return Run{}, ErrCustomReportNotConfigured
			}
			testKind, err := p.tests.PublishedTestKind(ctx, tx, testID)
			if err != nil {
				return Run{}, err
			}
			if testKind != "test" {
				return Run{}, ErrCustomReportNotConfigured
			}
			if _, err := DecodeCustomReport(v.CustomReportSnapshot()); err != nil {
				return Run{}, err
			}
			customReport = string(v.CustomReportSnapshot())
		}
	}
	d := testcase.DraftState{Draft: testcase.Draft{TestID: v.TestID, Revision: v.Revision, Script: v.Script, EditingSessionID: core.StringValue(v.EditingSessionID), ValidationRunID: v.ValidationRunID, Module: v.Module, Stages: v.Stages, WorkspaceSettings: v.WorkspaceSettings, WorkspaceContext: v.WorkspaceContext, ScriptOrigin: v.ScriptOrigin}, Hash: core.ScriptHash(v.Script), TimeoutMS: v.WorkspaceSettings.TimeoutMS}
	bundle, err := BuildBundle(ctx, tx, d, p.validateModule)
	if err != nil {
		return Run{}, err
	}
	script, origin := v.Script, v.ScriptOrigin
	var files, metadata any
	var bundleHash *string
	if bundle != nil {
		digest, e := bundle.Hash()
		if e != nil {
			return Run{}, e
		}
		publishedHash, e := p.tests.PublishedBundleHash(ctx, tx, v.ID)
		if e != nil {
			return Run{}, e
		}
		if publishedHash == nil || *publishedHash != digest {
			return Run{}, core.ErrConflict
		}
		script, origin = bundle.Entry(), bundle.Origin()
		files, metadata = bundle.FilesJSON(), bundle.MetadataJSON()
		bundleHash = &digest
	}
	snapshot := v.WorkspaceContext
	if extension != nil && (!workspace.ConfirmedCanonical(w) || !extension.matches(w.ID, v.ID, v.WorkspaceContext)) {
		return Run{}, core.ErrConflict
	}
	auth, proposal, err := workspace.ExecutionBinding(w, origin, snapshot)
	if err != nil {
		return Run{}, err
	}
	id := core.NewID()
	input := publishedRunInsert{
		id: id, testID: testID, workspaceID: w.ID, versionID: v.ID, script: script, origin: origin,
		settings: v.WorkspaceSettings, snapshot: snapshot, authorizationRevision: auth, scopeProposalID: proposal,
		files: files, bundleHash: bundleHash, metadata: metadata, customReport: customReport,
	}
	if err := insertPublishedRun(ctx, tx, input); err != nil {
		return Run{}, err
	}
	// A plain run of a published version may be delegated to the workspace's Agent (release_run). Runs with a
	// custom report, a retest or an inspection extension stay on the managed path.
	if extension == nil && customReport == nil && p.delegateRelease != nil {
		if _, err = tx.ExecContext(ctx, "SAVEPOINT release_delegate"); err != nil {
			return Run{}, err
		}
		if derr := p.delegateRelease(ctx, tx, w.ID, id); derr != nil {
			// not eligible right now (no instance, stale probe, ...): the Run stays managed
			if _, err = tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT release_delegate"); err != nil {
				return Run{}, err
			}
		}
	}
	if extension != nil {
		if err := extension.record(ctx, tx, id); err != nil {
			return Run{}, err
		}
	}
	run, err := Read(ctx, tx, id)
	if err != nil {
		return run, err
	}

	return run, nil
}

func (p *Service) Cancel(ctx context.Context, id string) (Run, error) {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return Run{}, err
	}
	defer tx.Rollback()
	workspaceID, kind, err := readCancellation(ctx, tx, id)
	if err != nil {
		return Run{}, core.DBError(err)
	}
	if err := core.AuthorizeWorkspace(ctx, workspaceID); err != nil {
		return Run{}, err
	}
	if kind == workspace.WorkspaceLoginVerificationKind {
		if _, _, err := p.workspaces.LockSettings(ctx, tx, workspaceID); err != nil {
			return Run{}, err
		}
	} else if _, err := p.workspaces.LockWorkStatus(ctx, tx, workspaceID); err != nil {
		return Run{}, err
	}
	if err := p.cancel.CancelExternalClaim(ctx, tx, id); err != nil {
		return Run{}, err
	}
	changed, err := cancelRun(ctx, tx, id)
	if err != nil {
		return Run{}, err
	}
	if err := p.cancel.CloseRunBrowserLeases(ctx, tx, id); err != nil {
		return Run{}, err
	}
	if count, err := changed.RowsAffected(); err != nil {
		return Run{}, err
	} else if count > 0 {
		entry := audit.ForActor(core.ActorFromContext(ctx), "cancel_run", "run", id, &workspaceID)
		if err := p.cancel.Append(ctx, tx, entry, "succeeded", nil); err != nil {
			return Run{}, err
		}
	}
	run, err := Read(ctx, tx, id)
	if err != nil {
		return run, err
	}
	return run, tx.Commit()
}
