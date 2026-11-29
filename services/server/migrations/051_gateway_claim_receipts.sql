ALTER TABLE gateway_external_requests
    ADD COLUMN claim_receipt_request_id uuid,
    ADD UNIQUE (token_id,claim_receipt_request_id);

UPDATE gateway_external_requests x SET claim_receipt_request_id=x.request_id
WHERE EXISTS (SELECT FROM external_author_claims c WHERE c.run_id=x.run_id);
