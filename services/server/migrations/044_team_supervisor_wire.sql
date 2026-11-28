ALTER TABLE team_supervisors
 ADD COLUMN enabled boolean NOT NULL DEFAULT true,
 ADD COLUMN revision integer NOT NULL DEFAULT 1 CHECK (revision>0),
 ADD COLUMN operations text[] NOT NULL DEFAULT '{}',
 ADD COLUMN max_workers integer NOT NULL DEFAULT 0 CHECK (max_workers BETWEEN 0 AND 100),
 ADD COLUMN max_launches integer NOT NULL DEFAULT 0 CHECK (max_launches BETWEEN 0 AND max_workers),
 ADD COLUMN engine text,
 ADD COLUMN profile_id text,
 ADD COLUMN probe_node_id text,
 ALTER COLUMN provider DROP DEFAULT,
 ALTER COLUMN provider DROP NOT NULL,
 ALTER COLUMN model DROP DEFAULT,
 ALTER COLUMN model DROP NOT NULL;
UPDATE team_supervisors SET enabled=revoked_at IS NULL,provider=NULLIF(provider,''),model=NULLIF(model,'');
ALTER TABLE team_supervisors DROP COLUMN revoked_at,
 ADD CHECK (key_ciphertext IS NULL OR (model_source='managed' AND key_version>0));

ALTER TABLE team_supervisor_workspaces
 ADD COLUMN granted boolean NOT NULL DEFAULT true,
 ALTER COLUMN credential_id DROP NOT NULL,
 ALTER COLUMN credential_hash DROP NOT NULL,
 ADD CHECK (credential_hash IS NULL OR (credential_id IS NOT NULL AND granted));
UPDATE team_supervisor_workspaces g SET credential_hash=NULL
 FROM team_supervisors s WHERE g.supervisor_id=s.id AND NOT s.enabled;

ALTER TABLE team_supervisor_registrations
 ADD COLUMN credential_id uuid,
 ADD COLUMN heartbeat_sequence integer NOT NULL DEFAULT 0 CHECK (heartbeat_sequence>=0),
 ADD COLUMN heartbeat_receipt jsonb,
 DROP COLUMN probe_id,
 DROP COLUMN probe_config_version,
 DROP COLUMN probe_expires_at,
 DROP COLUMN probe_result,
 DROP COLUMN probe_key_resolved,
 DROP COLUMN verified_at,
 ADD CHECK ((heartbeat_sequence=0) = (heartbeat_receipt IS NULL));
UPDATE team_supervisor_registrations r SET credential_id=g.credential_id,expires_at=LEAST(r.expires_at,now())
 FROM team_supervisor_workspaces g WHERE r.supervisor_id=g.supervisor_id AND r.workspace_id=g.workspace_id;
ALTER TABLE team_supervisor_registrations ALTER COLUMN credential_id SET NOT NULL;

CREATE TABLE team_supervisor_probes (
 id uuid PRIMARY KEY,
 supervisor_id uuid NOT NULL,
 workspace_id uuid NOT NULL,
 registration_id uuid NOT NULL,
 config_version integer NOT NULL CHECK (config_version>0),
 node_id text REFERENCES managers(id),
 node_epoch uuid,
 worker_revision text,
 secret_version integer,
 runtime jsonb,
 state text NOT NULL CHECK (state IN ('pending','running','passed','failed','cancelled','timed_out')),
 reason text,
 deadline_at timestamptz NOT NULL,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 verified_at timestamptz,
 reclaimed boolean NOT NULL,
 key_resolved boolean NOT NULL DEFAULT false,
 result_status text,
 result_code text,
 FOREIGN KEY (workspace_id,supervisor_id) REFERENCES team_supervisor_workspaces(workspace_id,supervisor_id),
 CHECK (node_id IS NOT NULL OR reclaimed),
 CHECK ((node_id IS NULL) = (node_epoch IS NULL) AND (node_id IS NULL) = (worker_revision IS NULL) AND
        (node_id IS NULL) = (secret_version IS NULL) AND (node_id IS NULL) = (runtime IS NULL)),
 CHECK ((state='passed') = (verified_at IS NOT NULL))
);
CREATE UNIQUE INDEX team_one_live_probe ON team_supervisor_probes(workspace_id,supervisor_id,registration_id,config_version)
 WHERE state IN ('pending','running');
CREATE INDEX team_supervisor_probe_history ON team_supervisor_probes(workspace_id,supervisor_id,registration_id,config_version,created_at DESC,id DESC);
CREATE INDEX team_supervisor_probe_node_occupancy ON team_supervisor_probes(node_id) WHERE NOT reclaimed;
CREATE INDEX team_supervisor_probe_workspace_occupancy ON team_supervisor_probes(workspace_id) WHERE NOT reclaimed;

CREATE TABLE team_requests (
 actor_kind text NOT NULL,
 actor_id text NOT NULL,
 workspace_scope text NOT NULL,
 operation text NOT NULL,
 request_id uuid NOT NULL,
 fingerprint bytea NOT NULL,
 target_id uuid NOT NULL,
 PRIMARY KEY (actor_kind,actor_id,workspace_scope,operation,request_id)
);

ALTER TABLE site_management_audit DROP CONSTRAINT site_management_audit_actor_kind_check,
 ADD CHECK (actor_kind IN ('user','bootstrap','manager','agent_token','system','supervisor','node','worker'));
