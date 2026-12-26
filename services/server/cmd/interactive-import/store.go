package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/lib/pq"
	"github.com/whippet/whippet/services/server/internal/core"
)

type transactionStarter interface {
	BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error)
}

func importBatch(ctx context.Context, db transactionStarter, actor string, b batch, apply bool) error {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: !apply})
	if err != nil {
		return errors.New("無法開始資料庫交易")
	}
	defer tx.Rollback()
	lock := ""
	if apply {
		lock = " FOR SHARE"
	}
	var role core.SiteRole
	if tx.QueryRowContext(ctx, `SELECT site_role FROM platform_users WHERE id=$1`+lock, actor).Scan(&role) != nil || (role != core.SiteAdmin && role != core.SuperAdmin) {
		return errors.New("無法確認平台管理員")
	}
	for i, m := range b.Identities {
		var revision int64
		err = tx.QueryRowContext(ctx, `SELECT COALESCE(e.revision,0) FROM platform_users u
 LEFT JOIN external_identity e ON e.issuer=$2 AND e.tenant=$3 AND e.subject=$4
 WHERE u.id=$1`, m.UserID, m.Issuer, m.Tenant, m.Subject).Scan(&revision)
		if err != nil || revision != m.ExpectedRevision {
			return fmt.Errorf("identities[%d] 無法確認使用者或版本", i)
		}
		if !apply {
			continue
		}
		args := []any{m.Issuer, m.Tenant, m.Subject, m.UserID, m.Enabled}
		query := `INSERT INTO external_identity(issuer,tenant,subject,user_id,enabled) VALUES($1,$2,$3,$4,$5)`
		if revision > 0 {
			query = `UPDATE external_identity SET user_id=$4,enabled=$5,revision=revision+1
 WHERE issuer=$1 AND tenant=$2 AND subject=$3 AND revision=$6`
			args = append(args, revision)
		}
		key := sha256.Sum256([]byte(core.JSONText([]string{m.Issuer, m.Tenant, m.Subject})))
		resource := map[string]any{"identityHash": fmt.Sprintf("%x", key), "userId": m.UserID, "revision": revision + 1, "enabled": m.Enabled}
		if !writeAndAudit(ctx, tx, actor, nil, "external_identity", resource, query, args...) {
			return fmt.Errorf("identities[%d] 寫入或稽核失敗", i)
		}
	}
	for i, p := range b.Policies {
		var revision int64
		err = tx.QueryRowContext(ctx, `SELECT COALESCE(p.revision,0) FROM workspaces w
 LEFT JOIN interactive_policy p ON p.workspace_id=w.id AND p.profile_id=$2
 WHERE w.id=$1`, p.WorkspaceID, p.ProfileID).Scan(&revision)
		if err != nil || revision != p.ExpectedRevision {
			return fmt.Errorf("policies[%d] 無法確認工作區或版本", i)
		}
		if !apply {
			continue
		}
		args := []any{p.WorkspaceID, p.ProfileID, p.Enabled, pq.Array(p.Tools), pq.Array(p.AllowedFields)}
		query := `INSERT INTO interactive_policy(workspace_id,profile_id,enabled,tools,allowed_fields,budget) VALUES($1,$2,$3,$4,$5,'{}')`
		if revision > 0 {
			query = `UPDATE interactive_policy SET enabled=$3,tools=$4,allowed_fields=$5,budget='{}',revision=revision+1
 WHERE workspace_id=$1 AND profile_id=$2 AND revision=$6`
			args = append(args, revision)
		}
		resource := map[string]any{"workspaceId": p.WorkspaceID, "revision": revision + 1, "enabled": p.Enabled}
		if !writeAndAudit(ctx, tx, actor, &p.ProfileID, "interactive_policy", resource, query, args...) {
			return fmt.Errorf("policies[%d] 寫入或稽核失敗", i)
		}
	}
	if apply && tx.Commit() != nil {
		return errors.New("無法確認提交結果，請先核對版本與稽核")
	}
	return nil
}

func writeAndAudit(ctx context.Context, tx *sql.Tx, actor string, profile *string, kind string, resource map[string]any, query string, args ...any) bool {
	start := time.Now()
	result, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return false
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return false
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO interactive_event
 (correlation_id,user_id,profile_id,tool,tool_version,resources,elapsed_ms,outcome)
 VALUES(gen_random_uuid(),$1,$2,$3,'v1',$4,$5,'allowed')`, actor, profile, "import_"+kind, core.JSONText([]any{resource}), time.Since(start).Milliseconds())
	return err == nil
}
