//go:build integration

package agentaccess

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/core"
)

// TestSeedValidProbe makes instanceID dispatchable in workspaceID for tests in
// any package: it gives the instance an environment hash and chromium
// capability when missing and inserts a passed probe bound to the current
// policy scope. It is a fixture, not a probe: nothing was actually opened.
func TestSeedValidProbe(ctx context.Context, db *sql.DB, workspaceID, instanceID string) error {
	if _, err := db.ExecContext(ctx, `UPDATE agent_instances SET environment_hash=COALESCE(environment_hash,'sha256:seed'),
 capabilities=CASE WHEN capabilities->'browsers' @> '"chromium"' THEN capabilities ELSE jsonb_set(COALESCE(capabilities,'{}'::jsonb),'{browsers}','["chromium"]') END WHERE id=$1`, instanceID); err != nil {
		return err
	}
	_, err := db.ExecContext(ctx, `WITH i AS (SELECT environment_hash FROM agent_instances WHERE id=$3)
INSERT INTO execution_probes(id,workspace_id,instance_id,policy_revision,scope_revision,challenge,environment_hash,status,result,expires_at,completed_at)
SELECT $1,p.workspace_id,p.instance_id,p.revision,p.scope_revision,'seed',i.environment_hash,'passed','{"items":[]}',now()+interval '5 minutes',now()
FROM execution_policies p, i WHERE p.workspace_id=$2 AND p.instance_id=$3`, core.NewID(), workspaceID, instanceID)
	return err
}
