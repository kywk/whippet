ALTER TABLE gateway_author_dispatches
    ALTER COLUMN actor_id DROP NOT NULL,
    ADD COLUMN actor_token_id uuid REFERENCES agent_tokens(id),
    ADD CHECK ((actor_id IS NOT NULL) <> (actor_token_id IS NOT NULL));

CREATE TABLE gateway_external_requests (
    run_id uuid PRIMARY KEY REFERENCES gateway_author_dispatches(run_id),
    token_id uuid NOT NULL REFERENCES agent_tokens(id),
    request_id uuid NOT NULL,
    UNIQUE (token_id,request_id)
);

CREATE TABLE gateway_external_candidates (
    run_id uuid PRIMARY KEY REFERENCES gateway_external_requests(run_id),
    submit_id uuid NOT NULL,
    output_hash bytea NOT NULL,
    output jsonb NOT NULL
);
