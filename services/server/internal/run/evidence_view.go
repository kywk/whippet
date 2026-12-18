package run

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
)

// EvidenceView is what the QA result page shows for a validation executed by a delegated Bridge: who ran it,
// whether Whippet adopted the result, why not, and where a managed recheck stands. It never carries the
// challenge, attachment bytes or any script content.
type EvidenceView struct {
	RunID                 string                `json:"runId"`
	Delegated             bool                  `json:"delegated"`
	Evidence              *EvidenceRecord       `json:"evidence,omitempty"`
	Recheck               *EvidenceRecheck      `json:"recheck,omitempty"`
	Artifacts             []EvidenceArtifactRow `json:"artifacts"`
	EvidenceAllowsPublish bool                  `json:"evidenceAllowsPublish"`
	BlockedReason         string                `json:"blockedReason,omitempty"`
}

type EvidenceRecord struct {
	Status          string          `json:"status"`
	Reason          string          `json:"reason,omitempty"`
	ReportedStatus  string          `json:"reportedStatus,omitempty"`
	Revision        int             `json:"revision"`
	InstanceID      string          `json:"instanceId"`
	BundleHash      string          `json:"bundleHash"`
	ScriptHash      string          `json:"scriptHash"`
	EnvironmentHash string          `json:"environmentHash,omitempty"`
	ScopeRevision   int64           `json:"scopeRevision"`
	PolicyRevision  int64           `json:"policyRevision"`
	Invalidated     string          `json:"invalidated,omitempty"`
	CreatedAt       time.Time       `json:"createdAt"`
	Tests           json.RawMessage `json:"tests,omitempty"`
}

type EvidenceRecheck struct {
	RunID  string `json:"runId"`
	Status string `json:"status"`
}

type EvidenceArtifactRow struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Bytes int64  `json:"bytes"`
	State string `json:"state"`
}

// EvidenceView reads one validation Run. The caller's workspace authorisation is checked here.
func (p *Service) EvidenceView(ctx context.Context, runID string) (EvidenceView, error) {
	out := EvidenceView{RunID: runID, Artifacts: []EvidenceArtifactRow{}}
	tx, err := p.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	var ws, kind string
	var revision sql.NullInt64
	if err = tx.QueryRowContext(ctx, `SELECT workspace_id,kind,draft_revision FROM runs WHERE id=$1`, runID).Scan(&ws, &kind, &revision); err != nil {
		return out, core.DBError(err)
	}
	if err = core.AuthorizeWorkspace(ctx, ws); err != nil {
		return out, err
	}
	if kind != "validation" && kind != "run" {
		return out, core.ErrNotFound
	}
	if out.Delegated, err = runIsDelegated(ctx, tx, runID); err != nil || !out.Delegated {
		return out, err
	}
	var rec EvidenceRecord
	var reported, env, invalidated, reason, bundle, script sql.NullString
	var recheck sql.NullString
	var inv sql.NullTime
	var manifest []byte
	err = tx.QueryRowContext(ctx, `SELECT status,reason,reported_status,revision,instance_id,bundle_hash,script_hash,environment_hash,scope_revision,policy_revision,invalidated_reason,invalidated_at,created_at,manifest,recheck_run_id
 FROM execution_evidence WHERE run_id=$1`, runID).
		Scan(&rec.Status, &reason, &reported, &rec.Revision, &rec.InstanceID, &bundle, &script, &env, &rec.ScopeRevision, &rec.PolicyRevision, &invalidated, &inv, &rec.CreatedAt, &manifest, &recheck)
	switch err {
	case nil:
		rec.Reason, rec.ReportedStatus, rec.EnvironmentHash, rec.BundleHash, rec.ScriptHash = reason.String, reported.String, env.String, bundle.String, script.String
		if inv.Valid {
			rec.Invalidated = invalidated.String
		}
		var m struct {
			Doc struct {
				Tests json.RawMessage `json:"tests"`
			} `json:"doc"`
		}
		if json.Unmarshal(manifest, &m) == nil && json.Valid(m.Doc.Tests) {
			rec.Tests = m.Doc.Tests
		}
		out.Evidence = &rec
	case sql.ErrNoRows:
	default:
		return out, err
	}
	if recheck.Valid {
		r := EvidenceRecheck{RunID: recheck.String}
		if err = tx.QueryRowContext(ctx, `SELECT status FROM runs WHERE id=$1`, recheck.String).Scan(&r.Status); err != nil {
			return out, err
		}
		out.Recheck = &r
	}
	rows, err := tx.QueryContext(ctx, `SELECT a.artifact_id,a.kind,a.size_bytes,a.state FROM evidence_artifacts a JOIN execution_evidence e ON e.attempt_id=a.attempt_id WHERE e.run_id=$1 ORDER BY a.artifact_id`, runID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var a EvidenceArtifactRow
		if err = rows.Scan(&a.ID, &a.Kind, &a.Bytes, &a.State); err != nil {
			return out, err
		}
		out.Artifacts = append(out.Artifacts, a)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	if revision.Valid {
		if gerr := p.gate(ctx, tx, runID, int(revision.Int64), "", false); gerr != nil {
			if g, ok := gerr.(*GateError); ok {
				out.BlockedReason = g.Reason
			} else {
				return out, gerr
			}
		} else {
			out.EvidenceAllowsPublish = true
		}
	}
	return out, nil
}
