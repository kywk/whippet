package author

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/core"
)

func lockAuthorWorkspace(ctx context.Context, q core.QueryDB, test string) *sql.Row {
	return q.QueryRowContext(ctx, `SELECT w.id,w.archive_status FROM workspaces w JOIN tests t ON t.workspace_id=w.id WHERE t.id=$1 FOR SHARE OF w`, test)
}

func insertAuthorRun(ctx context.Context, q core.Execer, run string, test string, revision int, script string, hash string, timeout int, payload string, settings string, session string, scope string, origin string, authorization *int64, proposal *string) (sql.Result, error) {
	return q.ExecContext(ctx, `INSERT INTO runs(id,test_id,kind,draft_revision,script_snapshot,script_hash,timeout_ms,author_payload,workspace_settings,editing_session_id,workspace_id,workspace_context,script_origin,authorization_revision,scope_proposal_id,author_intent_checked)
 SELECT $1,$2,'author',$3,$4,$5,$6,$7,$8,$9,t.workspace_id,$10,$11,$12,$13,true FROM tests t WHERE t.id=$2`, run, test, revision, script, hash, timeout, payload, settings, session, scope, origin, authorization, proposal)
}

func insertWorkspaceAuthorRun(ctx context.Context, q core.Execer, run string, workspace string, hash string, timeout int, payload string, settings string, scope string, authorization *int64, proposal *string) (sql.Result, error) {
	return q.ExecContext(ctx, `INSERT INTO runs(id,workspace_id,test_id,kind,script_snapshot,script_hash,timeout_ms,author_payload,workspace_settings,workspace_context,script_origin,authorization_revision,scope_proposal_id,author_intent_checked)
 VALUES($1,$2,NULL,'author','',$3,$4,$5,$6,$7,'ai',$8,$9,true)`, run, workspace, hash, timeout, payload, settings, scope, authorization, proposal)
}

// LoadDispatchInput reads the original payload and Workspace scope binding.
func LoadDispatchInput(ctx context.Context, q core.QueryDB, run string) (payload, scope []byte, proposal *string, origin string, err error) {
	err = q.QueryRowContext(ctx, `SELECT author_payload,workspace_context,scope_proposal_id,script_origin FROM runs WHERE id=$1`, run).
		Scan(&payload, &scope, &proposal, &origin)
	return
}
