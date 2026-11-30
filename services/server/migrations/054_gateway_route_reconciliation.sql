ALTER TABLE gateway_author_dispatches ADD COLUMN rejected_capability text;
ALTER TABLE plans ADD COLUMN gateway_execution boolean NOT NULL DEFAULT false;

-- The most recent started Stage or the Compose validation identifies an
-- existing execution. The current Workspace route may have changed since then.
UPDATE plans p SET gateway_execution=true
FROM tests t
WHERE p.test_id=t.id AND p.status IN ('running','confirmed','composed','stopped')
  AND EXISTS (
    SELECT FROM gateway_author_dispatches g
    WHERE g.workspace_id=t.workspace_id AND (g.run_id=p.validation_run_id OR g.run_id=(
      SELECT r.id
      FROM jsonb_array_elements(p.stages) WITH ORDINALITY s(stage,position)
      JOIN runs r ON r.id=NULLIF(s.stage->>'authorRunId','')::uuid
      WHERE r.workspace_id=t.workspace_id AND r.kind='author' AND r.author_payload->'platform'->>'planId'=p.id::text
      ORDER BY s.position DESC LIMIT 1
    ))
  );
