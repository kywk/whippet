ALTER TABLE test_versions ADD COLUMN custom_report jsonb CHECK (custom_report IS NULL OR (
    jsonb_typeof(custom_report) = 'object' AND custom_report->'schemaVersion' = '1'::jsonb
    AND jsonb_typeof(custom_report->'items') = 'array'
) IS TRUE);

ALTER TABLE artifacts
    ADD COLUMN custom_report_index_complete boolean,
    ADD COLUMN custom_report_index_pngs text[];

ALTER TABLE artifacts DROP CONSTRAINT artifacts_name_check;
ALTER TABLE artifacts ADD CONSTRAINT artifacts_name_check CHECK (
    name IN ('report.html', 'results.json', 'author.json', 'custom-report.html', 'custom-report.json')
    OR name ~ '^data/[0-9a-f]{40}[.](png|zip|md)$'
);

ALTER TABLE runs ADD COLUMN custom_report jsonb CHECK (custom_report IS NULL OR (
    kind IN ('run', 'validation') AND jsonb_typeof(custom_report) = 'object'
    AND custom_report->'schemaVersion' = '1'::jsonb AND jsonb_typeof(custom_report->'items') = 'array'
) IS TRUE);

CREATE TRIGGER immutable_run_custom_report BEFORE UPDATE ON runs
    FOR EACH ROW WHEN (OLD.custom_report IS DISTINCT FROM NEW.custom_report)
    EXECUTE FUNCTION whippet_reject_snapshot_mutation();
