-- Existing Runs participate in snapshots and history; only subsequent writes
-- enter the change feed. Use top-level transaction IDs to test commit visibility.
ALTER TABLE runs ADD COLUMN activity_xid xid8, ADD COLUMN activity_completion_xid xid8;

CREATE FUNCTION whippet_run_activity_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.test_id IS NOT NULL AND
       (TG_OP = 'INSERT' OR (NEW.status, NEW.attempt_id, NEW.started_at, NEW.finished_at, NEW.author_partial)
           IS DISTINCT FROM (OLD.status, OLD.attempt_id, OLD.started_at, OLD.finished_at, OLD.author_partial)) THEN
        NEW.activity_xid := pg_current_xact_id();
        IF NEW.status IN ('succeeded','failed','cancelled','timed_out','interrupted') AND
           (TG_OP = 'INSERT' OR OLD.status NOT IN ('succeeded','failed','cancelled','timed_out','interrupted')) THEN
            NEW.activity_completion_xid := NEW.activity_xid;
        END IF;
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER run_activity_change
    BEFORE INSERT OR UPDATE OF status, attempt_id, started_at, finished_at, author_partial ON runs
    FOR EACH ROW EXECUTE FUNCTION whippet_run_activity_change();

-- These writers already hold the Run lock. A change touches only its own Run.
CREATE FUNCTION whippet_run_activity_progress() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE runs SET activity_xid = pg_current_xact_id()
    WHERE id = NEW.run_id AND test_id IS NOT NULL AND attempt_id = NEW.attempt_id AND
          kind = 'author' AND status IN ('queued','dispatched','running','collecting','cancelling') AND
          activity_xid IS DISTINCT FROM pg_current_xact_id();
    RETURN NULL;
END;
$$;

CREATE TRIGGER run_activity_progress AFTER INSERT ON run_events
    FOR EACH ROW WHEN (NEW.kind = 'log' AND octet_length(NEW.message) <= 128 AND
        NEW.message ~ '^author:(model|tool):[0-9]+:([a-z_]+:)?(started|succeeded|failed)$')
    EXECUTE FUNCTION whippet_run_activity_progress();

CREATE FUNCTION whippet_run_activity_report() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE runs SET activity_xid = pg_current_xact_id()
    WHERE id = NEW.run_id AND test_id IS NOT NULL AND attempt_id = NEW.attempt_id AND
          activity_xid IS DISTINCT FROM pg_current_xact_id();
    RETURN NULL;
END;
$$;

CREATE TRIGGER run_activity_report AFTER INSERT ON artifacts
    FOR EACH ROW WHEN (NEW.name = 'report.html') EXECUTE FUNCTION whippet_run_activity_report();

CREATE INDEX runs_activity_change_idx ON runs(workspace_id, activity_xid, queue_seq)
    WHERE activity_xid IS NOT NULL;
CREATE INDEX runs_activity_completion_idx ON runs(workspace_id, activity_completion_xid, queue_seq)
    WHERE activity_completion_xid IS NOT NULL;
CREATE INDEX runs_activity_result_idx ON runs(test_id, (COALESCE(finished_at, created_at)) DESC, queue_seq DESC)
    WHERE status IN ('succeeded','failed','cancelled','timed_out','interrupted');
CREATE INDEX runs_activity_author_result_idx ON runs(test_id, (COALESCE(finished_at, created_at)) DESC, queue_seq DESC)
    WHERE kind = 'author' AND status IN ('succeeded','failed','cancelled','timed_out','interrupted');
CREATE INDEX runs_formal_test_history_idx ON runs(test_id, queue_seq DESC) WHERE kind = 'run';
CREATE INDEX runs_editing_session_history_idx ON runs(test_id, editing_session_id, queue_seq DESC)
    WHERE kind IN ('author','validation');
CREATE INDEX runs_formal_workspace_history_idx ON runs(workspace_id, queue_seq DESC) WHERE kind = 'run';
CREATE INDEX runs_formal_workspace_stats_idx ON runs(workspace_id, created_at) WHERE kind = 'run';
CREATE INDEX tests_active_workspace_idx ON tests(workspace_id, id) WHERE deleted_at IS NULL;
