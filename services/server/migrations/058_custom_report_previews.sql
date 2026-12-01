CREATE TABLE custom_report_sessions (
    editing_session_id uuid PRIMARY KEY REFERENCES editing_sessions(id),
    state_revision bigint NOT NULL CHECK (state_revision > 0),
    draft_revision integer NOT NULL CHECK (draft_revision > 0),
    validation_run_id uuid NOT NULL REFERENCES runs(id),
    decision text NOT NULL CHECK (decision IN ('undecided', 'configure', 'skip')),
    candidate jsonb,
    latest_preview_id uuid,
    preview_request_id uuid,
    CHECK (decision = 'configure' OR (candidate IS NULL AND latest_preview_id IS NULL AND preview_request_id IS NULL)),
    CHECK (candidate IS NOT NULL OR (latest_preview_id IS NULL AND preview_request_id IS NULL))
);

CREATE TABLE custom_report_previews (
    id uuid PRIMARY KEY,
    editing_session_id uuid NOT NULL REFERENCES custom_report_sessions(editing_session_id),
    request_id uuid NOT NULL,
    request_hash text NOT NULL,
    draft_revision integer NOT NULL CHECK (draft_revision > 0),
    validation_run_id uuid NOT NULL REFERENCES runs(id),
    evidence_run_id uuid NOT NULL REFERENCES runs(id),
    source_preview_id uuid REFERENCES custom_report_previews(id),
    settings jsonb NOT NULL,
    capture_hash text NOT NULL,
    display_hash text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (editing_session_id, request_id)
);

ALTER TABLE custom_report_sessions
    ADD FOREIGN KEY (latest_preview_id) REFERENCES custom_report_previews(id);

CREATE TRIGGER immutable_custom_report_previews BEFORE UPDATE OR DELETE ON custom_report_previews
    FOR EACH ROW EXECUTE FUNCTION whippet_reject_snapshot_mutation();
