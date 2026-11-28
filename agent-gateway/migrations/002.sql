CREATE TABLE gateway_resource_pools (
    pool_id text PRIMARY KEY,
    capacity integer NOT NULL CHECK (capacity >= 0)
);

ALTER TABLE gateway_attempts ADD COLUMN pool_id text;
UPDATE gateway_attempts a SET pool_id = n.pool_id FROM gateway_nodes n WHERE n.id = a.node_id;
ALTER TABLE gateway_attempts ALTER COLUMN pool_id SET NOT NULL;
CREATE INDEX gateway_attempts_live_pool ON gateway_attempts(pool_id) WHERE reclaimed_at IS NULL;

ALTER TABLE gateway_resource_leases ADD COLUMN pool_id text;
UPDATE gateway_resource_leases l SET pool_id = n.pool_id FROM gateway_nodes n WHERE n.id = l.node_id;
ALTER TABLE gateway_resource_leases ALTER COLUMN pool_id SET NOT NULL;
CREATE INDEX gateway_resource_leases_live_pool ON gateway_resource_leases(pool_id)
    WHERE status IN ('active','cancelling');

CREATE VIEW gateway_pool_occupancy AS
SELECT pool_id, count(*) AS occupied_slots
FROM (
    SELECT pool_id FROM gateway_attempts WHERE reclaimed_at IS NULL
    UNION ALL
    SELECT pool_id FROM gateway_resource_leases WHERE status IN ('active','cancelling')
) AS reservations
GROUP BY pool_id;
