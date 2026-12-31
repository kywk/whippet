package bridge

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"io"
	"net/http"
	"regexp"
	"strconv"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/notice"
)

// Attachments of a formal validation attempt: PUT B/attempts/{id}/artifacts/{artifactId}.
// Bytes land in quarantine (evidence_artifacts.state); evidence acceptance releases
// only integrity-checked, secret-free report and screenshots. No URL is ever stored.
const (
	artifactLimit      = 8 << 20
	artifactTotalLimit = 24 << 20
	artifactCountLimit = 16
)

var artifactIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

var artifactTypes = map[string]string{
	"report": "application/json", "screenshot": "image/png", "trace": "application/zip", "video": "video/webm",
}

// secretShapes are credential shapes that must never reach an authorised read.
var secretShapes = []*regexp.Regexp{
	regexp.MustCompile(`wbi1[._-]?[A-Za-z0-9_-]{16,}`),
	regexp.MustCompile(`(?i)bearer\s+[A-Za-z0-9._~+/=-]{20,}`),
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`),
}

func (s *Service) registerEvidenceRoutes(mux *http.ServeMux, auth func(func(http.ResponseWriter, *http.Request, Instance)) http.Handler) {
	mux.Handle("PUT /api/agent/v1/attempts/{id}/artifacts/{artifactId}", auth(s.hArtifact))
}

type ArtifactReceipt struct {
	ArtifactID string `json:"artifactId"`
	State      string `json:"state"`
	SHA256     string `json:"sha256"`
	Bytes      int64  `json:"bytes"`
	Replayed   bool   `json:"replayed"`
}

// kindOfType maps the Content-Type the Bridge client sends to the attachment kind (the client carries no
// separate kind), so the type and the kind can never disagree.
var kindOfType = map[string]string{"application/json": "report", "image/png": "screenshot", "application/zip": "trace", "video/webm": "video"}

func (s *Service) hArtifact(w http.ResponseWriter, r *http.Request, in Instance) {
	q := r.URL.Query()
	gen, err := strconv.Atoi(q.Get("generation"))
	if err != nil {
		writeErr(w, errInvalid(notice.GenerationInvalid.Text()))
		return
	}
	ctype := r.Header.Get("Content-Type")
	kind, ok := kindOfType[ctype]
	if !ok {
		writeErr(w, trialInvalid(notice.ArtifactTypeInvalid.Text()))
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, artifactLimit+1))
	if err != nil || len(body) == 0 || len(body) > artifactLimit {
		writeErr(w, errInvalid(notice.ArtifactSizeInvalid.Text()))
		return
	}
	rec, err := s.PutArtifact(r.Context(), in, r.PathValue("id"), r.PathValue("artifactId"), ArtifactMeta{
		LeaseID: q.Get("leaseId"), Generation: gen, Kind: kind, SHA256: q.Get("sha256"), ContentType: ctype,
	}, body)
	if err != nil {
		writeErr(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, rec)
}

type ArtifactMeta struct {
	LeaseID     string
	Generation  int
	Kind        string
	SHA256      string
	ContentType string
}

// PutArtifact verifies identity, lease, size, type, digest and the actual bytes,
// then stores them quarantined. Same id and digest replays; a different digest
// for an id already stored is refused (the id and digest are the fixed key).
func (s *Service) PutArtifact(ctx context.Context, in Instance, attemptID, artifactID string, m ArtifactMeta, body []byte) (ArtifactReceipt, error) {
	if !artifactIDPattern.MatchString(artifactID) {
		return ArtifactReceipt{}, errInvalid(notice.ArtifactIDInvalid.Text())
	}
	want, ok := artifactTypes[m.Kind]
	if !ok || m.ContentType != want {
		return ArtifactReceipt{}, trialInvalid(notice.ArtifactTypeInvalid.Text())
	}
	sum := sha256.Sum256(body)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	if m.SHA256 != digest {
		return ArtifactReceipt{}, trialInvalid(notice.ArtifactDigestMismatch.Text())
	}
	if !magicOK(m.Kind, body) {
		return ArtifactReceipt{}, trialInvalid(notice.ArtifactContentMismatch.Text())
	}
	if m.Kind == "report" || m.Kind == "screenshot" {
		for _, re := range secretShapes {
			if re.Match(body) {
				return ArtifactReceipt{}, trialInvalid(notice.ArtifactSensitive.Text())
			}
		}
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return ArtifactReceipt{}, err
	}
	defer tx.Rollback()
	a, err := lockAttempt(ctx, tx, in, attemptID)
	if err != nil {
		return ArtifactReceipt{}, err
	}
	if !agentaccess.FormalStage(agentaccess.Stage(a.Stage)) {
		return ArtifactReceipt{}, trialInvalid(notice.ArtifactStageInvalid.Text())
	}
	if err = requireLive(ctx, tx, a, m.LeaseID, m.Generation); err != nil {
		return ArtifactReceipt{}, err
	}
	if a.SubmitID.Valid {
		return ArtifactReceipt{}, errStale()
	}
	var prior string
	var priorBytes int64
	err = tx.QueryRowContext(ctx, `SELECT sha256,size_bytes FROM evidence_artifacts WHERE attempt_id=$1 AND artifact_id=$2`, a.ID, artifactID).Scan(&prior, &priorBytes)
	if err == nil {
		if prior != digest {
			return ArtifactReceipt{}, errIdem()
		}
		return ArtifactReceipt{ArtifactID: artifactID, State: "quarantined", SHA256: digest, Bytes: priorBytes, Replayed: true}, nil
	}
	var count int
	var total int64
	if err = tx.QueryRowContext(ctx, `SELECT count(*),COALESCE(sum(size_bytes),0) FROM evidence_artifacts WHERE attempt_id=$1`, a.ID).Scan(&count, &total); err != nil {
		return ArtifactReceipt{}, err
	}
	if count >= artifactCountLimit || total+int64(len(body)) > artifactTotalLimit {
		return ArtifactReceipt{}, bErr(http.StatusRequestEntityTooLarge, "artifact_quota", notice.ArtifactQuota.Text())
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO evidence_artifacts(attempt_id,artifact_id,run_id,workspace_id,kind,content_type,sha256,size_bytes,content) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		a.ID, artifactID, a.RunID, a.WorkspaceID, m.Kind, m.ContentType, digest, len(body), body); err != nil {
		return ArtifactReceipt{}, err
	}
	if err = audit(ctx, tx, "bridge", in.ID, a.WorkspaceID, "bridge.artifact", "attempt", a.ID, map[string]any{"artifactId": artifactID, "kind": m.Kind, "bytes": len(body), "sha256": digest}); err != nil {
		return ArtifactReceipt{}, err
	}
	if err = tx.Commit(); err != nil {
		return ArtifactReceipt{}, err
	}
	return ArtifactReceipt{ArtifactID: artifactID, State: "quarantined", SHA256: digest, Bytes: int64(len(body))}, nil
}

func magicOK(kind string, b []byte) bool {
	switch kind {
	case "report":
		return core.StrictJSONNoDuplicates(b) == nil && json.Valid(b) && bytes.HasPrefix(bytes.TrimSpace(b), []byte("{"))
	case "screenshot":
		return bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n"))
	case "trace":
		return bytes.HasPrefix(b, []byte("PK"))
	case "video":
		return bytes.HasPrefix(b, []byte{0x1a, 0x45, 0xdf, 0xa3})
	}
	return false
}
