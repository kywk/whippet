package modelchannel

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"strings"

	"github.com/lib/pq"
)

// KeyAAD is the associated data used to seal a source key. AA-03 must seal
// with the same value when it stores a key in agent_source_secrets.
func KeyAAD(sourceID, secretRef string) []byte {
	return []byte("whippet.agent-source-key.v1:" + sourceID + ":" + secretRef)
}

// KeyOpener decrypts a stored key (workspace.SecretVault satisfies it).
type KeyOpener interface {
	OpenModelKey(aad, nonce, ciphertext []byte) (string, error)
}

// PolicyFromOrigins turns the site's allowedOrigins into an endpoint Policy.
// An entry is internal when it is written "internal:<url>", or its host is an
// IP literal, localhost, a single-label name or ends in .internal/.local/.lan/.corp.
func PolicyFromOrigins(origins []string) Policy {
	var p Policy
	for _, o := range origins {
		o = strings.TrimSpace(o)
		internal := false
		if strings.HasPrefix(o, "internal:") {
			o, internal = strings.TrimPrefix(o, "internal:"), true
		}
		u, err := parseBase(o, true)
		if err != nil {
			continue
		}
		host := u.Hostname()
		if ip, err := netip.ParseAddr(host); err == nil {
			internal = internal || !publicAddr(ip)
		} else if !strings.Contains(host, ".") || host == "localhost" {
			internal = true
		} else {
			for _, s := range []string{".internal", ".local", ".lan", ".corp", ".intranet"} {
				internal = internal || strings.HasSuffix(host, s)
			}
		}
		p.ApprovedBaseURLs = append(p.ApprovedBaseURLs, u.String())
		if internal {
			p.InternalHosts = append(p.InternalHosts, net.JoinHostPort(host, portOf(u.Scheme, u.Port())))
		}
	}
	return p
}

func portOf(scheme, port string) string {
	if port != "" {
		return port
	}
	return defaultPort(scheme)
}

// PGStore implements Store on the agent-access tables. It only reads.
type PGStore struct {
	DB   *sql.DB
	Keys KeyOpener
	// ToolLimits derives the frozen task limits for a Run (assembly supplies
	// it from the author payload).
	ToolLimits func(ctx context.Context, runID string) (Limits, error)
}

func (s PGStore) Active(ctx context.Context, runID, attemptID, managerID string) (Attempt, error) {
	a := Attempt{RunID: runID, AttemptID: attemptID, ManagerID: managerID}
	err := s.DB.QueryRowContext(ctx, `SELECT r.workspace_id,d.source_id,d.source_version
 FROM runs r JOIN agent_dispatches d ON d.run_id=r.id
 JOIN agent_sources a ON a.id=d.source_id
 WHERE r.id=$1 AND r.attempt_id=$2 AND r.manager_id=$3 AND r.status IN ('dispatched','running')
 AND d.source_kind='direct' AND d.execution='managed' AND a.kind='direct' AND a.enabled
 AND (d.role = ANY(a.roles))
 AND ((a.scope='workspace' AND a.owner_workspace_id=r.workspace_id)
   OR (a.scope='site' AND EXISTS(SELECT FROM source_grants g WHERE g.source_id=a.id AND g.workspace_id=r.workspace_id AND g.role=d.role)))`,
		runID, attemptID, managerID).Scan(&a.WorkspaceID, &a.SourceID, &a.SourceVersion)
	return a, err
}

func (s PGStore) Limits(ctx context.Context, runID string) (Limits, error) {
	return s.ToolLimits(ctx, runID)
}

func (s PGStore) Source(ctx context.Context, sourceID string, version int) (SourceVersion, error) {
	var v SourceVersion
	var ref sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT endpoint,protocol,model,credential_ref::text FROM agent_source_versions WHERE source_id=$1 AND version=$2`,
		sourceID, version).Scan(&v.BaseURL, &v.Protocol, &v.Model, &ref)
	if err != nil {
		return v, err
	}
	if !ref.Valid {
		return v, errors.New("modelchannel: no credential")
	}
	var nonce, sealed []byte
	err = s.DB.QueryRowContext(ctx, `SELECT nonce,ciphertext FROM agent_source_secrets WHERE secret_ref=$1 AND source_id=$2 AND revoked_at IS NULL`,
		ref.String, sourceID).Scan(&nonce, &sealed)
	if err != nil {
		return v, err
	}
	v.APIKey, err = s.Keys.OpenModelKey(KeyAAD(sourceID, ref.String), nonce, sealed)
	return v, err
}

func (s PGStore) Policy(ctx context.Context) (Policy, error) {
	var origins pq.StringArray
	if err := s.DB.QueryRowContext(ctx, `SELECT allowed_origins FROM agent_policy WHERE singleton`).Scan(&origins); err != nil {
		return Policy{}, err
	}
	return PolicyFromOrigins(origins), nil
}

// SourceConfig reads the non-secret fields of one version (probe and tests).
func SourceConfig(ctx context.Context, db *sql.DB, sourceID string, version int) (json.RawMessage, error) {
	var raw json.RawMessage
	err := db.QueryRowContext(ctx, `SELECT to_jsonb(v)-'credential_ref' FROM agent_source_versions v WHERE source_id=$1 AND version=$2`, sourceID, version).Scan(&raw)
	return raw, err
}

// CancelRevoked cancels managed direct Runs whose source was disabled, lost
// its role, or lost its workspace grant. A queued Run is cancelled at once;
// an attempt that is already running moves to cancelling so the Manager
// stops it and reclaims the seat. It returns the affected Run ids.
func (s PGStore) CancelRevoked(ctx context.Context) ([]string, error) {
	rows, err := s.DB.QueryContext(ctx, `UPDATE runs r SET cancellation_reason='source_revoked',
 status=CASE WHEN r.status='queued' THEN 'cancelled' ELSE 'cancelling' END,
 finished_at=CASE WHEN r.status='queued' THEN now() ELSE r.finished_at END
 FROM agent_dispatches d JOIN agent_sources a ON a.id=d.source_id
 WHERE d.run_id=r.id AND d.source_kind='direct' AND d.execution='managed'
 AND r.status IN ('queued','dispatched','running','collecting')
 AND NOT (a.enabled AND d.role = ANY(a.roles)
   AND ((a.scope='workspace' AND a.owner_workspace_id=r.workspace_id)
     OR (a.scope='site' AND EXISTS(SELECT FROM source_grants g WHERE g.source_id=a.id AND g.workspace_id=r.workspace_id AND g.role=d.role))))
 RETURNING r.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
