-- NULL preserves the behavior of currently bound attempts and browser assignments.
ALTER TABLE gateway_author_dispatches ADD COLUMN author_snapshot jsonb;
