ALTER TABLE custom_report_sessions
    ADD COLUMN adopted_preview_id uuid REFERENCES custom_report_previews(id),
    ADD CHECK (adopted_preview_id IS NULL OR (
        decision = 'configure' AND candidate IS NOT NULL
        AND latest_preview_id IS NOT NULL AND adopted_preview_id = latest_preview_id
    ));

ALTER TABLE test_versions
    ADD COLUMN custom_report_preview_id uuid REFERENCES custom_report_previews(id),
    ADD CHECK (custom_report_preview_id IS NULL OR custom_report IS NOT NULL);

CREATE TABLE custom_report_adoptions (
    editing_session_id uuid NOT NULL REFERENCES custom_report_sessions(editing_session_id),
    actor_id text NOT NULL REFERENCES platform_users(id),
    request_id uuid NOT NULL,
    request_hash text NOT NULL,
    preview_id uuid NOT NULL REFERENCES custom_report_previews(id),
    response jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (editing_session_id, actor_id, request_id)
);

CREATE TRIGGER immutable_custom_report_adoptions BEFORE UPDATE OR DELETE ON custom_report_adoptions
    FOR EACH ROW EXECUTE FUNCTION whippet_reject_snapshot_mutation();
