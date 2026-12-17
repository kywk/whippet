package run

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

// Why publication of a delegated validation is refused; stable codes for the Web page and tests.
const (
	GateNoEvidence    = "evidence_missing"
	GateNotAccepted   = "evidence_not_accepted"
	GateInvalidated   = "evidence_invalidated"
	GateRevision      = "revision_mismatch"
	GateBundle        = "bundle_mismatch"
	GateScope         = "scope_or_policy_changed"
	GateInstance      = "instance_unauthorized"
	GateRecheckWait   = "recheck_pending"
	GateRecheckFailed = "recheck_failed"
)

// GateError carries the refusal reason while still being a core.ErrConflict.
type GateError struct{ Reason string }

func (e *GateError) Error() string {
	return "delegated evidence does not allow publication: " + e.Reason
}
func (e *GateError) Unwrap() error { return core.ErrConflict }

// checkDelegatedEvidence is the publication gate for a validation Run that was executed by a delegated
// Bridge. A Run on the managed path has no job and passes through untouched. The publish transaction calls
// this with lock=true, so the evidence, policy and recheck rows cannot change before it commits.
func (p *Service) checkDelegatedEvidence(ctx context.Context, tx *sql.Tx, d testcase.DraftState, proof testcase.PublicationProof, lock bool) error {
	delegated, err := runIsDelegated(ctx, tx, proof.ID)
	if err != nil || !delegated {
		return err
	}
	bundle := ""
	if proof.ExpectedBundle != nil {
		h, e := proof.ExpectedBundle.Hash()
		if e != nil {
			return &GateError{GateBundle}
		}
		bundle = h
	} else {
		bundle = core.ScriptHash(proof.Script)
	}
	return p.gate(ctx, tx, proof.ID, d.Revision, bundle, lock)
}

func runIsDelegated(ctx context.Context, tx *sql.Tx, runID string) (bool, error) {
	var delegated bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM agent_dispatches WHERE run_id=$1 AND execution='delegated')`, runID).Scan(&delegated)
	return delegated, err
}

// gate decides whether the sealed validation run may be published as the given draft revision and bundle.
func (p *Service) gate(ctx context.Context, tx *sql.Tx, runID string, revision int, bundle string, lock bool) error {
	share := ""
	if lock {
		share = " FOR SHARE"
	}
	var j struct {
		workspace, instance, bundle, script string
		revision                            int
		scope, policy, account              int64
		requireRecheck                      bool
	}
	if err := tx.QueryRowContext(ctx, `SELECT workspace_id,instance_id,bundle_hash,script_hash,revision,scope_revision,policy_revision,account_revision,require_recheck FROM validation_jobs WHERE run_id=$1`+share, runID).
		Scan(&j.workspace, &j.instance, &j.bundle, &j.script, &j.revision, &j.scope, &j.policy, &j.account, &j.requireRecheck); err != nil {
		if err == sql.ErrNoRows {
			return &GateError{GateNoEvidence}
		}
		return err
	}
	var status string
	var invalidated sql.NullTime
	var recheck sql.NullString
	var evRevision int
	var evBundle, evScript string
	err := tx.QueryRowContext(ctx, `SELECT status,invalidated_at,recheck_run_id,revision,COALESCE(bundle_hash,''),COALESCE(script_hash,'') FROM execution_evidence WHERE run_id=$1 AND stage='validate'`+share, runID).
		Scan(&status, &invalidated, &recheck, &evRevision, &evBundle, &evScript)
	if err == sql.ErrNoRows {
		return &GateError{GateNoEvidence}
	}
	if err != nil {
		return err
	}
	if invalidated.Valid || status == EvidenceStale {
		return &GateError{GateInvalidated}
	}
	if status != EvidenceAccepted && status != EvidenceRequiresRecheck {
		return &GateError{GateNotAccepted}
	}
	if evRevision != revision || j.revision != revision {
		return &GateError{GateRevision}
	}
	if bundle != "" && bundle != j.bundle {
		return &GateError{GateBundle}
	}
	if evBundle != j.bundle || evScript != j.script {
		return &GateError{GateBundle}
	}
	// Scope, policy and account versions and the instance's standing authorisation are re-read now.
	var scope, policy, account int64
	var revoked sql.NullTime
	var currentRecheck bool
	var allowed bool
	if err = tx.QueryRowContext(ctx, `SELECT p.scope_revision,p.revision,p.account_revision,p.require_managed_recheck,i.revoked_at,'validate'=ANY(p.stages)
 FROM execution_policies p JOIN agent_instances i ON i.id=p.instance_id WHERE p.workspace_id=$1 AND p.instance_id=$2`+shareOf(share, "p", "i"), j.workspace, j.instance).
		Scan(&scope, &policy, &account, &currentRecheck, &revoked, &allowed); err != nil {
		return &GateError{GateInstance}
	}
	if revoked.Valid || !allowed {
		return &GateError{GateInstance}
	}
	if scope != j.scope || policy != j.policy || account != j.account {
		return &GateError{GateScope}
	}
	// requireManagedRecheck is read live: tightening the policy after acceptance still demands a recheck.
	if status == EvidenceRequiresRecheck || currentRecheck || j.requireRecheck {
		return p.checkRecheck(ctx, tx, runID, recheck, j.bundle, j.script, revision)
	}
	return nil
}

func shareOf(share, a, b string) string {
	if share == "" {
		return ""
	}
	return " FOR SHARE OF " + a + "," + b
}

// checkRecheck demands a succeeded managed validation of the very same bundle, script and revision whose
// report is stored and readable. A recheck that is unreachable (still queued or running) holds publication;
// one that failed refuses it.
func (p *Service) checkRecheck(ctx context.Context, tx *sql.Tx, sealedRun string, recheck sql.NullString, bundle, script string, revision int) error {
	id := recheck.String
	if !recheck.Valid {
		// Policy tightened after an accepted result: find or require the recheck run for the same seal.
		err := tx.QueryRowContext(ctx, `SELECT r.id FROM runs r JOIN runs s ON s.id=$1 WHERE r.kind='validation' AND r.test_id=s.test_id AND r.draft_revision=$2 AND r.bundle_hash IS NOT DISTINCT FROM s.bundle_hash
 AND r.script_hash=$3 AND r.manager_id IS NOT NULL AND r.status='succeeded' AND r.id<>s.id ORDER BY r.queue_seq DESC LIMIT 1`, sealedRun, revision, script).Scan(&id)
		if err == sql.ErrNoRows {
			return &GateError{GateRecheckWait}
		}
		if err != nil {
			return err
		}
	}
	var status, rbundle, rscript string
	var rrev int
	var key sql.NullString
	var size sql.NullInt64
	var managed, delegated bool
	err := tx.QueryRowContext(ctx, `SELECT r.status,COALESCE(r.bundle_hash,r.script_hash,''),COALESCE(r.script_hash,''),r.draft_revision,r.manager_id IS NOT NULL,
 EXISTS(SELECT 1 FROM agent_dispatches d WHERE d.run_id=r.id AND d.execution='delegated'),a.storage_key,a.size_bytes
 FROM runs r LEFT JOIN artifacts a ON a.run_id=r.id AND a.attempt_id=r.attempt_id AND a.name='report.html' WHERE r.id=$1`, id).
		Scan(&status, &rbundle, &rscript, &rrev, &managed, &delegated, &key, &size)
	if err != nil {
		return core.DBError(err)
	}
	switch status {
	case "succeeded":
	case "failed", "cancelled", "timed_out", "interrupted":
		return &GateError{GateRecheckFailed}
	default:
		return &GateError{GateRecheckWait}
	}
	if !managed || delegated || rbundle != bundle || rscript != script || rrev != revision || !p.ReportReady(key, size) {
		return &GateError{GateRecheckFailed}
	}
	return nil
}
