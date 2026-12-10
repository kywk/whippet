package testcase

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/whippet/whippet/services/server/internal/core"
)

type PinnedModule struct {
	Script, Origin string
	Module         Module
}

type PinnedModuleReader func(context.Context, core.QueryDB, string, string, string, string) (PinnedModule, error)

func ReadPinnedModule(ctx context.Context, q core.QueryDB, workspace, test, version, plan string, validate ModuleArgumentValidator, hashModule func(PinnedModule) (string, error)) (PinnedModule, error) {
	var m PinnedModule
	var raw []byte
	err := q.QueryRowContext(ctx, `SELECT v.script,v.script_origin,v.module FROM test_versions v JOIN tests t ON t.id=v.test_id WHERE v.id=$1 AND t.id=$2 AND t.workspace_id=$3 AND t.kind='module' AND v.module IS NOT NULL`, version, test, workspace).Scan(&m.Script, &m.Origin, &raw)
	if errors.Is(err, sql.ErrNoRows) && plan != "" {
		var hash string
		err = q.QueryRowContext(ctx, `SELECT r.script,r.script_origin,r.module,c.bundle_hash FROM plan_module_candidates c JOIN plans p ON p.id=c.plan_id JOIN tests t ON t.id=c.test_id JOIN drafts d ON d.test_id=c.test_id AND d.editing_session_id=c.editing_session_id AND d.current_revision=c.revision JOIN editing_sessions e ON e.id=c.editing_session_id AND e.status='active' AND e.context_revision=c.context_revision JOIN draft_revisions r ON r.test_id=c.test_id AND r.revision=c.revision WHERE c.id=$1 AND c.test_id=$2 AND t.workspace_id=$3 AND c.plan_id=$4 AND p.status IN ('running','composed')`, version, test, workspace, plan).Scan(&m.Script, &m.Origin, &raw, &hash)
		if err != nil {
			return m, core.DBError(err)
		}
		if json.Unmarshal(raw, &m.Module) != nil || ValidateModule(&m.Module, m.Module.Slug, validate) != nil {
			return m, core.ErrInvalid
		}
		actual, e := hashModule(m)
		if e != nil || actual != hash {
			return m, core.ErrConflict
		}
	} else if err != nil {
		return m, core.DBError(err)
	}
	if json.Unmarshal(raw, &m.Module) != nil || ValidateModule(&m.Module, m.Module.Slug, validate) != nil {
		return m, core.ErrInvalid
	}
	return m, nil
}
