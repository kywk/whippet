CREATE INDEX plans_running_idx ON plans(id) WHERE status = 'running';
CREATE INDEX module_validation_requests_pending_idx ON module_validation_requests(source_run_id) WHERE NOT resolved;
CREATE INDEX module_validation_requests_validation_idx ON module_validation_requests(validation_run_id) WHERE validation_run_id IS NOT NULL;
