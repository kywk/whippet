CREATE TABLE team_supervisors (
 id uuid PRIMARY KEY,
 name text NOT NULL,
 model_source text NOT NULL CHECK (model_source IN ('managed','self_managed')),
 provider text NOT NULL DEFAULT '',
 model text NOT NULL DEFAULT '',
 config_version integer NOT NULL DEFAULT 1 CHECK (config_version > 0),
 key_version integer NOT NULL DEFAULT 0 CHECK (key_version >= 0),
 key_nonce bytea,
 key_ciphertext bytea,
 revoked_at timestamptz,
 CHECK ((key_nonce IS NULL) = (key_ciphertext IS NULL)),
 CHECK (key_ciphertext IS NULL OR (model_source='managed' AND key_version > 0 AND revoked_at IS NULL))
);

CREATE TABLE team_supervisor_workspaces (
 supervisor_id uuid NOT NULL REFERENCES team_supervisors(id),
 workspace_id uuid NOT NULL REFERENCES workspaces(id),
 credential_id uuid NOT NULL UNIQUE,
 credential_hash bytea NOT NULL UNIQUE,
 PRIMARY KEY (workspace_id,supervisor_id)
);

CREATE TABLE team_supervisor_registrations (
 supervisor_id uuid NOT NULL,
 workspace_id uuid NOT NULL,
 connection_id uuid NOT NULL UNIQUE,
 capabilities jsonb NOT NULL,
 last_seen_at timestamptz NOT NULL,
 expires_at timestamptz NOT NULL,
 free_starts integer CHECK (free_starts >= 0),
 free_tasks integer CHECK (free_tasks >= 0),
 probe_id uuid,
 probe_config_version integer,
 probe_expires_at timestamptz,
 probe_result text CHECK (probe_result IN ('passed','provider_auth_failed','provider_unavailable','probe_failed')),
 probe_key_resolved boolean NOT NULL DEFAULT false,
 verified_at timestamptz,
 PRIMARY KEY (workspace_id,supervisor_id),
 FOREIGN KEY (workspace_id,supervisor_id) REFERENCES team_supervisor_workspaces(workspace_id,supervisor_id) ON DELETE CASCADE,
 CHECK ((probe_id IS NULL) = (probe_config_version IS NULL) AND (probe_id IS NULL) = (probe_expires_at IS NULL)),
 CHECK (probe_result IS NULL OR probe_id IS NOT NULL),
 CHECK (NOT probe_key_resolved OR probe_id IS NOT NULL),
 CHECK ((verified_at IS NOT NULL) = COALESCE(probe_result='passed',false))
);
