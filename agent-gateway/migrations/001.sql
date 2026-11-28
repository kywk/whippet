CREATE TABLE gateway_projects (
    id text PRIMARY KEY,
    name text NOT NULL,
    background text NOT NULL,
    policy_version bigint NOT NULL,
    limits jsonb NOT NULL,
    policy jsonb NOT NULL,
    model_used bigint NOT NULL DEFAULT 0 CHECK (model_used >= 0),
    model_reserved bigint NOT NULL DEFAULT 0 CHECK (model_reserved >= 0)
);

CREATE TABLE gateway_policy_versions (
    project_id text NOT NULL REFERENCES gateway_projects(id),
    version bigint NOT NULL,
    limits jsonb NOT NULL,
    policy jsonb NOT NULL,
    PRIMARY KEY (project_id, version)
);

CREATE TABLE gateway_workspaces (
    project_id text NOT NULL REFERENCES gateway_projects(id),
    id text NOT NULL,
    name text NOT NULL,
    enabled boolean NOT NULL,
    PRIMARY KEY (project_id, id)
);

CREATE TABLE gateway_keys (
    id text PRIMARY KEY,
    project_id text NOT NULL REFERENCES gateway_projects(id),
    name text NOT NULL,
    role text NOT NULL CHECK (role IN ('project', 'project_admin')),
    workspace_ids text[] NOT NULL,
    token_hash bytea NOT NULL UNIQUE,
    created_at timestamptz NOT NULL,
    revoked_at timestamptz
);
CREATE INDEX gateway_keys_project ON gateway_keys(project_id, created_at);

CREATE TABLE gateway_sessions (
    token_hash bytea PRIMARY KEY,
    bootstrap_hash bytea NOT NULL,
    expires_at timestamptz NOT NULL
);

CREATE TABLE gateway_models (
    project_id text NOT NULL REFERENCES gateway_projects(id),
    id text NOT NULL,
    name text NOT NULL,
    endpoint text NOT NULL,
    model text NOT NULL,
    enabled boolean NOT NULL,
    credential bytea,
    version bigint NOT NULL,
    PRIMARY KEY (project_id, id)
);

CREATE TABLE gateway_nodes (
    id text PRIMARY KEY,
    name text NOT NULL,
    kind text NOT NULL CHECK (kind IN ('manager', 'worker')),
    mode text NOT NULL CHECK (mode IN ('managed', 'self_managed')),
    pool_id text NOT NULL,
    capacity integer NOT NULL CHECK (capacity > 0),
    project_ids text[] NOT NULL,
    enabled boolean NOT NULL DEFAULT true,
    token_hash bytea NOT NULL UNIQUE,
    capabilities text[] NOT NULL DEFAULT '{}',
    ready_model_ids text[] NOT NULL DEFAULT '{}',
    draining boolean NOT NULL DEFAULT false,
    heartbeat_at timestamptz
);

CREATE SEQUENCE gateway_queue_order;
CREATE TABLE gateway_tasks (
    id text PRIMARY KEY,
    project_id text NOT NULL,
    workspace_id text NOT NULL,
    user_id text NOT NULL,
    key_id text REFERENCES gateway_keys(id),
    capability text NOT NULL,
    tools text[] NOT NULL,
    model_id text NOT NULL,
    model_requests bigint NOT NULL CHECK (model_requests >= 0),
    input bytea NOT NULL,
    resume_input bytea,
    background text NOT NULL,
    policy_version bigint NOT NULL,
    status text NOT NULL CHECK (status IN (
        'queued', 'running', 'waiting_input', 'cancelling', 'succeeded', 'failed', 'cancelled'
    )),
    reason_code text NOT NULL DEFAULT '',
    result_ref text NOT NULL DEFAULT '',
    prior_result_ref text NOT NULL DEFAULT '',
    attempt_id text,
    queue_order bigint NOT NULL DEFAULT nextval('gateway_queue_order'),
    idempotency_key text NOT NULL,
    request_hash bytea NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    UNIQUE (project_id, idempotency_key),
    FOREIGN KEY (project_id, workspace_id) REFERENCES gateway_workspaces(project_id, id),
    FOREIGN KEY (project_id, policy_version) REFERENCES gateway_policy_versions(project_id, version)
);
CREATE INDEX gateway_tasks_queue ON gateway_tasks(queue_order) WHERE status = 'queued';
CREATE INDEX gateway_tasks_project ON gateway_tasks(project_id, created_at);

CREATE TABLE gateway_attempts (
    id text PRIMARY KEY,
    task_id text NOT NULL REFERENCES gateway_tasks(id),
    node_id text NOT NULL REFERENCES gateway_nodes(id),
    lease_version bigint NOT NULL CHECK (lease_version > 0),
    claim_id text NOT NULL,
    expires_at timestamptz NOT NULL,
    model_version bigint NOT NULL,
    model_reserved bigint NOT NULL CHECK (model_reserved >= 0),
    model_used bigint NOT NULL DEFAULT 0 CHECK (model_used BETWEEN 0 AND model_reserved),
    reclaimed_at timestamptz,
    finish_hash bytea,
    finish_response jsonb,
    UNIQUE (node_id, claim_id),
    UNIQUE (task_id, lease_version)
);
CREATE INDEX gateway_attempts_live ON gateway_attempts(node_id, expires_at) WHERE reclaimed_at IS NULL;
ALTER TABLE gateway_tasks ADD FOREIGN KEY (attempt_id) REFERENCES gateway_attempts(id);

CREATE TABLE gateway_resumes (
    task_id text NOT NULL REFERENCES gateway_tasks(id),
    idempotency_key text NOT NULL,
    request_hash bytea NOT NULL,
    PRIMARY KEY (task_id, idempotency_key)
);

CREATE TABLE gateway_tool_grants (
    id text PRIMARY KEY,
    attempt_id text NOT NULL REFERENCES gateway_attempts(id),
    call_id text NOT NULL,
    tool_id text NOT NULL,
    args_hash bytea NOT NULL,
    expires_at timestamptz NOT NULL,
    used_at timestamptz,
    UNIQUE (attempt_id, call_id)
);

CREATE TABLE gateway_model_calls (
    attempt_id text NOT NULL REFERENCES gateway_attempts(id),
    request_id text NOT NULL,
    request_hash bytea NOT NULL,
    status text NOT NULL CHECK (status IN ('pending', 'succeeded', 'failed')),
    response bytea,
    PRIMARY KEY (attempt_id, request_id)
);

CREATE TABLE gateway_resource_leases (
    id text PRIMARY KEY,
    project_id text NOT NULL,
    workspace_id text NOT NULL,
    user_id text NOT NULL,
    key_id text REFERENCES gateway_keys(id),
    node_id text NOT NULL REFERENCES gateway_nodes(id),
    lease_version bigint NOT NULL DEFAULT 1,
    status text NOT NULL CHECK (status IN ('active', 'cancelling', 'released')),
    expires_at timestamptz NOT NULL,
    idempotency_key text NOT NULL,
    request_hash bytea NOT NULL,
    UNIQUE (project_id, idempotency_key),
    FOREIGN KEY (project_id, workspace_id) REFERENCES gateway_workspaces(project_id, id)
);
CREATE INDEX gateway_resource_leases_live ON gateway_resource_leases(node_id, project_id)
    WHERE status IN ('active', 'cancelling');

CREATE TABLE gateway_audit (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    at timestamptz NOT NULL,
    action text NOT NULL,
    outcome text NOT NULL,
    project_id text NOT NULL,
    workspace_id text NOT NULL,
    user_id text NOT NULL,
    task_id text NOT NULL,
    attempt_id text NOT NULL,
    node_id text NOT NULL,
    tool_id text NOT NULL,
    policy_version bigint NOT NULL
);
CREATE INDEX gateway_audit_project ON gateway_audit(project_id, id);
