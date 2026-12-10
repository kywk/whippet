package workspace

import (
	"context"
	"database/sql"
	"errors"

	"github.com/lib/pq"
	"github.com/whippet/whippet/services/server/internal/core"
)

const accountCredentialConfigured = `a.configured AND EXISTS (SELECT FROM workspace_secrets s
 WHERE s.workspace_id=a.workspace_id AND s.role_id=a.id AND s.secret_ref=a.secret_ref
 AND s.secret_version=a.secret_version AND s.revoked_at IS NULL)`

func accountCredential(ctx context.Context, q core.QueryDB, workspace, account string) (RoleRef, error) {
	ref, err := scanWorkspaceRole(q.QueryRowContext(ctx, `SELECT a.id,a.secret_ref,a.secret_version,`+accountCredentialConfigured+`
 FROM workspace_roles a WHERE a.workspace_id=$1 AND a.id=$2`, workspace, account))
	if errors.Is(err, sql.ErrNoRows) {
		return RoleRef{RoleID: account}, nil
	}
	return ref, err
}

func effectiveProposalCredential(ctx context.Context, q core.QueryDB, workspace, account string, draft *proposalCredential) (RoleRef, error) {
	official, err := accountCredential(ctx, q, workspace, account)
	if err != nil || draft == nil {
		return official, err
	}
	ref := draft.candidateRef(account, official)
	if ref.Configured {
		err = q.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM workspace_secrets WHERE workspace_id=$1 AND role_id=$2
 AND secret_ref=$3 AND secret_version=$4 AND revoked_at IS NULL)`, workspace, account, ref.SecretRef, ref.SecretVersion).Scan(&ref.Configured)
	}
	return ref, err
}

type loginRunStatus struct {
	status string
	reason *string
}

func workspaceLoginProgress(ctx context.Context, q core.QueryDB, workspace string, state workspaceLoginState) (map[string]loginRunStatus, error) {
	out := make(map[string]loginRunStatus)
	var runIDs []string
	for _, sites := range state.Sites {
		for _, site := range sites {
			if site.RunID != nil && site.Proof == nil {
				runIDs = append(runIDs, *site.RunID)
			}
		}
	}
	if len(runIDs) == 0 {
		return out, nil
	}
	rows, err := q.QueryContext(ctx, `SELECT id,status,error FROM runs WHERE workspace_id=$1 AND id=ANY($2::uuid[]) AND kind=$3`,
		workspace, pq.Array(runIDs), WorkspaceLoginVerificationKind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var run loginRunStatus
		if err := rows.Scan(&id, &run.status, &run.reason); err != nil {
			return nil, err
		}
		out[id] = run
	}
	return out, rows.Err()
}

type workspaceCredentialLookup func(workspace, account string, draft *proposalCredential) (RoleRef, error)
