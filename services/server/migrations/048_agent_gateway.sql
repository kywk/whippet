ALTER TABLE workspaces ADD COLUMN gateway_mode text NOT NULL DEFAULT 'legacy'
    CHECK (gateway_mode IN ('legacy','gateway','draining')),
    ADD COLUMN gateway_model_id text,
    ADD CHECK ((gateway_mode='legacy') = (gateway_model_id IS NULL));

ALTER TABLE plans ADD COLUMN gateway_actor_id text REFERENCES platform_users(id);

CREATE TABLE gateway_author_dispatches (
    run_id uuid PRIMARY KEY REFERENCES runs(id),
    workspace_id uuid NOT NULL REFERENCES workspaces(id),
    project_id text NOT NULL,
    actor_id text NOT NULL REFERENCES platform_users(id),
    submission jsonb NOT NULL,
    checked_at timestamptz NOT NULL DEFAULT now(),
    submit_started boolean NOT NULL DEFAULT false,
    task_id text UNIQUE,
    gateway_attempt_id text UNIQUE,
    lease_version bigint CHECK (lease_version>0),
    node_id text,
    remote_cancelling boolean NOT NULL DEFAULT false,
    worker_result text CHECK (worker_result IN ('succeeded','failed','timed_out','cancelled')),
    settled_at timestamptz,
    CHECK ((gateway_attempt_id IS NULL) = (lease_version IS NULL)),
    CHECK ((gateway_attempt_id IS NULL) = (node_id IS NULL)),
    CHECK (gateway_attempt_id IS NULL OR task_id IS NOT NULL),
    CHECK (worker_result IS NULL OR gateway_attempt_id IS NOT NULL)
);
CREATE INDEX gateway_author_pending ON gateway_author_dispatches(workspace_id,run_id) WHERE settled_at IS NULL;

CREATE TABLE gateway_tool_calls (
    run_id uuid NOT NULL REFERENCES gateway_author_dispatches(run_id),
    call_id uuid NOT NULL,
    tool_id text NOT NULL,
    argument_digest text NOT NULL,
    PRIMARY KEY (run_id,call_id)
);

CREATE TABLE gateway_browser_reservations (
    session_id uuid PRIMARY KEY REFERENCES agent_browser_leases(session_id),
    project_id text NOT NULL,
    node_id text NOT NULL,
    acquire_started boolean NOT NULL DEFAULT false,
    checked_at timestamptz NOT NULL DEFAULT now(),
    lease_id text UNIQUE,
    lease_version bigint CHECK (lease_version>0),
    expires_at timestamptz,
    settled_at timestamptz,
    CHECK ((lease_id IS NULL) = (lease_version IS NULL)),
    CHECK ((lease_id IS NULL) = (expires_at IS NULL))
);
CREATE INDEX gateway_browser_pending ON gateway_browser_reservations(session_id) WHERE settled_at IS NULL;
