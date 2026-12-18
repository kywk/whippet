package run

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/core"
)

// ExpectedTest is one test Whippet requires in the evidence, with the assertions
// that must pass. It is frozen before the delegated run starts.
type ExpectedTest struct {
	ID         string   `json:"id"`
	Assertions []string `json:"assertions"`
}

var evidenceIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// DelegatedValidation seals a queued validation Run for delegated formal
// validation: it records the delegated route, freezes the expected tests and the
// binding hashes, and issues the single-use challenge. Nothing here runs a test.
type DelegatedValidation struct{ Router agentaccess.Router }

// Pick returns a recently seen, unrevoked instance of the workspace's qa-author source whose
// execution policy lists validate. ok=false means the workspace did not delegate validation.
func (d DelegatedValidation) Pick(ctx context.Context, tx *sql.Tx, workspaceID string) (string, bool, error) {
	return d.PickStage(ctx, tx, workspaceID, "validate")
}

// PickStage is Pick for any formal stage: "validate" or "release_run".
func (d DelegatedValidation) PickStage(ctx context.Context, tx *sql.Tx, workspaceID, stage string) (string, bool, error) {
	var id string
	err := tx.QueryRowContext(ctx, `SELECT i.id FROM execution_policies p JOIN agent_instances i ON i.id=p.instance_id
 WHERE p.workspace_id=$1 AND $2 = ANY(p.stages) AND i.revoked_at IS NULL AND $1::text = ANY(i.workspace_ids::text[]) AND 'qa-author' = ANY(i.roles)
 ORDER BY (i.last_seen_at IS NOT NULL AND i.last_seen_at > now()-interval '2 minutes') DESC,
  (SELECT count(*) FROM dispatch_attempts a WHERE a.instance_id=i.id AND a.state<>'closed'), i.last_seen_at DESC NULLS LAST LIMIT 1`, workspaceID, stage).Scan(&id)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	return id, err == nil, err
}

// Issue binds validation run runID to instanceID. The run must be a queued validation Run that no
// Manager holds. Route resolution rechecks assignment, policy stage and the probe eligibility.
func (d DelegatedValidation) Issue(ctx context.Context, tx *sql.Tx, runID, instanceID string) error {
	var ws, testID, kind, status, script, scriptHash string
	var draftRevision, versionNumber sql.NullInt64
	var bundle, manager sql.NullString
	var filesJSON []byte
	err := tx.QueryRowContext(ctx, `SELECT r.workspace_id,r.test_id,r.kind,r.status,r.draft_revision,v.version,r.script_snapshot,COALESCE(r.script_hash,''),r.bundle_hash,r.manager_id,r.files_snapshot
 FROM runs r LEFT JOIN test_versions v ON v.id=r.version_id WHERE r.id=$1 FOR UPDATE OF r`, runID).
		Scan(&ws, &testID, &kind, &status, &draftRevision, &versionNumber, &script, &scriptHash, &bundle, &manager, &filesJSON)
	if err != nil {
		return core.DBError(err)
	}
	// "validate" proves a draft for publication; "release_run" is a published version's own run and never proof.
	stage, revision := "validate", int(draftRevision.Int64)
	if kind == "run" {
		stage, revision = "release_run", int(versionNumber.Int64)
	}
	if (kind != "validation" && kind != "run") || status != "queued" || manager.Valid || scriptHash == "" || revision < 1 {
		return core.ErrConflict
	}
	frozen := scriptHash
	if bundle.Valid {
		frozen = bundle.String
	}
	snap, err := d.Router.ResolveRoute(ctx, tx, agentaccess.RouteRequest{WorkspaceID: ws, Role: agentaccess.RoleQAAuthor, Stage: agentaccess.Stage(stage), InstanceID: instanceID})
	if err != nil {
		return err
	}
	if snap.Execution != agentaccess.ExecutionDelegated {
		return core.ErrConflict
	}
	sum := sha256.Sum256([]byte(stage + "|" + runID + "|" + frozen))
	if _, err = d.Router.RecordDispatch(ctx, tx, runID, snap, "sha256:"+hex.EncodeToString(sum[:])); err != nil {
		return err
	}
	var scopeRev, policyRev, accountRev int64
	var env sql.NullString
	var recheck bool
	if err = tx.QueryRowContext(ctx, `SELECT scope_revision,revision,account_revision,environment_hash,require_managed_recheck FROM execution_policies WHERE workspace_id=$1 AND instance_id=$2 FOR SHARE`, ws, instanceID).
		Scan(&scopeRev, &policyRev, &accountRev, &env, &recheck); err != nil {
		return core.DBError(err)
	}
	if stage != "validate" {
		recheck = false // a recheck gates publication; a release run publishes nothing
	}
	scriptKind, tests, independent := DeriveExpected(script, filesJSON)
	raw, _ := json.Marshal(tests)
	challenge, err := newChallenge()
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO validation_jobs(run_id,workspace_id,instance_id,test_id,revision,bundle_hash,script_hash,script_kind,expected_tests,independent,challenge,environment_hash,scope_revision,policy_revision,account_revision,require_recheck)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`,
		runID, ws, instanceID, testID, revision, frozen, scriptHash, scriptKind, string(raw), independent, challenge, env, scopeRev, policyRev, accountRev, recheck); err != nil {
		return err
	}
	// A new revision supersedes every earlier formal result of the same test.
	if stage != "validate" {
		return evidenceAudit(ctx, tx, "system", "validation", ws, "validation.job_issued", runID, map[string]any{"instanceId": instanceID, "bundleHash": frozen, "revision": revision, "independent": independent, "stage": stage})
	}
	if _, err = tx.ExecContext(ctx, `UPDATE execution_evidence e SET status='stale',invalidated_at=now(),invalidated_reason='superseded_revision'
 FROM runs r WHERE r.id=e.run_id AND r.test_id=$1 AND e.status IN ('accepted','requires_recheck') AND e.revision IS DISTINCT FROM $2`, testID, revision); err != nil {
		return err
	}
	return evidenceAudit(ctx, tx, "system", "validation", ws, "validation.job_issued", runID, map[string]any{"instanceId": instanceID, "bundleHash": frozen, "revision": revision, "independent": independent})
}

func newChallenge() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "c1." + hex.EncodeToString(b), nil
}

// DeriveExpected fixes what counts for a script before anything runs. A closed-syntax plan
// ({"steps":[...]}) has an independently derivable answer: one test "main" whose required
// assertions are the ids of its expect steps. Any other script (a Playwright bundle) cannot be
// compared by Whippet itself, so no expectation is invented and the evidence needs a managed recheck.
func DeriveExpected(script string, filesJSON []byte) (kind string, tests []ExpectedTest, independent bool) {
	var plan struct {
		Steps []struct {
			Op string `json:"op"`
			ID string `json:"id"`
		} `json:"steps"`
	}
	t := strings.TrimSpace(script)
	if !strings.HasPrefix(t, "{") || json.Unmarshal([]byte(t), &plan) != nil || len(plan.Steps) == 0 {
		var files []struct{ Path, Content string }
		var others []string
		if len(filesJSON) > 0 && string(filesJSON) != "null" {
			if json.Unmarshal(filesJSON, &files) != nil {
				return "playwright", []ExpectedTest{}, false
			}
			for _, f := range files {
				if f.Path != "tests/test.spec.ts" {
					others = append(others, f.Content)
				}
			}
		}
		if tests, ok := derivePlaywright(script, others); ok {
			return "playwright", tests, true
		}
		return "playwright", []ExpectedTest{}, false
	}
	var ids []string
	seen := map[string]bool{}
	for _, s := range plan.Steps {
		if !strings.HasPrefix(s.Op, "expect") {
			continue
		}
		if !evidenceIDPattern.MatchString(s.ID) || seen[s.ID] {
			return "playwright", []ExpectedTest{}, false
		}
		seen[s.ID] = true
		ids = append(ids, s.ID)
	}
	if len(ids) == 0 {
		return "playwright", []ExpectedTest{}, false
	}
	sort.Strings(ids)
	return "plan", []ExpectedTest{{ID: "main", Assertions: ids}}, true
}

func evidenceAudit(ctx context.Context, tx *sql.Tx, actorKind, actorID, workspaceID, action, target string, detail map[string]any) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO agent_audit(actor_kind,actor_id,workspace_id,action,target_type,target_id,detail) VALUES($1,$2,$3,$4,'run',$5,$6)`,
		actorKind, actorID, workspaceID, action, target, core.JSONText(detail))
	return err
}

var _ = fmt.Sprint
