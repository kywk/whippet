CREATE INDEX runs_active_test_idx ON runs(test_id, queue_seq DESC)
    WHERE test_id IS NOT NULL AND status IN ('queued','dispatched','running','collecting','cancelling');
