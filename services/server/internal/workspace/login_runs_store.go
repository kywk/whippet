package workspace

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/whippet/whippet/services/server/internal/core"
)

func recordLoginResult(ctx context.Context, q core.Execer, runID, final, reason string, receipt []byte) error {
	_, err := q.ExecContext(ctx, `UPDATE runs SET status=$2,error=$3,login_result_receipt=$4,finished_at=now(),acknowledged_at=COALESCE(acknowledged_at,now())
 WHERE id=$1`, runID, final, reason, receipt)
	return err
}

func recordResolvedRole(ctx context.Context, q core.Execer, run, roleID string) error {
	_, err := q.ExecContext(ctx, `UPDATE runs SET resolved_role_ids=CASE WHEN $2::uuid=ANY(resolved_role_ids) THEN resolved_role_ids ELSE array_append(resolved_role_ids,$2::uuid) END WHERE id=$1`, run, roleID)
	return err
}

func RecordResolvedAccount(ctx context.Context, tx *sql.Tx, runID, attemptID string, binding LoginBinding) error {
	receipt := core.JSONText([]resolvedAccountBinding{resolvedBinding(attemptID, binding)})
	_, err := tx.ExecContext(ctx, `UPDATE runs SET resolved_account_bindings=resolved_account_bindings || $2::jsonb
 WHERE id=$1 AND NOT resolved_account_bindings @> $2::jsonb`, runID, receipt)
	return err
}

func readPersistedWorkspaceLogin(ctx context.Context, q core.QueryDB, runID string) (persistedWorkspaceLogin, error) {
	var saved persistedWorkspaceLogin
	var spec, resolved []byte
	err := q.QueryRowContext(ctx, `SELECT login_verification,COALESCE(login_requested_by,''),login_requested_bootstrap,
 login_attempt_deadline,login_result_receipt,resolved_account_bindings FROM runs WHERE id=$1 AND kind=$2`, runID, WorkspaceLoginVerificationKind).
		Scan(&spec, &saved.Actor.User.ID, &saved.Actor.Bootstrap, &saved.Deadline, &saved.Receipt, &resolved)
	if err != nil {
		return saved, core.DBError(err)
	}
	if json.Unmarshal(spec, &saved.Login) != nil || saved.Login == nil || json.Unmarshal(resolved, &saved.Resolved) != nil {
		return saved, core.ErrInvalid
	}
	return saved, nil
}

func findLoginRequest(ctx context.Context, q core.QueryDB, workspace, proposalID, requestID string) (id string, login []byte, err error) {
	err = q.QueryRowContext(ctx, `SELECT id,login_verification FROM runs WHERE workspace_id=$1 AND scope_proposal_id=$2 AND login_request_id=$3`,
		workspace, proposalID, requestID).Scan(&id, &login)
	return id, login, err
}

func activeLoginRun(ctx context.Context, q core.QueryDB, id string) (active bool, err error) {
	err = q.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM runs WHERE id=$1 AND status IN ('queued','dispatched','running','collecting','cancelling'))`, id).Scan(&active)
	return active, err
}

type credentialRunState struct {
	manager, attempt sql.NullString
	status           string
	released         bool
	context          []byte
}

func accountRunOwner(ctx context.Context, q core.QueryDB, run, manager, attempt string) (workspace, kind string, err error) {
	err = q.QueryRowContext(ctx, `SELECT workspace_id,kind FROM runs WHERE id=$1 AND manager_id=$2 AND attempt_id=$3`, run, manager, attempt).
		Scan(&workspace, &kind)
	return workspace, kind, core.DBError(err)
}

func roleRunOwner(ctx context.Context, q core.QueryDB, run string) (workspace string, err error) {
	err = q.QueryRowContext(ctx, `SELECT workspace_id FROM runs WHERE id=$1`, run).Scan(&workspace)
	return workspace, core.DBError(err)
}

func lockAccountRun(ctx context.Context, q core.QueryDB, run, manager, attempt string) (state credentialRunState, err error) {
	err = q.QueryRowContext(ctx, `SELECT status,slot_released,workspace_context FROM runs
 WHERE id=$1 AND manager_id=$2 AND attempt_id=$3 FOR UPDATE`, run, manager, attempt).Scan(&state.status, &state.released, &state.context)
	return state, core.DBError(err)
}

func lockRoleRun(ctx context.Context, q core.QueryDB, run, workspace string) (state credentialRunState, err error) {
	err = q.QueryRowContext(ctx, `SELECT manager_id,attempt_id,status,slot_released,workspace_context FROM runs WHERE id=$1 AND workspace_id=$2 FOR UPDATE`,
		run, workspace).Scan(&state.manager, &state.attempt, &state.status, &state.released, &state.context)
	return state, core.DBError(err)
}

func LoadRunAccounts(ctx context.Context, q core.QueryDB, runID string) error {
	var raw, scope []byte
	var workspace string
	var attempt *string
	if err := q.QueryRowContext(ctx, `SELECT workspace_id,attempt_id,resolved_account_bindings,workspace_context FROM runs WHERE id=$1`, runID).
		Scan(&workspace, &attempt, &raw, &scope); err != nil {
		return core.DBError(err)
	}
	var used []resolvedAccountBinding
	if err := json.Unmarshal(raw, &used); err != nil || len(used) == 0 {
		return err
	}
	w, _, err := ReadCore(ctx, q, workspace, false)
	if err != nil {
		return err
	}
	snapshot, err := DecodeContext(scope)
	if err != nil {
		return err
	}
	for _, receipt := range used {
		binding := SnapshotAccountBinding(snapshot, workspace, receipt.AccountID, receipt.TargetOrigin)
		if binding == nil || receipt != resolvedBinding(core.StringValue(attempt), *binding) {
			return ErrCredentialUnavailable
		}
		if err := FormalAccountBindingAllowed(ctx, q, w, *binding); err != nil {
			return err
		}
	}
	return nil
}

func RunScopeValid(ctx context.Context, q core.QueryDB, w Workspace, id string) bool {
	var raw []byte
	var proposal *string
	if q.QueryRowContext(ctx, `SELECT workspace_context,scope_proposal_id FROM runs WHERE id=$1`, id).Scan(&raw, &proposal) != nil {
		return false
	}
	snapshot, err := DecodeContext(raw)
	if err != nil {
		return false
	}
	_, _, err = ScopeBinding(w, snapshot, proposal)
	return err == nil
}

func LoadRunRoles(ctx context.Context, q core.QueryDB, id string) error {
	var valid bool
	err := q.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT 1 FROM runs r CROSS JOIN LATERAL unnest(r.resolved_role_ids) AS resolved(role_id)
 LEFT JOIN workspace_roles role ON role.id=role_id AND role.workspace_id=r.workspace_id
 WHERE r.id=$1 AND (NOT COALESCE(role.configured,false) OR NOT EXISTS(
 SELECT 1 FROM jsonb_array_elements(r.workspace_context->'roleRefs') ref WHERE ref->>'roleId'=role.id::text AND ref->>'secretRef'=role.secret_ref::text AND (ref->>'secretVersion')::integer=role.secret_version)))`, id).Scan(&valid)
	if err != nil {
		return err
	}
	if !valid {
		return ErrCredentialUnavailable
	}
	var rolesJSON, raw []byte
	var workspace string
	if err = q.QueryRowContext(ctx, `SELECT to_json(resolved_role_ids),workspace_context,workspace_id FROM runs WHERE id=$1`, id).Scan(&rolesJSON, &raw, &workspace); err != nil {
		return err
	}
	var roles []string
	if json.Unmarshal(rolesJSON, &roles) != nil {
		return ErrCredentialUnavailable
	}
	if len(roles) == 0 {
		return LoadRunAccounts(ctx, q, id)
	}
	snapshot, err := DecodeContext(raw)
	if err != nil {
		return err
	}
	w, pid, err := ReadCore(ctx, q, workspace, false)
	if err != nil {
		return err
	}
	w, err = FillWorkspace(ctx, q, w, pid, false)
	if err != nil {
		return err
	}
	for _, roleID := range roles {
		var config *WorkspaceConfig
		if snapshot != nil {
			config = snapshot.Config
		}
		role := ConfigRole(config, roleID)
		if role == nil || !ConfirmedLogin(w, roleID, role.LoginOrigin) {
			return ErrCredentialUnavailable
		}
	}
	return LoadRunAccounts(ctx, q, id)
}
