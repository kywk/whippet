package bridge

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"sort"

	"github.com/lib/pq"

	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/core"
)

// ScopedTasks adds the frozen execution scope of a delegated trial stage to the
// task snapshot: the approved origins, directory and revisions, plus (repair)
// the baseline assertions that may not be lowered. The Bridge reads only this
// block; the host and the plan can neither widen nor replace it.
type ScopedTasks struct{ Inner TaskLoader }

func (s ScopedTasks) Admit(ctx context.Context, tx *sql.Tx, c ClaimInfo) error {
	if a, ok := s.Inner.(Admitter); ok {
		return a.Admit(ctx, tx, c)
	}
	return nil
}

// BaselineAssertion is one assertion a repair must keep unchanged.
type BaselineAssertion struct {
	Fingerprint string `json:"fingerprint"`
	ID          string `json:"id"`
}

var (
	baselineID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	fingerHex  = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

// RepairBaseline reads the run's frozen baseline (runs.author_payload.repairBaseline).
// An unreadable or malformed baseline is an error, never an empty one: a repair
// without a baseline must fail closed.
func RepairBaseline(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, runID string) ([]BaselineAssertion, error) {
	var raw []byte
	if err := q.QueryRowContext(ctx, `SELECT COALESCE(author_payload->'repairBaseline','[]'::jsonb) FROM runs WHERE id=$1`, runID).Scan(&raw); err != nil {
		return nil, core.DBError(err)
	}
	var out []BaselineAssertion
	if err := json.Unmarshal(raw, &out); err != nil || len(out) > 500 {
		return nil, core.ErrInvalid
	}
	seen := map[string]bool{}
	for _, b := range out {
		if !baselineID.MatchString(b.ID) || !fingerHex.MatchString(b.Fingerprint) || seen[b.ID] {
			return nil, core.ErrInvalid
		}
		seen[b.ID] = true
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// BaselineDigest equals the Worker's baselineSetDigest: sha256 of the compact JSON of the id-sorted set.
func BaselineDigest(b []BaselineAssertion) string {
	if b == nil {
		b = []BaselineAssertion{}
	}
	sorted := append([]BaselineAssertion(nil), b...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })
	raw, _ := json.Marshal(sorted)
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:])
}

type executionScope struct {
	Stage          string                `json:"stage"`
	Origins        []string              `json:"origins"`
	Directory      agentaccess.Directory `json:"directory"`
	ScopeRevision  int64                 `json:"scopeRevision"`
	PolicyRevision int64                 `json:"policyRevision"`
	Baseline       []BaselineAssertion   `json:"baseline,omitempty"`
	BaselineDigest string                `json:"baselineDigest,omitempty"`
}

func (s ScopedTasks) Load(ctx context.Context, tx *sql.Tx, c ClaimInfo) (Task, error) {
	t, err := s.Inner.Load(ctx, tx, c)
	if err != nil || !agentaccess.TrialStage(agentaccess.Stage(c.Stage)) {
		return t, err
	}
	sc := executionScope{Stage: c.Stage}
	var dir []byte
	var origins []string
	if err = tx.QueryRowContext(ctx, `SELECT p.directory,p.origins,p.scope_revision,p.revision FROM execution_policies p WHERE p.workspace_id=$1 AND p.instance_id=$2`, c.WorkspaceID, c.InstanceID).
		Scan(&dir, pq.Array(&origins), &sc.ScopeRevision, &sc.PolicyRevision); err != nil {
		return Task{}, core.DBError(err)
	}
	if json.Unmarshal(dir, &sc.Directory) != nil {
		return Task{}, core.ErrInvalid
	}
	sc.Origins = origins
	if c.Stage == "repair" {
		if sc.Baseline, err = RepairBaseline(ctx, tx, c.RunID); err != nil {
			return Task{}, err
		}
		if len(sc.Baseline) > 0 {
			sc.BaselineDigest = BaselineDigest(sc.Baseline)
		}
	}
	var root map[string]json.RawMessage
	if json.Unmarshal(t.Payload, &root) != nil {
		return Task{}, core.ErrInvalid
	}
	raw, _ := json.Marshal(sc)
	root["executionScope"] = raw
	if t.Payload, err = json.Marshal(root); err != nil {
		return Task{}, err
	}
	return t, nil
}
