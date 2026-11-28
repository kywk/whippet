CREATE TABLE gateway_claim_requests (
    node_id text NOT NULL REFERENCES gateway_nodes(id),
    request_id text NOT NULL,
    requested_task_id text NOT NULL,
    PRIMARY KEY (node_id, request_id)
);

INSERT INTO gateway_claim_requests (node_id, request_id, requested_task_id)
SELECT node_id, claim_id, '' FROM gateway_attempts;

ALTER TABLE gateway_attempts ADD FOREIGN KEY (node_id, claim_id)
    REFERENCES gateway_claim_requests(node_id, request_id);
