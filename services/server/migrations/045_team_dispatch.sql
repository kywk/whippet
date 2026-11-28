ALTER TABLE managers ADD COLUMN legacy_node boolean NOT NULL DEFAULT false,
 ADD COLUMN legacy_allowed boolean NOT NULL DEFAULT false,
 ADD COLUMN access_token_id uuid UNIQUE,
 ADD COLUMN access_token_hash bytea UNIQUE,
 ALTER COLUMN capacity DROP NOT NULL;
UPDATE managers SET legacy_node=true,legacy_allowed=true;
ALTER TABLE managers DROP COLUMN singleton,
 ADD PRIMARY KEY(id),
 ADD CHECK (NOT legacy_allowed OR (legacy_node AND access_token_id IS NULL)),
 ADD CHECK (access_token_hash IS NULL OR access_token_id IS NOT NULL);
CREATE UNIQUE INDEX managers_legacy_node ON managers(legacy_node) WHERE legacy_node;

ALTER TABLE workspaces ADD COLUMN team_routing_revision integer NOT NULL DEFAULT 1 CHECK (team_routing_revision>0),
 ADD COLUMN team_run_kinds text[] NOT NULL DEFAULT '{}' CHECK (team_run_kinds <@ ARRAY['run','validation','author']);
ALTER TABLE runs ADD COLUMN team_mode text CHECK (team_mode IN ('managed','external'));
ALTER TABLE team_requests ALTER COLUMN target_id TYPE text USING target_id::text;
CREATE INDEX team_runs_queue ON runs(workspace_id,id) WHERE team_mode IS NOT NULL AND status='queued';

CREATE FUNCTION whippet_team_route(ws uuid, run_kind text, author_engine text) RETURNS text LANGUAGE sql STABLE AS $$
 SELECT CASE WHEN run_kind=ANY(team_run_kinds) THEN CASE WHEN author_engine='external' THEN 'external' ELSE 'managed' END END
 FROM workspaces WHERE id=ws
$$;

CREATE TABLE team_workers (
 id uuid PRIMARY KEY,
 workspace_id uuid NOT NULL REFERENCES workspaces(id),
 name text NOT NULL,
 supervisor_id uuid REFERENCES team_supervisors(id),
 assignment_version integer NOT NULL DEFAULT 1 CHECK (assignment_version>0),
 accepting boolean NOT NULL DEFAULT true,
 token_id uuid UNIQUE,
 node_id text REFERENCES managers(id),
 launch_id uuid UNIQUE,
 created_by_supervisor_id uuid REFERENCES team_supervisors(id),
 launch_engine text,
 launch_deadline timestamptz,
 launch_sent boolean NOT NULL DEFAULT false,
 launch_epoch uuid,
 launch_registration_id uuid,
 launch_sequence integer,
 process_state text CHECK (process_state IN ('starting','ready','stopping','failed','stopped')),
 process_reason text,
 process_reclaimed boolean NOT NULL DEFAULT false,
 last_activity_at timestamptz,
 UNIQUE(id,workspace_id),
 FOREIGN KEY(token_id,workspace_id) REFERENCES agent_tokens(id,workspace_id),
 CHECK ((node_id IS NULL) = (launch_id IS NULL) AND (node_id IS NULL) = (process_state IS NULL) AND
        (node_id IS NULL) = (created_by_supervisor_id IS NULL) AND (node_id IS NULL) = (launch_engine IS NULL) AND
        (node_id IS NULL) = (launch_deadline IS NULL) AND (node_id IS NULL OR token_id IS NULL))
);
CREATE INDEX team_workers_workspace_supervisor ON team_workers(workspace_id,supervisor_id,id);
CREATE INDEX team_node_worker_slots ON team_workers(node_id) WHERE node_id IS NOT NULL AND NOT process_reclaimed;
ALTER TABLE agent_tokens ADD COLUMN team_worker_id uuid,
 ADD FOREIGN KEY(team_worker_id,workspace_id) REFERENCES team_workers(id,workspace_id),
 ADD CHECK (team_worker_id IS NULL OR issued_agent_id IS NULL);

CREATE TABLE team_worker_registrations (
 worker_id uuid PRIMARY KEY REFERENCES team_workers(id),
 token_id uuid NOT NULL REFERENCES agent_tokens(id),
 registration_id uuid NOT NULL UNIQUE,
 capabilities jsonb NOT NULL,
 expires_at timestamptz NOT NULL,
 sequence integer NOT NULL DEFAULT 0 CHECK (sequence>=0),
 reconciled boolean NOT NULL DEFAULT false,
 heartbeat_fingerprint bytea,
 heartbeat_receipt jsonb,
 CHECK ((sequence=0) = (heartbeat_fingerprint IS NULL) AND (sequence=0) = (heartbeat_receipt IS NULL))
);

CREATE TABLE team_dispatches (
 id uuid PRIMARY KEY,
 run_id uuid NOT NULL REFERENCES runs(id),
 workspace_id uuid NOT NULL,
 supervisor_id uuid NOT NULL REFERENCES team_supervisors(id),
 worker_id uuid NOT NULL,
 assignment_version integer NOT NULL CHECK (assignment_version>0),
 registration_id uuid NOT NULL,
 heartbeat_sequence integer NOT NULL,
 supervisor_config_version integer NOT NULL,
 mode text NOT NULL CHECK (mode IN ('managed','external')),
 state text NOT NULL CHECK (state IN ('offered','active','done','withdrawn')),
 offer_expires_at timestamptz,
 attempt_id uuid UNIQUE,
 node_id text REFERENCES managers(id),
 lease_id uuid UNIQUE,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 FOREIGN KEY(worker_id,workspace_id) REFERENCES team_workers(id,workspace_id),
 CHECK ((state='offered') = (offer_expires_at IS NOT NULL)),
 CHECK ((state IN ('active','done')) = (attempt_id IS NOT NULL)),
 CHECK ((mode='managed') = (node_id IS NOT NULL)),
 CHECK ((mode='external' AND attempt_id IS NOT NULL) = (lease_id IS NOT NULL))
);
CREATE UNIQUE INDEX team_one_live_dispatch_per_worker ON team_dispatches(worker_id) WHERE state IN ('offered','active');
CREATE UNIQUE INDEX team_one_live_dispatch_per_run ON team_dispatches(run_id) WHERE state IN ('offered','active');
CREATE INDEX team_dispatch_history ON team_dispatches(run_id,created_at DESC);

CREATE FUNCTION whippet_team_run_view(rid uuid, route text) RETURNS jsonb LANGUAGE sql STABLE STRICT AS $$
 SELECT jsonb_build_object(
 'mode',route,
 'dispatchId',d.id,
 'offerExpiresAt',d.offer_expires_at,
 'attempt',CASE WHEN d.attempt_id IS NOT NULL THEN jsonb_build_object(
  'attemptId',d.attempt_id,'supervisorId',d.supervisor_id,'workerId',d.worker_id,'workspaceId',d.workspace_id,
  'assignmentVersion',d.assignment_version,'nodeId',d.node_id,'leaseId',d.lease_id) END,
 'reclaimed',CASE WHEN d.attempt_id IS NOT NULL THEN d.state='done' END,
 'cancellation',NULL,'reason',NULL)
 FROM (SELECT 1) seed LEFT JOIN LATERAL (
  SELECT * FROM team_dispatches WHERE run_id=rid AND (state IN ('active','done') OR state='offered' AND offer_expires_at>now())
  ORDER BY created_at DESC,id DESC LIMIT 1
 ) d ON true
$$;
