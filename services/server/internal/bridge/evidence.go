package bridge

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/lib/pq"

	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/core"
)

// EvidenceOutcome is the verdict of a kind=evidence submission. Status is one of
// accepted, failed, rejected, stale, requires_recheck; Reason is a stable code.
type EvidenceOutcome struct {
	Status string
	Reason string
}

// EvidenceSink checks and records formal validation evidence inside the submit
// transaction and settles the validation Run. It returns an error only for a
// transport-level refusal; every verdict about the evidence itself (including
// rejection) is recorded and returned as an outcome so the failure is kept.
type EvidenceSink interface {
	Accept(ctx context.Context, tx *sql.Tx, l Lease, submitID string, evidence json.RawMessage) (EvidenceOutcome, error)
}

// ValidationTasks builds the task snapshot of the validate stage from the job
// Whippet froze before the run (never from the author payload): the fixed
// script or bundle, the expected tests and required assertions, the single-use
// challenge and the approved scope. Other stages pass through to Inner.
type ValidationTasks struct{ Inner TaskLoader }

func (v ValidationTasks) Admit(ctx context.Context, tx *sql.Tx, c ClaimInfo) error {
	if agentaccess.FormalStage(agentaccess.Stage(c.Stage)) {
		return nil
	}
	if a, ok := v.Inner.(Admitter); ok {
		return a.Admit(ctx, tx, c)
	}
	return nil
}

type validationTask struct {
	Kind            string          `json:"kind"`
	RunID           string          `json:"runId"`
	TestID          string          `json:"testId"`
	Revision        int             `json:"revision"`
	ScriptKind      string          `json:"scriptKind"`
	Script          string          `json:"sealedScript"`
	Files           json.RawMessage `json:"files,omitempty"`
	BundleHash      string          `json:"bundleHash"`
	ScriptHash      string          `json:"scriptHash"`
	ExpectedTests   json.RawMessage `json:"expectedTests"`
	Independent     bool            `json:"independent"`
	Challenge       string          `json:"challenge"`
	EnvironmentHash string          `json:"environmentHash"`
	Scope           executionScope  `json:"executionScope"`
	TimeoutMS       int             `json:"timeoutMs"`
	// ContextBundle is empty on purpose: the Bridge client reads the envelope shape of every claim, and a
	// validation job carries no author context, skill or tool definitions.
	ContextBundle struct{} `json:"contextBundle"`
}

func (v ValidationTasks) Load(ctx context.Context, tx *sql.Tx, c ClaimInfo) (Task, error) {
	if !agentaccess.FormalStage(agentaccess.Stage(c.Stage)) {
		return v.Inner.Load(ctx, tx, c)
	}
	t := validationTask{Kind: "validation", RunID: c.RunID, Scope: executionScope{Stage: c.Stage}}
	var files, expected []byte
	var consumed sql.NullTime
	var origins []string
	var dir []byte
	err := tx.QueryRowContext(ctx, `SELECT j.test_id,j.revision,j.script_kind,r.script_snapshot,r.files_snapshot,j.bundle_hash,j.script_hash,j.expected_tests,j.independent,j.challenge,
 COALESCE(j.environment_hash,''),j.consumed_at,r.timeout_ms,p.directory,p.origins,p.scope_revision,p.revision
 FROM validation_jobs j JOIN runs r ON r.id=j.run_id JOIN execution_policies p ON p.workspace_id=j.workspace_id AND p.instance_id=j.instance_id
 WHERE j.run_id=$1 AND j.workspace_id=$2 AND j.instance_id=$3`, c.RunID, c.WorkspaceID, c.InstanceID).
		Scan(&t.TestID, &t.Revision, &t.ScriptKind, &t.Script, &files, &t.BundleHash, &t.ScriptHash, &expected, &t.Independent, &t.Challenge, &t.EnvironmentHash, &consumed, &t.TimeoutMS,
			&dir, pq.Array(&origins), &t.Scope.ScopeRevision, &t.Scope.PolicyRevision)
	if err != nil {
		return Task{}, core.DBError(err)
	}
	if consumed.Valid || json.Unmarshal(dir, &t.Scope.Directory) != nil {
		return Task{}, core.ErrConflict
	}
	t.Scope.Origins = origins
	t.Files, t.ExpectedTests = files, expected
	payload, err := json.Marshal(t)
	if err != nil {
		return Task{}, err
	}
	return Task{Payload: payload, Revision: int64(t.Revision), Challenge: t.Challenge,
		MaxDuration: time.Duration(t.TimeoutMS)*time.Millisecond + 30*time.Second}, nil
}
