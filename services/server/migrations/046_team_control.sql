ALTER TABLE site_management_audit ADD COLUMN team_supervisor_id uuid,
 ADD COLUMN team_worker_id uuid, ADD COLUMN team_run_id uuid, ADD COLUMN team_attempt_id uuid,
 ADD COLUMN team_assignment_version integer CHECK (team_assignment_version>0);

ALTER TABLE team_dispatches ADD COLUMN cancel_request_id uuid,
 ADD COLUMN cancel_requested_at timestamptz, ADD COLUMN cancel_resolved_at timestamptz,
 ADD COLUMN reason text CHECK (reason='outcome_unknown'),
 ADD CHECK ((cancel_request_id IS NULL) = (cancel_requested_at IS NULL)),
 ADD CHECK (cancel_requested_at IS NULL OR attempt_id IS NOT NULL),
 ADD CHECK (cancel_resolved_at IS NULL OR cancel_requested_at IS NOT NULL);

UPDATE team_dispatches d SET cancel_request_id=gen_random_uuid(),cancel_requested_at=clock_timestamp()
 FROM runs r WHERE d.run_id=r.id AND d.attempt_id=r.attempt_id AND d.state='active' AND r.status='cancelling';

ALTER TABLE team_worker_registrations ADD COLUMN cancel_attempt_id uuid;

ALTER TABLE team_workers ADD COLUMN stop_request_id uuid, ADD COLUMN stop_supervisor_id uuid,
 ADD COLUMN stop_assignment_version integer CHECK (stop_assignment_version>0);

CREATE FUNCTION whippet_team_dispatch_view(d team_dispatches, route text) RETURNS jsonb LANGUAGE sql STABLE AS $$
 SELECT jsonb_build_object(
 'mode',route,'dispatchId',d.id,
 'offerExpiresAt',CASE WHEN d.state='offered' AND d.offer_expires_at>now() THEN d.offer_expires_at END,
 'attempt',CASE WHEN d.attempt_id IS NOT NULL THEN jsonb_build_object(
   'attemptId',d.attempt_id,'supervisorId',d.supervisor_id,'workerId',d.worker_id,'workspaceId',d.workspace_id,
   'assignmentVersion',d.assignment_version,'nodeId',d.node_id,'leaseId',d.lease_id) END,
 'reclaimed',CASE WHEN d.attempt_id IS NOT NULL THEN d.state='done' END,
 'cancellation',CASE WHEN d.cancel_request_id IS NOT NULL THEN jsonb_build_object(
   'requestId',d.cancel_request_id,'state',CASE WHEN d.cancel_resolved_at IS NULL THEN 'requested' ELSE 'resolved' END,
   'requestedAt',d.cancel_requested_at,'resolvedAt',d.cancel_resolved_at) END,
 'reason',CASE WHEN d.cancel_requested_at IS NOT NULL AND d.cancel_resolved_at IS NULL THEN 'cancel_requested' ELSE d.reason END)
$$;

CREATE OR REPLACE FUNCTION whippet_team_run_view(rid uuid, route text) RETURNS jsonb LANGUAGE sql STABLE STRICT AS $$
 SELECT whippet_team_dispatch_view(item.d,route)
 FROM (SELECT 1) seed LEFT JOIN LATERAL (
  SELECT d FROM team_dispatches d WHERE d.run_id=rid AND (d.state IN ('active','done') OR d.state='offered' AND d.offer_expires_at>now())
  ORDER BY d.created_at DESC,d.id DESC LIMIT 1
 ) item ON true
$$;
