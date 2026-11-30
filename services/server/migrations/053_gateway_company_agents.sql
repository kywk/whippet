-- A submitted task may refer to a remote receipt the old host has not seen yet.
-- Complete the documented drain with the old binaries before changing the wire format.
LOCK TABLE workspaces, gateway_author_dispatches, gateway_browser_reservations IN ACCESS EXCLUSIVE MODE;
DO $$
BEGIN
    IF EXISTS (SELECT FROM gateway_author_dispatches WHERE settled_at IS NULL)
        OR EXISTS (SELECT FROM gateway_browser_reservations WHERE settled_at IS NULL) THEN
        RAISE EXCEPTION 'drain Corgi tasks and browser leases before company Agent migration';
    END IF;
END $$;

-- Keep prior route choices for operators coordinating a version rollback.
ALTER TABLE workspaces ADD COLUMN previous_gateway_model_id text;
UPDATE workspaces SET previous_gateway_model_id = gateway_model_id WHERE gateway_model_id IS NOT NULL;
ALTER TABLE workspaces DROP COLUMN gateway_model_id;
UPDATE workspaces SET gateway_mode = 'draining' WHERE gateway_mode = 'gateway';
ALTER TABLE workspaces
    ADD COLUMN gateway_author_agent_id text,
    ADD COLUMN gateway_external_agent_id text,
    ADD COLUMN gateway_browser_agent_id text,
    ADD CHECK (gateway_mode <> 'gateway' OR gateway_author_agent_id IS NOT NULL OR gateway_external_agent_id IS NOT NULL OR gateway_browser_agent_id IS NOT NULL);
ALTER TABLE gateway_author_dispatches ADD COLUMN assignment_model_id text, ADD COLUMN worker_result_payload jsonb;
