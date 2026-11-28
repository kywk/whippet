CREATE OR REPLACE FUNCTION whippet_team_route(ws uuid, run_kind text, author_engine text) RETURNS text LANGUAGE sql STABLE AS $$
 SELECT CASE WHEN $2=ANY(w.team_run_kinds) THEN
   CASE WHEN $2='author' AND $3='external' THEN 'external' ELSE 'managed' END
 END
 FROM workspaces w WHERE w.id=$1
$$;

-- Keep admission and snapshots frozen. Repair the mode only for queued Team
-- Runs and withdraw any offer reserved before the mode was corrected.
WITH corrected AS (
 UPDATE runs SET team_mode=CASE WHEN kind='author' AND author_engine='external' THEN 'external' ELSE 'managed' END
 WHERE status='queued' AND kind IN ('run','validation','author') AND team_mode<>
   CASE WHEN kind='author' AND author_engine='external' THEN 'external' ELSE 'managed' END
 RETURNING id
)
UPDATE team_dispatches d SET state='withdrawn',offer_expires_at=NULL
 FROM corrected r WHERE d.run_id=r.id AND d.state='offered';
