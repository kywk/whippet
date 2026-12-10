-- Drain with the old binaries before changing the scope used to reconcile work.
LOCK TABLE workspaces, gateway_author_dispatches, gateway_browser_reservations IN ACCESS EXCLUSIVE MODE;
DO $$
BEGIN
    IF EXISTS (SELECT FROM gateway_author_dispatches WHERE settled_at IS NULL)
        OR EXISTS (SELECT FROM gateway_browser_reservations WHERE settled_at IS NULL) THEN
        RAISE EXCEPTION 'drain Corgi tasks and browser leases before single-track migration';
    END IF;
END $$;

CREATE TABLE workspace_gateway_configs (
    workspace_id uuid PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
    corgi_workspace_id text NOT NULL CHECK (corgi_workspace_id ~ '^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,127}$'),
    corgi_project_id text NOT NULL CHECK (corgi_project_id ~ '^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,127}$'),
    key_version integer NOT NULL DEFAULT 1 CHECK (key_version > 0),
    key_nonce bytea NOT NULL,
    key_ciphertext bytea NOT NULL,
    key_expires_at timestamptz,
    author_target_type text,
    author_target_id text,
    external_target_type text,
    external_target_id text,
    browser_target_type text,
    browser_target_id text,
    last_health_error_code text,
    last_health_checked_at timestamptz,
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK ((author_target_type IS NULL) = (author_target_id IS NULL)
           AND (author_target_type IS NULL OR (author_target_type IN ('agent', 'group') AND author_target_id <> ''))),
    CHECK ((external_target_type IS NULL) = (external_target_id IS NULL)
           AND (external_target_type IS NULL OR (external_target_type IN ('agent', 'group') AND external_target_id <> ''))),
    CHECK ((browser_target_type IS NULL) = (browser_target_id IS NULL)
           AND (browser_target_type IS NULL OR (browser_target_type IN ('agent', 'group') AND browser_target_id <> '')))
);

-- Migration 053 required an old Agent ID for gateway mode. Keep the mode and
-- legacy columns while moving route choices to workspace_gateway_configs.
ALTER TABLE workspaces DROP CONSTRAINT workspaces_check;
UPDATE workspaces SET gateway_author_agent_id = NULL, gateway_external_agent_id = NULL, gateway_browser_agent_id = NULL
    WHERE gateway_author_agent_id IS NOT NULL OR gateway_external_agent_id IS NOT NULL OR gateway_browser_agent_id IS NOT NULL;

ALTER TABLE gateway_author_dispatches
    ADD COLUMN corgi_workspace_id text NOT NULL DEFAULT '',
    ADD COLUMN corgi_project_id text NOT NULL DEFAULT '',
    ADD COLUMN target_type text NOT NULL DEFAULT 'agent',
    ADD COLUMN target_id text NOT NULL DEFAULT '',
    ADD COLUMN assigned_agent_id text,
    ADD COLUMN last_gateway_status text,
    ADD COLUMN last_reason_code text,
    ADD COLUMN retry_after timestamptz;

ALTER TABLE gateway_browser_reservations
    ADD COLUMN corgi_workspace_id text NOT NULL DEFAULT '',
    ADD COLUMN corgi_project_id text NOT NULL DEFAULT '',
    ADD COLUMN retry_after timestamptz;
