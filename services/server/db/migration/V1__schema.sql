-- Whippet application schema
SET LOCAL check_function_bodies = false;

CREATE FUNCTION public.sequence_inspection_terminal() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
DECLARE serial bigint;
BEGIN
    IF EXISTS (SELECT 1 FROM inspection_runs WHERE run_id=NEW.id) THEN
        -- A row lock keeps terminal cursors in commit order, including across
        -- requests that finish in the opposite order from their queue positions.
        UPDATE inspection_terminal_sequence SET value=value+1 WHERE singleton RETURNING value INTO serial;
        UPDATE inspection_runs SET terminal_seq=serial WHERE run_id=NEW.id;
    END IF;
    RETURN NEW;
END;
$$;

CREATE FUNCTION public.whippet_check_dependency() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
DECLARE source_kind text; target_kind text; source_workspace uuid; target_workspace uuid;
BEGIN
 -- Dependencies are created only in the version's publication transaction.
 -- UPDATE/DELETE guards alone would still permit appending to an old version.
 IF NOT EXISTS(SELECT 1 FROM test_versions v WHERE v.id=NEW.version_id AND v.xmin::text=pg_current_xact_id()::text) THEN
  RAISE EXCEPTION 'dependencies must be inserted with their source version' USING ERRCODE='23514';
 END IF;
 SELECT t.kind,t.workspace_id INTO source_kind,source_workspace FROM test_versions v JOIN tests t ON t.id=v.test_id WHERE v.id=NEW.version_id;
 SELECT t.kind,t.workspace_id INTO target_kind,target_workspace FROM test_versions v JOIN tests t ON t.id=v.test_id WHERE v.id=NEW.module_version_id;
 IF source_kind IS DISTINCT FROM 'usecase' OR target_kind IS DISTINCT FROM 'module' OR source_workspace IS DISTINCT FROM target_workspace THEN
  RAISE EXCEPTION 'dependency must be a Module in the same Workspace' USING ERRCODE='23514';
 END IF;
 IF EXISTS(SELECT 1 FROM version_dependencies d JOIN test_versions existing ON existing.id=d.module_version_id
 JOIN test_versions incoming ON incoming.id=NEW.module_version_id WHERE d.version_id=NEW.version_id AND existing.test_id=incoming.test_id AND existing.id<>incoming.id) THEN
  RAISE EXCEPTION 'one module version per bundle' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END; $$;

CREATE FUNCTION public.whippet_preserve_cancel_history() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
 IF NEW.status IN ('cancelling','cancelled') THEN
  NEW.cancel_requested := true;
 ELSIF TG_OP = 'UPDATE' THEN
  IF OLD.cancel_requested IS TRUE THEN
   NEW.cancel_requested := true;
  ELSIF OLD.cancel_requested IS NULL THEN
   NEW.cancel_requested := NULL;
  END IF;
 END IF;
 RETURN NEW;
END;
$$;

CREATE FUNCTION public.whippet_protect_author_partial() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
 IF ROW(NEW.author_partial,NEW.author_partial_context_revision) IS DISTINCT FROM ROW(OLD.author_partial,OLD.author_partial_context_revision)
 AND (OLD.status IN ('succeeded','failed','cancelled','timed_out','interrupted') OR OLD.author_partial IS NOT NULL) THEN
  RAISE EXCEPTION 'author partial is immutable after completion' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END; $$;

CREATE FUNCTION public.whippet_protect_login_verification_snapshot() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    IF ROW(NEW.login_verification, NEW.login_request_id, NEW.login_requested_by, NEW.login_requested_bootstrap)
       IS DISTINCT FROM ROW(OLD.login_verification, OLD.login_request_id, OLD.login_requested_by, OLD.login_requested_bootstrap) THEN
        RAISE EXCEPTION 'login verification snapshot cannot be changed' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END;
$$;

CREATE FUNCTION public.whippet_protect_run_bundle() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
 IF ROW(NEW.files_snapshot,NEW.bundle_hash,NEW.bundle_metadata) IS DISTINCT FROM ROW(OLD.files_snapshot,OLD.bundle_hash,OLD.bundle_metadata) THEN
 RAISE EXCEPTION 'run bundle is immutable' USING ERRCODE='23514'; END IF;
 RETURN NEW;
END; $$;

CREATE FUNCTION public.whippet_protect_run_snapshot() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    IF ROW(NEW.id, NEW.test_id, NEW.version_id, NEW.kind, NEW.draft_revision,
           NEW.script_snapshot, NEW.script_hash, NEW.timeout_ms, NEW.created_at, NEW.author_payload, NEW.workspace_settings,
           NEW.editing_session_id, NEW.workspace_id, NEW.workspace_context, NEW.script_origin,
           NEW.authorization_revision, NEW.scope_proposal_id, NEW.author_engine)
       IS DISTINCT FROM
       ROW(OLD.id, OLD.test_id, OLD.version_id, OLD.kind, OLD.draft_revision,
           OLD.script_snapshot, OLD.script_hash, OLD.timeout_ms, OLD.created_at, OLD.author_payload, OLD.workspace_settings,
           OLD.editing_session_id, OLD.workspace_id, OLD.workspace_context, OLD.script_origin,
           OLD.authorization_revision, OLD.scope_proposal_id, OLD.author_engine) THEN
        RAISE EXCEPTION 'run snapshot cannot be changed' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END;
$$;

CREATE FUNCTION public.whippet_protect_test_kind() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
 IF ROW(NEW.kind,NEW.slug,NEW.workspace_id) IS DISTINCT FROM ROW(OLD.kind,OLD.slug,OLD.workspace_id) THEN
  RAISE EXCEPTION 'test kind, workspace and slug are immutable' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END; $$;

CREATE FUNCTION public.whippet_reject_snapshot_mutation() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    RAISE EXCEPTION 'immutable snapshot cannot be changed' USING ERRCODE='23514';
END;
$$;

CREATE FUNCTION public.whippet_run_activity_change() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    IF NEW.test_id IS NOT NULL AND
       (TG_OP = 'INSERT' OR (NEW.status, NEW.attempt_id, NEW.started_at, NEW.finished_at, NEW.author_partial)
           IS DISTINCT FROM (OLD.status, OLD.attempt_id, OLD.started_at, OLD.finished_at, OLD.author_partial)) THEN
        NEW.activity_xid := pg_current_xact_id();
        IF NEW.status IN ('succeeded','failed','cancelled','timed_out','interrupted') AND
           (TG_OP = 'INSERT' OR OLD.status NOT IN ('succeeded','failed','cancelled','timed_out','interrupted')) THEN
            NEW.activity_completion_xid := NEW.activity_xid;
        END IF;
    END IF;
    RETURN NEW;
END;
$$;

CREATE FUNCTION public.whippet_run_activity_progress() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    UPDATE runs SET activity_xid = pg_current_xact_id()
    WHERE id = NEW.run_id AND test_id IS NOT NULL AND attempt_id = NEW.attempt_id AND
          kind = 'author' AND status IN ('queued','dispatched','running','collecting','cancelling') AND
          activity_xid IS DISTINCT FROM pg_current_xact_id();
    RETURN NULL;
END;
$$;

CREATE FUNCTION public.whippet_run_activity_report() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    UPDATE runs SET activity_xid = pg_current_xact_id()
    WHERE id = NEW.run_id AND test_id IS NOT NULL AND attempt_id = NEW.attempt_id AND
          activity_xid IS DISTINCT FROM pg_current_xact_id();
    RETURN NULL;
END;
$$;

SET default_tablespace = '';

SET default_table_access_method = heap;

CREATE TABLE public.team_dispatches (
    id uuid NOT NULL,
    run_id uuid NOT NULL,
    workspace_id uuid NOT NULL,
    supervisor_id uuid NOT NULL,
    worker_id uuid NOT NULL,
    assignment_version integer NOT NULL,
    registration_id uuid NOT NULL,
    heartbeat_sequence integer NOT NULL,
    supervisor_config_version integer NOT NULL,
    mode text NOT NULL,
    state text NOT NULL,
    offer_expires_at timestamp with time zone,
    attempt_id uuid,
    node_id text,
    lease_id uuid,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    cancel_request_id uuid,
    cancel_requested_at timestamp with time zone,
    cancel_resolved_at timestamp with time zone,
    reason text,
    CONSTRAINT team_dispatches_assignment_version_check CHECK ((assignment_version > 0)),
    CONSTRAINT team_dispatches_check CHECK (((state = 'offered'::text) = (offer_expires_at IS NOT NULL))),
    CONSTRAINT team_dispatches_check1 CHECK (((state = ANY (ARRAY['active'::text, 'done'::text])) = (attempt_id IS NOT NULL))),
    CONSTRAINT team_dispatches_check2 CHECK (((mode = 'managed'::text) = (node_id IS NOT NULL))),
    CONSTRAINT team_dispatches_check3 CHECK ((((mode = 'external'::text) AND (attempt_id IS NOT NULL)) = (lease_id IS NOT NULL))),
    CONSTRAINT team_dispatches_check4 CHECK (((cancel_request_id IS NULL) = (cancel_requested_at IS NULL))),
    CONSTRAINT team_dispatches_check5 CHECK (((cancel_requested_at IS NULL) OR (attempt_id IS NOT NULL))),
    CONSTRAINT team_dispatches_check6 CHECK (((cancel_resolved_at IS NULL) OR (cancel_requested_at IS NOT NULL))),
    CONSTRAINT team_dispatches_mode_check CHECK ((mode = ANY (ARRAY['managed'::text, 'external'::text]))),
    CONSTRAINT team_dispatches_reason_check CHECK ((reason = 'outcome_unknown'::text)),
    CONSTRAINT team_dispatches_state_check CHECK ((state = ANY (ARRAY['offered'::text, 'active'::text, 'done'::text, 'withdrawn'::text])))
);

CREATE FUNCTION public.whippet_team_dispatch_view(d public.team_dispatches, route text) RETURNS jsonb
    LANGUAGE sql STABLE
    AS $$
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

CREATE FUNCTION public.whippet_team_route(ws uuid, run_kind text, author_engine text) RETURNS text
    LANGUAGE sql STABLE
    AS $_$
 SELECT CASE WHEN $2=ANY(w.team_run_kinds) THEN
   CASE WHEN $2='author' AND $3='external' THEN 'external' ELSE 'managed' END
 END
 FROM workspaces w WHERE w.id=$1
$_$;

CREATE FUNCTION public.whippet_team_run_view(rid uuid, route text) RETURNS jsonb
    LANGUAGE sql STABLE STRICT
    AS $$
 SELECT whippet_team_dispatch_view(item.d,route)
 FROM (SELECT 1) seed LEFT JOIN LATERAL (
  SELECT d FROM team_dispatches d WHERE d.run_id=rid AND (d.state IN ('active','done') OR d.state='offered' AND d.offer_expires_at>now())
  ORDER BY d.created_at DESC,d.id DESC LIMIT 1
 ) item ON true
$$;

CREATE TABLE public.agent_browser_calls (
    session_id uuid NOT NULL,
    call_id uuid NOT NULL,
    request_hash bytea NOT NULL,
    state text NOT NULL,
    reply_error text,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT agent_browser_calls_state_check CHECK ((state = ANY (ARRAY['sent'::text, 'replied'::text, 'unknown'::text])))
);

CREATE TABLE public.agent_browser_leases (
    session_id uuid NOT NULL,
    lease_id uuid NOT NULL,
    request_id uuid NOT NULL,
    token_id uuid NOT NULL,
    workspace_id uuid NOT NULL,
    manager_id text NOT NULL,
    manager_epoch uuid NOT NULL,
    registry_version text NOT NULL,
    registry_sha256 text NOT NULL,
    workspace_context jsonb NOT NULL,
    authorization_revision bigint NOT NULL,
    state text NOT NULL,
    reclaimed boolean DEFAULT false NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    deadline_at timestamp with time zone NOT NULL,
    last_activity_at timestamp with time zone,
    close_sent_at timestamp with time zone,
    author_run_id uuid,
    CONSTRAINT agent_browser_leases_check CHECK (((state = 'closed'::text) = reclaimed)),
    CONSTRAINT agent_browser_leases_state_check CHECK ((state = ANY (ARRAY['opening'::text, 'ready'::text, 'closing'::text, 'reclaim_pending'::text, 'closed'::text])))
);

CREATE TABLE public.agent_draft_sources (
    test_id uuid NOT NULL,
    token_id uuid NOT NULL,
    workspace_id uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE public.agent_interactive_operations (
    token_id uuid NOT NULL,
    tool_name text NOT NULL,
    request_id uuid NOT NULL,
    request_hash bytea NOT NULL,
    result jsonb NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT agent_interactive_operations_tool_name_check CHECK ((tool_name = ANY (ARRAY['draft_create'::text, 'author_start'::text, 'validation_request'::text])))
);

CREATE TABLE public.agent_tokens (
    id uuid NOT NULL,
    workspace_id uuid NOT NULL,
    name text NOT NULL,
    token_hash bytea NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    revoked_at timestamp with time zone,
    last_used_at timestamp with time zone,
    claim_paused boolean DEFAULT false NOT NULL,
    control_revision integer DEFAULT 1 NOT NULL,
    successor_id uuid,
    interactive_at timestamp with time zone,
    claim_at timestamp with time zone,
    issued_agent_id uuid,
    team_worker_id uuid,
    CONSTRAINT agent_tokens_check CHECK (((successor_id IS NULL) OR ((revoked_at IS NOT NULL) AND (successor_id <> id)))),
    CONSTRAINT agent_tokens_check1 CHECK (((team_worker_id IS NULL) OR (issued_agent_id IS NULL))),
    CONSTRAINT agent_tokens_control_revision_check CHECK ((control_revision > 0)),
    CONSTRAINT agent_tokens_name_check CHECK (((char_length(name) >= 1) AND (char_length(name) <= 100)))
);

CREATE TABLE public.agent_tool_audit (
    id uuid NOT NULL,
    token_id uuid NOT NULL,
    workspace_id uuid NOT NULL,
    tool_name text NOT NULL,
    decision text NOT NULL,
    occurred_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT agent_tool_audit_decision_check CHECK ((decision = ANY (ARRAY['allowed'::text, 'denied'::text, 'rate_limited'::text, 'failed'::text])))
);

CREATE TABLE public.artifacts (
    run_id uuid NOT NULL,
    name text NOT NULL,
    attempt_id uuid NOT NULL,
    storage_key text NOT NULL,
    size_bytes bigint NOT NULL,
    sha256 text NOT NULL,
    uploaded_at timestamp with time zone DEFAULT now() NOT NULL,
    custom_report_index_complete boolean,
    custom_report_index_pngs text[],
    CONSTRAINT artifacts_name_check CHECK (((name = ANY (ARRAY['report.html'::text, 'results.json'::text, 'author.json'::text, 'custom-report.html'::text, 'custom-report.json'::text])) OR (name ~ '^data/[0-9a-f]{40}[.](png|zip|md)$'::text))),
    CONSTRAINT artifacts_size_bytes_check CHECK ((size_bytes >= 0))
);

CREATE TABLE public.author_chain_budgets (
    run_id uuid NOT NULL,
    root_run_id uuid NOT NULL,
    ordinal integer NOT NULL,
    max_runs integer NOT NULL,
    budget_limit jsonb NOT NULL,
    spent_before jsonb NOT NULL,
    CONSTRAINT author_chain_budgets_budget_limit_check CHECK ((jsonb_typeof(budget_limit) = 'object'::text)),
    CONSTRAINT author_chain_budgets_check CHECK (((ordinal = 1) = (run_id = root_run_id))),
    CONSTRAINT author_chain_budgets_max_runs_check CHECK ((max_runs = 3)),
    CONSTRAINT author_chain_budgets_ordinal_check CHECK (((ordinal >= 1) AND (ordinal <= 3))),
    CONSTRAINT author_chain_budgets_spent_before_check CHECK ((jsonb_typeof(spent_before) = 'object'::text))
);

CREATE TABLE public.author_continuations (
    source_run_id uuid NOT NULL,
    run_id uuid NOT NULL,
    editing_session_id uuid NOT NULL,
    revision integer NOT NULL,
    CONSTRAINT author_continuations_revision_check CHECK ((revision > 0))
);

CREATE TABLE public.conversations (
    id uuid NOT NULL,
    test_id uuid,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    editing_session_id uuid,
    workspace_id uuid NOT NULL,
    owner_type text DEFAULT 'test'::text NOT NULL,
    context_revision bigint DEFAULT 0 NOT NULL,
    conversation_summary text,
    CONSTRAINT conversations_context_revision_check CHECK ((context_revision >= 0)),
    CONSTRAINT conversations_owner_check CHECK ((((owner_type = 'workspace'::text) AND (test_id IS NULL) AND (editing_session_id IS NULL)) OR ((owner_type = 'test'::text) AND (test_id IS NOT NULL)))),
    CONSTRAINT conversations_owner_type_check CHECK ((owner_type = ANY (ARRAY['test'::text, 'workspace'::text])))
);

CREATE TABLE public.custom_report_adoptions (
    editing_session_id uuid NOT NULL,
    actor_id text NOT NULL,
    request_id uuid NOT NULL,
    request_hash text NOT NULL,
    preview_id uuid NOT NULL,
    response jsonb NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE public.custom_report_previews (
    id uuid NOT NULL,
    editing_session_id uuid NOT NULL,
    request_id uuid NOT NULL,
    request_hash text NOT NULL,
    draft_revision integer NOT NULL,
    validation_run_id uuid NOT NULL,
    evidence_run_id uuid NOT NULL,
    source_preview_id uuid,
    settings jsonb NOT NULL,
    capture_hash text NOT NULL,
    display_hash text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT custom_report_previews_draft_revision_check CHECK ((draft_revision > 0))
);

CREATE TABLE public.custom_report_sessions (
    editing_session_id uuid NOT NULL,
    state_revision bigint NOT NULL,
    draft_revision integer NOT NULL,
    validation_run_id uuid NOT NULL,
    decision text NOT NULL,
    candidate jsonb,
    latest_preview_id uuid,
    preview_request_id uuid,
    adopted_preview_id uuid,
    CONSTRAINT custom_report_sessions_check CHECK (((decision = 'configure'::text) OR ((candidate IS NULL) AND (latest_preview_id IS NULL) AND (preview_request_id IS NULL)))),
    CONSTRAINT custom_report_sessions_check1 CHECK (((candidate IS NOT NULL) OR ((latest_preview_id IS NULL) AND (preview_request_id IS NULL)))),
    CONSTRAINT custom_report_sessions_check2 CHECK (((adopted_preview_id IS NULL) OR ((decision = 'configure'::text) AND (candidate IS NOT NULL) AND (latest_preview_id IS NOT NULL) AND (adopted_preview_id = latest_preview_id)))),
    CONSTRAINT custom_report_sessions_decision_check CHECK ((decision = ANY (ARRAY['undecided'::text, 'configure'::text, 'skip'::text]))),
    CONSTRAINT custom_report_sessions_draft_revision_check CHECK ((draft_revision > 0)),
    CONSTRAINT custom_report_sessions_state_revision_check CHECK ((state_revision > 0))
);

CREATE TABLE public.deployment_retests (
    run_id uuid NOT NULL,
    workspace_id uuid NOT NULL,
    test_id uuid NOT NULL,
    version_id uuid NOT NULL,
    project_slug text NOT NULL,
    environment text NOT NULL,
    deployment_id text NOT NULL,
    artifact_revision text NOT NULL,
    target_origin text NOT NULL,
    proof_path text NOT NULL,
    check_plan jsonb NOT NULL,
    observation jsonb
);

CREATE TABLE public.draft_revisions (
    test_id uuid NOT NULL,
    revision integer NOT NULL,
    script text NOT NULL,
    script_hash text NOT NULL,
    timeout_ms integer NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    workspace_settings jsonb NOT NULL,
    workspace_context jsonb,
    script_origin text DEFAULT 'legacy'::text NOT NULL,
    module jsonb,
    stages jsonb DEFAULT '[]'::jsonb NOT NULL,
    CONSTRAINT draft_revisions_revision_check CHECK ((revision > 0)),
    CONSTRAINT draft_revisions_script_origin_check CHECK ((script_origin = ANY (ARRAY['ai'::text, 'manual'::text, 'legacy'::text]))),
    CONSTRAINT draft_revisions_stages_check CHECK ((jsonb_typeof(stages) = 'array'::text)),
    CONSTRAINT draft_revisions_timeout_ms_check CHECK ((timeout_ms > 0))
);

CREATE TABLE public.drafts (
    test_id uuid NOT NULL,
    current_revision integer NOT NULL,
    validation_run_id uuid,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    editing_session_id uuid NOT NULL,
    summary_run_id uuid,
    summary_description text,
    summary_background text,
    summary_name text,
    summary_suggested_tags jsonb DEFAULT '[]'::jsonb NOT NULL,
    CONSTRAINT drafts_summary_suggested_tags_check CHECK ((jsonb_typeof(summary_suggested_tags) = 'array'::text))
);

CREATE TABLE public.editing_sessions (
    id uuid NOT NULL,
    test_id uuid NOT NULL,
    status text NOT NULL,
    source_version_id uuid,
    conversation_id uuid NOT NULL,
    conversation_summary text,
    context_revision bigint DEFAULT 0 NOT NULL,
    published_version_id uuid,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    closed_at timestamp with time zone,
    replacement_test_id uuid,
    CONSTRAINT editing_sessions_context_revision_check CHECK ((context_revision >= 0)),
    CONSTRAINT editing_sessions_status_check CHECK ((status = ANY (ARRAY['active'::text, 'discarding'::text, 'discarded'::text, 'published'::text])))
);

CREATE TABLE public.external_author_claims (
    run_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    lease_id uuid NOT NULL,
    token_id uuid NOT NULL,
    workspace_id uuid NOT NULL,
    request_id uuid NOT NULL,
    state text NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    deadline_at timestamp with time zone NOT NULL,
    context_revision bigint NOT NULL,
    allowed_tools jsonb NOT NULL,
    browser_session_id uuid,
    submit_id uuid,
    submit_hash bytea,
    result jsonb,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT external_author_claims_state_check CHECK ((state = ANY (ARRAY['active'::text, 'submitted'::text, 'timed_out'::text, 'cancelled'::text, 'revoked'::text])))
);

CREATE TABLE public.external_author_tool_calls (
    run_id uuid NOT NULL,
    call_id uuid NOT NULL,
    request_hash bytea NOT NULL,
    state text NOT NULL,
    result jsonb,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT external_author_tool_calls_state_check CHECK ((state = ANY (ARRAY['sent'::text, 'pending'::text, 'replied'::text, 'unknown'::text])))
);

CREATE TABLE public.gateway_author_dispatches (
    run_id uuid NOT NULL,
    workspace_id uuid NOT NULL,
    project_id text NOT NULL,
    actor_id text,
    submission jsonb NOT NULL,
    checked_at timestamp with time zone DEFAULT now() NOT NULL,
    submit_started boolean DEFAULT false NOT NULL,
    task_id text,
    gateway_attempt_id text,
    lease_version bigint,
    node_id text,
    remote_cancelling boolean DEFAULT false NOT NULL,
    worker_result text,
    settled_at timestamp with time zone,
    actor_token_id uuid,
    assignment_model_id text,
    worker_result_payload jsonb,
    rejected_capability text,
    author_snapshot jsonb,
    corgi_workspace_id text NOT NULL,
    corgi_project_id text NOT NULL,
    target_type text DEFAULT 'agent'::text NOT NULL,
    target_id text NOT NULL,
    assigned_agent_id text,
    last_gateway_status text,
    last_reason_code text,
    retry_after timestamp with time zone,
    CONSTRAINT gateway_author_dispatches_check CHECK (((gateway_attempt_id IS NULL) = (lease_version IS NULL))),
    CONSTRAINT gateway_author_dispatches_check1 CHECK (((gateway_attempt_id IS NULL) = (node_id IS NULL))),
    CONSTRAINT gateway_author_dispatches_check2 CHECK (((gateway_attempt_id IS NULL) OR (task_id IS NOT NULL))),
    CONSTRAINT gateway_author_dispatches_check3 CHECK (((worker_result IS NULL) OR (gateway_attempt_id IS NOT NULL))),
    CONSTRAINT gateway_author_dispatches_check4 CHECK (((actor_id IS NOT NULL) <> (actor_token_id IS NOT NULL))),
    CONSTRAINT gateway_author_dispatches_lease_version_check CHECK ((lease_version > 0)),
    CONSTRAINT gateway_author_dispatches_worker_result_check CHECK ((worker_result = ANY (ARRAY['succeeded'::text, 'failed'::text, 'timed_out'::text, 'cancelled'::text])))
);

CREATE TABLE public.gateway_browser_reservations (
    session_id uuid NOT NULL,
    project_id text NOT NULL,
    node_id text NOT NULL,
    acquire_started boolean DEFAULT false NOT NULL,
    checked_at timestamp with time zone DEFAULT now() NOT NULL,
    lease_id text,
    lease_version bigint,
    expires_at timestamp with time zone,
    settled_at timestamp with time zone,
    corgi_workspace_id text NOT NULL,
    corgi_project_id text NOT NULL,
    retry_after timestamp with time zone,
    CONSTRAINT gateway_browser_reservations_check CHECK (((lease_id IS NULL) = (lease_version IS NULL))),
    CONSTRAINT gateway_browser_reservations_check1 CHECK (((lease_id IS NULL) = (expires_at IS NULL))),
    CONSTRAINT gateway_browser_reservations_lease_version_check CHECK ((lease_version > 0))
);

CREATE TABLE public.gateway_external_candidates (
    run_id uuid NOT NULL,
    submit_id uuid NOT NULL,
    output_hash bytea NOT NULL,
    output jsonb NOT NULL
);

CREATE TABLE public.gateway_external_requests (
    run_id uuid NOT NULL,
    token_id uuid NOT NULL,
    request_id uuid NOT NULL,
    claim_receipt_request_id uuid
);

CREATE TABLE public.gateway_tool_calls (
    run_id uuid NOT NULL,
    call_id uuid NOT NULL,
    tool_id text NOT NULL,
    argument_digest text NOT NULL
);

CREATE TABLE public.harness_history_calls (
    run_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    call_id uuid NOT NULL,
    request_hash text NOT NULL,
    result jsonb NOT NULL
);

CREATE TABLE public.inspection_report_links (
    run_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    report_public_id uuid NOT NULL,
    report_url text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE public.inspection_runs (
    run_id uuid NOT NULL,
    workspace_id uuid NOT NULL,
    environment text NOT NULL,
    target_origin text NOT NULL,
    project_slug text NOT NULL,
    request_id uuid NOT NULL,
    check_key text NOT NULL,
    expected_assertion text NOT NULL,
    observed_assertion text,
    observed_target boolean DEFAULT false NOT NULL,
    terminal_seq bigint
);

CREATE TABLE public.inspection_terminal_sequence (
    singleton boolean NOT NULL,
    value bigint NOT NULL,
    CONSTRAINT inspection_terminal_sequence_singleton_check CHECK (singleton)
);

CREATE TABLE public.managers (
    id text NOT NULL,
    capacity integer,
    last_seen_at timestamp with time zone DEFAULT now() NOT NULL,
    dispatch_state text DEFAULT 'enabled'::text NOT NULL,
    dispatch_workspace_ids uuid[],
    dispatch_revision integer DEFAULT 1 NOT NULL,
    last_heartbeat_at timestamp with time zone,
    legacy_node boolean DEFAULT false NOT NULL,
    legacy_allowed boolean DEFAULT false NOT NULL,
    access_token_id uuid,
    access_token_hash bytea,
    CONSTRAINT managers_capacity_check CHECK ((capacity > 0)),
    CONSTRAINT managers_check CHECK (((dispatch_state = 'removed'::text) = COALESCE((cardinality(dispatch_workspace_ids) = 0), false))),
    CONSTRAINT managers_check1 CHECK (((NOT legacy_allowed) OR (legacy_node AND (access_token_id IS NULL)))),
    CONSTRAINT managers_check2 CHECK (((access_token_hash IS NULL) OR (access_token_id IS NOT NULL))),
    CONSTRAINT managers_dispatch_revision_check CHECK ((dispatch_revision > 0)),
    CONSTRAINT managers_dispatch_state_check CHECK ((dispatch_state = ANY (ARRAY['enabled'::text, 'paused'::text, 'draining'::text, 'removed'::text])))
);

CREATE TABLE public.messages (
    id uuid NOT NULL,
    sequence bigint NOT NULL,
    conversation_id uuid NOT NULL,
    role text NOT NULL,
    content text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    run_id uuid,
    base_revision integer,
    applied_revision integer,
    proposed_script text,
    validation_run_id uuid,
    new_test_needed boolean DEFAULT false NOT NULL,
    CONSTRAINT messages_applied_revision_check CHECK ((applied_revision > 0)),
    CONSTRAINT messages_base_revision_check CHECK ((base_revision > 0)),
    CONSTRAINT messages_role_check CHECK ((role = ANY (ARRAY['user'::text, 'assistant'::text])))
);

ALTER TABLE public.messages ALTER COLUMN sequence ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME public.messages_sequence_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);

CREATE TABLE public.module_validation_requests (
    source_run_id uuid NOT NULL,
    test_id uuid NOT NULL,
    editing_session_id uuid NOT NULL,
    revision integer NOT NULL,
    context_revision bigint NOT NULL,
    validation_run_id uuid,
    resolved boolean DEFAULT false NOT NULL
);

CREATE TABLE public.module_version_candidates (
    id uuid NOT NULL,
    test_id uuid NOT NULL,
    editing_session_id uuid NOT NULL,
    revision integer NOT NULL,
    bundle_hash text NOT NULL,
    CONSTRAINT module_version_candidates_bundle_hash_check CHECK ((bundle_hash ~ '^[0-9a-f]{64}$'::text))
);

CREATE TABLE public.new_test_reviews (
    editing_session_id uuid NOT NULL,
    id uuid NOT NULL,
    matched_test_id uuid,
    request_text text,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    continued_run_id uuid,
    CONSTRAINT new_test_reviews_check CHECK (((matched_test_id IS NULL) = (request_text IS NULL))),
    CONSTRAINT new_test_reviews_check1 CHECK (((continued_run_id IS NULL) OR (matched_test_id IS NULL)))
);

CREATE TABLE public.plan_candidates (
    id uuid NOT NULL,
    sequence bigint NOT NULL,
    run_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    editing_session_id uuid NOT NULL,
    base_revision integer NOT NULL,
    context_revision bigint NOT NULL,
    content_hash text NOT NULL,
    stages jsonb NOT NULL
);

CREATE SEQUENCE public.plan_candidates_sequence_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.plan_candidates_sequence_seq OWNED BY public.plan_candidates.sequence;

CREATE TABLE public.plan_module_candidates (
    id uuid NOT NULL,
    plan_id uuid NOT NULL,
    stage_id text NOT NULL,
    source_run_id uuid NOT NULL,
    test_id uuid NOT NULL,
    editing_session_id uuid NOT NULL,
    revision integer NOT NULL,
    context_revision bigint NOT NULL,
    bundle_hash text NOT NULL,
    CONSTRAINT plan_module_candidates_bundle_hash_check CHECK ((bundle_hash ~ '^[0-9a-f]{64}$'::text))
);

CREATE TABLE public.plan_operations (
    plan_id uuid NOT NULL,
    operation text NOT NULL,
    request_revision integer NOT NULL,
    result jsonb NOT NULL,
    CONSTRAINT plan_operations_operation_check CHECK ((operation = ANY (ARRAY['confirm'::text, 'cancel'::text, 'publish'::text]))),
    CONSTRAINT plan_operations_request_revision_check CHECK ((request_revision > 0))
);

CREATE TABLE public.plan_publications (
    plan_id uuid NOT NULL,
    request_revision integer NOT NULL,
    summary_run_id uuid NOT NULL,
    result jsonb NOT NULL
);

CREATE TABLE public.plan_stage_author_bindings (
    run_id uuid NOT NULL,
    plan_id uuid NOT NULL,
    stage_id text NOT NULL,
    binding jsonb NOT NULL,
    CONSTRAINT plan_stage_author_bindings_binding_check CHECK ((jsonb_typeof(binding) = 'object'::text))
);

CREATE TABLE public.plan_stage_continuations (
    source_run_id uuid NOT NULL,
    run_id uuid NOT NULL,
    plan_id uuid NOT NULL,
    stage_id text NOT NULL,
    request_plan_revision integer NOT NULL,
    request jsonb NOT NULL,
    result jsonb NOT NULL,
    CONSTRAINT plan_stage_continuations_request_plan_revision_check CHECK ((request_plan_revision > 0))
);

CREATE TABLE public.plan_stage_retries (
    plan_id uuid NOT NULL,
    request_plan_revision integer NOT NULL,
    stage_id text NOT NULL,
    request jsonb NOT NULL,
    source_author_run_id uuid NOT NULL,
    source_validation_run_id uuid,
    new_author_run_id uuid NOT NULL,
    result jsonb NOT NULL,
    CONSTRAINT plan_stage_retries_request_plan_revision_check CHECK ((request_plan_revision > 0))
);

CREATE TABLE public.plan_stage_split_runs (
    plan_id uuid NOT NULL,
    stage_id text NOT NULL,
    run_id uuid NOT NULL
);

CREATE TABLE public.plan_stage_splits (
    plan_id uuid NOT NULL,
    source_stage_id text NOT NULL,
    request_revision integer NOT NULL,
    request jsonb NOT NULL,
    source_stage jsonb NOT NULL,
    policy jsonb NOT NULL,
    result jsonb NOT NULL,
    CONSTRAINT plan_stage_splits_request_revision_check CHECK ((request_revision > 0))
);

CREATE TABLE public.plan_summaries (
    run_id uuid NOT NULL,
    plan_id uuid NOT NULL,
    batch_hash text NOT NULL,
    output jsonb
);

CREATE TABLE public.plans (
    id uuid NOT NULL,
    test_id uuid NOT NULL,
    editing_session_id uuid NOT NULL,
    revision integer NOT NULL,
    base_revision integer NOT NULL,
    context_revision bigint NOT NULL,
    status text NOT NULL,
    stages jsonb NOT NULL,
    validation_run_id uuid,
    error text,
    script_origin text DEFAULT 'manual'::text NOT NULL,
    through_stage_id text,
    gateway_actor_id text,
    gateway_execution boolean DEFAULT false NOT NULL,
    CONSTRAINT plans_base_revision_check CHECK ((base_revision > 0)),
    CONSTRAINT plans_context_revision_check CHECK ((context_revision >= 0)),
    CONSTRAINT plans_revision_check CHECK ((revision > 0)),
    CONSTRAINT plans_script_origin_check CHECK ((script_origin = ANY (ARRAY['manual'::text, 'ai'::text]))),
    CONSTRAINT plans_stages_check CHECK (((jsonb_typeof(stages) = 'array'::text) AND ((jsonb_array_length(stages) >= 1) AND (jsonb_array_length(stages) <= 32)))),
    CONSTRAINT plans_status_check CHECK ((status = ANY (ARRAY['draft'::text, 'confirmed'::text, 'running'::text, 'composed'::text, 'done'::text, 'stopped'::text])))
);

CREATE TABLE public.platform_tool_calls (
    run_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    call_id uuid NOT NULL,
    request_hash text NOT NULL,
    result jsonb NOT NULL
);

CREATE TABLE public.platform_users (
    id text NOT NULL,
    display_name text NOT NULL,
    site_role text NOT NULL,
    CONSTRAINT platform_users_site_role_check CHECK ((site_role = ANY (ARRAY['superadmin'::text, 'site_admin'::text, 'none'::text])))
);

CREATE TABLE public.run_events (
    run_id uuid NOT NULL,
    event_id text NOT NULL,
    attempt_id uuid NOT NULL,
    kind text NOT NULL,
    message text DEFAULT ''::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT run_events_kind_check CHECK ((kind = ANY (ARRAY['started'::text, 'log'::text])))
);

CREATE TABLE public.runs (
    id uuid NOT NULL,
    queue_seq bigint NOT NULL,
    test_id uuid,
    version_id uuid,
    script_snapshot text NOT NULL,
    timeout_ms integer NOT NULL,
    status text DEFAULT 'queued'::text NOT NULL,
    manager_id text,
    attempt_id uuid,
    acknowledged_at timestamp with time zone,
    slot_released boolean DEFAULT true NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    started_at timestamp with time zone,
    finished_at timestamp with time zone,
    error text DEFAULT ''::text NOT NULL,
    kind text DEFAULT 'run'::text NOT NULL,
    draft_revision integer,
    script_hash text,
    author_payload jsonb,
    author_reported_status text,
    workspace_settings jsonb NOT NULL,
    editing_session_id uuid,
    workspace_id uuid NOT NULL,
    workspace_context jsonb,
    script_origin text DEFAULT 'legacy'::text NOT NULL,
    authorization_revision bigint,
    scope_proposal_id uuid,
    resolved_role_ids uuid[] DEFAULT '{}'::uuid[] NOT NULL,
    author_partial jsonb,
    author_partial_context_revision bigint,
    files_snapshot jsonb,
    bundle_hash text,
    bundle_metadata jsonb,
    cancel_requested boolean DEFAULT false,
    author_engine text DEFAULT 'builtin'::text NOT NULL,
    author_intent_checked boolean DEFAULT false NOT NULL,
    login_verification jsonb,
    login_request_id uuid,
    login_requested_by text,
    login_requested_bootstrap boolean DEFAULT false NOT NULL,
    login_attempt_deadline timestamp with time zone,
    login_result_receipt bytea,
    resolved_account_bindings jsonb DEFAULT '[]'::jsonb NOT NULL,
    team_mode text,
    activity_xid xid8,
    activity_completion_xid xid8,
    custom_report jsonb,
    CONSTRAINT author_partial_shape CHECK (((author_partial IS NULL) OR ((kind = 'author'::text) AND (test_id IS NOT NULL) AND (jsonb_typeof(author_partial) = 'object'::text)))),
    CONSTRAINT run_bundle_complete CHECK ((((files_snapshot IS NULL) AND (bundle_hash IS NULL) AND (bundle_metadata IS NULL)) OR ((files_snapshot IS NOT NULL) AND (jsonb_typeof(files_snapshot) = 'array'::text) AND ((jsonb_array_length(files_snapshot) >= 1) AND (jsonb_array_length(files_snapshot) <= 64)) AND (bundle_hash IS NOT NULL) AND (bundle_hash ~ '^[a-f0-9]{64}$'::text) AND (bundle_metadata IS NOT NULL) AND (jsonb_typeof(bundle_metadata) = 'object'::text) AND (kind <> 'author'::text)))),
    CONSTRAINT runs_author_engine_check CHECK ((author_engine = ANY (ARRAY['builtin'::text, 'external'::text]))),
    CONSTRAINT runs_author_reported_status_check CHECK ((author_reported_status = ANY (ARRAY['succeeded'::text, 'failed'::text, 'timed_out'::text, 'cancelled'::text]))),
    CONSTRAINT runs_check CHECK (((custom_report IS NULL) OR (((kind = ANY (ARRAY['run'::text, 'validation'::text])) AND (jsonb_typeof(custom_report) = 'object'::text) AND ((custom_report -> 'schemaVersion'::text) = '1'::jsonb) AND (jsonb_typeof((custom_report -> 'items'::text)) = 'array'::text)) IS TRUE))),
    CONSTRAINT runs_check1 CHECK ((slot_released OR (attempt_id IS NOT NULL))),
    CONSTRAINT runs_kind_snapshot_check CHECK ((((test_id IS NOT NULL) AND (((kind = 'run'::text) AND (version_id IS NOT NULL) AND (draft_revision IS NULL) AND (author_payload IS NULL)) OR ((kind = 'validation'::text) AND (version_id IS NULL) AND (draft_revision IS NOT NULL) AND (script_hash IS NOT NULL) AND (author_payload IS NULL)) OR ((kind = 'author'::text) AND (version_id IS NULL) AND (draft_revision IS NOT NULL) AND (script_hash IS NOT NULL) AND (author_payload IS NOT NULL)))) OR ((test_id IS NULL) AND (kind = 'author'::text) AND (version_id IS NULL) AND (draft_revision IS NULL) AND (editing_session_id IS NULL) AND (author_payload IS NOT NULL) AND ((author_payload ->> 'skillId'::text) = 'workspace-author'::text) AND ((author_payload ->> 'skillVersion'::text) = '1'::text)) OR ((test_id IS NULL) AND (kind = 'workspace_login_verification'::text) AND (version_id IS NULL) AND (draft_revision IS NULL) AND (editing_session_id IS NULL) AND (author_payload IS NULL) AND (script_snapshot = ''::text) AND (script_origin = 'legacy'::text) AND (scope_proposal_id IS NOT NULL) AND (author_engine = 'builtin'::text) AND (files_snapshot IS NULL) AND (bundle_hash IS NULL) AND (bundle_metadata IS NULL)))),
    CONSTRAINT runs_login_verification_fields CHECK ((((kind = 'workspace_login_verification'::text) AND (login_verification IS NOT NULL) AND (login_request_id IS NOT NULL)) OR ((kind <> 'workspace_login_verification'::text) AND (login_verification IS NULL) AND (login_request_id IS NULL) AND (login_requested_by IS NULL) AND (NOT login_requested_bootstrap) AND (login_result_receipt IS NULL) AND (login_attempt_deadline IS NULL)))),
    CONSTRAINT runs_manager_id_attempt_id_check CHECK ((((manager_id IS NULL) AND (attempt_id IS NULL)) OR ((manager_id IS NOT NULL) AND (attempt_id IS NOT NULL)) OR ((manager_id IS NULL) AND (attempt_id IS NOT NULL) AND (kind = 'author'::text) AND (author_engine = 'external'::text)))),
    CONSTRAINT runs_resolved_role_ids_check CHECK ((cardinality(resolved_role_ids) <= 10)),
    CONSTRAINT runs_script_origin_check CHECK ((script_origin = ANY (ARRAY['ai'::text, 'manual'::text, 'legacy'::text]))),
    CONSTRAINT runs_status_check CHECK ((status = ANY (ARRAY['queued'::text, 'dispatched'::text, 'running'::text, 'collecting'::text, 'succeeded'::text, 'failed'::text, 'cancelling'::text, 'cancelled'::text, 'timed_out'::text, 'interrupted'::text]))),
    CONSTRAINT runs_team_mode_check CHECK ((team_mode = ANY (ARRAY['managed'::text, 'external'::text]))),
    CONSTRAINT runs_timeout_ms_check CHECK ((timeout_ms > 0))
);

ALTER TABLE public.runs ALTER COLUMN queue_seq ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME public.runs_queue_seq_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);

CREATE TABLE public.site_ai_agent_keys (
    agent_id uuid NOT NULL,
    workspace_id uuid NOT NULL,
    version integer NOT NULL,
    nonce bytea NOT NULL,
    ciphertext bytea NOT NULL,
    revoked_at timestamp with time zone,
    CONSTRAINT site_ai_agent_keys_version_check CHECK ((version > 0))
);

CREATE TABLE public.site_ai_agent_routes (
    workspace_id uuid NOT NULL,
    skill_id text NOT NULL,
    agent_id uuid NOT NULL,
    CONSTRAINT site_ai_agent_routes_skill_id_check CHECK ((skill_id = ANY (ARRAY['test-author'::text, 'workspace-author'::text, 'acceptance-summary'::text, 'module-authoring'::text, 'usecase-planner'::text])))
);

CREATE TABLE public.site_ai_agents (
    id uuid NOT NULL,
    workspace_id uuid NOT NULL,
    name text NOT NULL,
    revision integer DEFAULT 1 NOT NULL,
    mode text NOT NULL,
    engine text NOT NULL,
    provider text NOT NULL,
    model text NOT NULL,
    runtime jsonb,
    key_version integer,
    key_configured boolean DEFAULT false NOT NULL,
    token_id uuid,
    probe_id uuid,
    status text NOT NULL,
    reason text,
    verified_at timestamp with time zone,
    verified_skills text[] DEFAULT '{}'::text[] NOT NULL,
    verified_manager_id text,
    verified_worker_revision text,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT site_ai_agents_check CHECK ((((mode = 'managed'::text) AND (runtime IS NOT NULL) AND (key_version IS NOT NULL) AND (token_id IS NULL)) OR ((mode = 'self_managed'::text) AND (engine <> 'builtin'::text) AND (runtime IS NULL) AND (key_version IS NULL) AND (NOT key_configured) AND (token_id IS NOT NULL)))),
    CONSTRAINT site_ai_agents_engine_check CHECK ((engine = ANY (ARRAY['builtin'::text, 'vercel'::text, 'pi'::text]))),
    CONSTRAINT site_ai_agents_key_version_check CHECK ((key_version > 0)),
    CONSTRAINT site_ai_agents_mode_check CHECK ((mode = ANY (ARRAY['managed'::text, 'self_managed'::text]))),
    CONSTRAINT site_ai_agents_provider_check CHECK ((provider = ANY (ARRAY['opencode'::text, 'openai-responses'::text]))),
    CONSTRAINT site_ai_agents_revision_check CHECK ((revision > 0)),
    CONSTRAINT site_ai_agents_status_check CHECK ((status = ANY (ARRAY['waiting_connection'::text, 'verifying'::text, 'ready'::text, 'failed'::text, 'disabled'::text])))
);

CREATE TABLE public.site_ai_mcp_registrations (
    token_id uuid NOT NULL,
    id uuid NOT NULL,
    engine text NOT NULL,
    provider text NOT NULL,
    model text NOT NULL,
    skills text[] NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    challenge_id uuid,
    challenge_expires_at timestamp with time zone,
    probe_status text,
    CONSTRAINT site_ai_mcp_registrations_check CHECK (((challenge_id IS NULL) = (challenge_expires_at IS NULL))),
    CONSTRAINT site_ai_mcp_registrations_probe_status_check CHECK ((probe_status = ANY (ARRAY['passed'::text, 'provider_auth_failed'::text, 'provider_unavailable'::text, 'probe_failed'::text])))
);

CREATE TABLE public.site_ai_provisions (
    id uuid NOT NULL,
    agent_id uuid NOT NULL,
    workspace_id uuid NOT NULL,
    manager_id text NOT NULL,
    manager_epoch uuid NOT NULL,
    worker_revision text NOT NULL,
    skills text[] NOT NULL,
    secret_version integer NOT NULL,
    runtime jsonb NOT NULL,
    state text NOT NULL,
    result_status text,
    result_code text,
    reclaimed boolean DEFAULT false NOT NULL,
    deadline_at timestamp with time zone NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT site_ai_provisions_check CHECK (((state = 'done'::text) = reclaimed)),
    CONSTRAINT site_ai_provisions_check1 CHECK (((NOT reclaimed) OR (result_status IS NOT NULL))),
    CONSTRAINT site_ai_provisions_result_status_check CHECK ((result_status = ANY (ARRAY['succeeded'::text, 'failed'::text, 'cancelled'::text, 'timed_out'::text]))),
    CONSTRAINT site_ai_provisions_state_check CHECK ((state = ANY (ARRAY['pending'::text, 'sent'::text, 'cancelling'::text, 'done'::text])))
);

CREATE TABLE public.site_ai_requests (
    actor_kind text NOT NULL,
    actor_id text NOT NULL,
    operation text NOT NULL,
    request_id uuid NOT NULL,
    fingerprint bytea NOT NULL,
    target_id uuid NOT NULL,
    CONSTRAINT site_ai_requests_actor_kind_check CHECK ((actor_kind = ANY (ARRAY['user'::text, 'bootstrap'::text]))),
    CONSTRAINT site_ai_requests_operation_check CHECK ((operation = ANY (ARRAY['create_agent'::text, 'reissue_access'::text])))
);

CREATE TABLE public.site_ai_run_bindings (
    run_id uuid NOT NULL,
    workspace_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    secret_version integer,
    token_id uuid,
    CONSTRAINT site_ai_run_bindings_check CHECK (((secret_version IS NOT NULL) <> (token_id IS NOT NULL))),
    CONSTRAINT site_ai_run_bindings_secret_version_check CHECK ((secret_version > 0))
);

CREATE TABLE public.site_management_audit (
    id bigint NOT NULL,
    actor_kind text NOT NULL,
    actor_id text NOT NULL,
    action text NOT NULL,
    target_type text NOT NULL,
    target_id text NOT NULL,
    workspace_id uuid,
    outcome text NOT NULL,
    code text,
    request_id uuid,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    team_supervisor_id uuid,
    team_worker_id uuid,
    team_run_id uuid,
    team_attempt_id uuid,
    team_assignment_version integer,
    CONSTRAINT site_management_audit_actor_kind_check CHECK ((actor_kind = ANY (ARRAY['user'::text, 'bootstrap'::text, 'manager'::text, 'agent_token'::text, 'system'::text, 'supervisor'::text, 'node'::text, 'worker'::text]))),
    CONSTRAINT site_management_audit_outcome_check CHECK ((outcome = ANY (ARRAY['succeeded'::text, 'accepted'::text, 'denied'::text, 'failed'::text]))),
    CONSTRAINT site_management_audit_team_assignment_version_check CHECK ((team_assignment_version > 0))
);

ALTER TABLE public.site_management_audit ALTER COLUMN id ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME public.site_management_audit_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);

CREATE TABLE public.team_requests (
    actor_kind text NOT NULL,
    actor_id text NOT NULL,
    workspace_scope text NOT NULL,
    operation text NOT NULL,
    request_id uuid NOT NULL,
    fingerprint bytea NOT NULL,
    target_id text NOT NULL
);

CREATE TABLE public.team_supervisor_probes (
    id uuid NOT NULL,
    supervisor_id uuid NOT NULL,
    workspace_id uuid NOT NULL,
    registration_id uuid NOT NULL,
    config_version integer NOT NULL,
    node_id text,
    node_epoch uuid,
    worker_revision text,
    secret_version integer,
    runtime jsonb,
    state text NOT NULL,
    reason text,
    deadline_at timestamp with time zone NOT NULL,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    verified_at timestamp with time zone,
    reclaimed boolean NOT NULL,
    key_resolved boolean DEFAULT false NOT NULL,
    result_status text,
    result_code text,
    CONSTRAINT team_supervisor_probes_check CHECK (((node_id IS NOT NULL) OR reclaimed)),
    CONSTRAINT team_supervisor_probes_check1 CHECK ((((node_id IS NULL) = (node_epoch IS NULL)) AND ((node_id IS NULL) = (worker_revision IS NULL)) AND ((node_id IS NULL) = (secret_version IS NULL)) AND ((node_id IS NULL) = (runtime IS NULL)))),
    CONSTRAINT team_supervisor_probes_check2 CHECK (((state = 'passed'::text) = (verified_at IS NOT NULL))),
    CONSTRAINT team_supervisor_probes_config_version_check CHECK ((config_version > 0)),
    CONSTRAINT team_supervisor_probes_state_check CHECK ((state = ANY (ARRAY['pending'::text, 'running'::text, 'passed'::text, 'failed'::text, 'cancelled'::text, 'timed_out'::text])))
);

CREATE TABLE public.team_supervisor_registrations (
    supervisor_id uuid NOT NULL,
    workspace_id uuid NOT NULL,
    connection_id uuid NOT NULL,
    capabilities jsonb NOT NULL,
    last_seen_at timestamp with time zone NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    free_starts integer,
    free_tasks integer,
    credential_id uuid NOT NULL,
    heartbeat_sequence integer DEFAULT 0 NOT NULL,
    heartbeat_receipt jsonb,
    CONSTRAINT team_supervisor_registrations_check CHECK (((heartbeat_sequence = 0) = (heartbeat_receipt IS NULL))),
    CONSTRAINT team_supervisor_registrations_free_starts_check CHECK ((free_starts >= 0)),
    CONSTRAINT team_supervisor_registrations_free_tasks_check CHECK ((free_tasks >= 0)),
    CONSTRAINT team_supervisor_registrations_heartbeat_sequence_check CHECK ((heartbeat_sequence >= 0))
);

CREATE TABLE public.team_supervisor_workspaces (
    supervisor_id uuid NOT NULL,
    workspace_id uuid NOT NULL,
    credential_id uuid,
    credential_hash bytea,
    granted boolean DEFAULT true NOT NULL,
    CONSTRAINT team_supervisor_workspaces_check CHECK (((credential_hash IS NULL) OR ((credential_id IS NOT NULL) AND granted)))
);

CREATE TABLE public.team_supervisors (
    id uuid NOT NULL,
    name text NOT NULL,
    model_source text NOT NULL,
    provider text,
    model text,
    config_version integer DEFAULT 1 NOT NULL,
    key_version integer DEFAULT 0 NOT NULL,
    key_nonce bytea,
    key_ciphertext bytea,
    enabled boolean DEFAULT true NOT NULL,
    revision integer DEFAULT 1 NOT NULL,
    operations text[] DEFAULT '{}'::text[] NOT NULL,
    max_workers integer DEFAULT 0 NOT NULL,
    max_launches integer DEFAULT 0 NOT NULL,
    engine text,
    profile_id text,
    probe_node_id text,
    CONSTRAINT team_supervisors_check CHECK (((key_nonce IS NULL) = (key_ciphertext IS NULL))),
    CONSTRAINT team_supervisors_check1 CHECK (((key_ciphertext IS NULL) OR ((model_source = 'managed'::text) AND (key_version > 0)))),
    CONSTRAINT team_supervisors_check2 CHECK (((max_launches >= 0) AND (max_launches <= max_workers))),
    CONSTRAINT team_supervisors_config_version_check CHECK ((config_version > 0)),
    CONSTRAINT team_supervisors_key_version_check CHECK ((key_version >= 0)),
    CONSTRAINT team_supervisors_max_workers_check CHECK (((max_workers >= 0) AND (max_workers <= 100))),
    CONSTRAINT team_supervisors_model_source_check CHECK ((model_source = ANY (ARRAY['managed'::text, 'self_managed'::text]))),
    CONSTRAINT team_supervisors_revision_check CHECK ((revision > 0))
);

CREATE TABLE public.team_worker_registrations (
    worker_id uuid NOT NULL,
    token_id uuid NOT NULL,
    registration_id uuid NOT NULL,
    capabilities jsonb NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    sequence integer DEFAULT 0 NOT NULL,
    reconciled boolean DEFAULT false NOT NULL,
    heartbeat_fingerprint bytea,
    heartbeat_receipt jsonb,
    cancel_attempt_id uuid,
    CONSTRAINT team_worker_registrations_check CHECK ((((sequence = 0) = (heartbeat_fingerprint IS NULL)) AND ((sequence = 0) = (heartbeat_receipt IS NULL)))),
    CONSTRAINT team_worker_registrations_sequence_check CHECK ((sequence >= 0))
);

CREATE TABLE public.team_workers (
    id uuid NOT NULL,
    workspace_id uuid NOT NULL,
    name text NOT NULL,
    supervisor_id uuid,
    assignment_version integer DEFAULT 1 NOT NULL,
    accepting boolean DEFAULT true NOT NULL,
    token_id uuid,
    node_id text,
    launch_id uuid,
    created_by_supervisor_id uuid,
    launch_engine text,
    launch_deadline timestamp with time zone,
    launch_sent boolean DEFAULT false NOT NULL,
    launch_epoch uuid,
    launch_registration_id uuid,
    launch_sequence integer,
    process_state text,
    process_reason text,
    process_reclaimed boolean DEFAULT false NOT NULL,
    last_activity_at timestamp with time zone,
    stop_request_id uuid,
    stop_supervisor_id uuid,
    stop_assignment_version integer,
    CONSTRAINT team_workers_assignment_version_check CHECK ((assignment_version > 0)),
    CONSTRAINT team_workers_check CHECK ((((node_id IS NULL) = (launch_id IS NULL)) AND ((node_id IS NULL) = (process_state IS NULL)) AND ((node_id IS NULL) = (created_by_supervisor_id IS NULL)) AND ((node_id IS NULL) = (launch_engine IS NULL)) AND ((node_id IS NULL) = (launch_deadline IS NULL)) AND ((node_id IS NULL) OR (token_id IS NULL)))),
    CONSTRAINT team_workers_process_state_check CHECK ((process_state = ANY (ARRAY['starting'::text, 'ready'::text, 'stopping'::text, 'failed'::text, 'stopped'::text]))),
    CONSTRAINT team_workers_stop_assignment_version_check CHECK ((stop_assignment_version > 0))
);

CREATE TABLE public.test_version_notes (
    version_id uuid NOT NULL,
    description_override text,
    background_summary_override text,
    CONSTRAINT test_version_notes_check CHECK (((description_override IS NOT NULL) OR (background_summary_override IS NOT NULL)))
);

CREATE TABLE public.test_versions (
    id uuid NOT NULL,
    test_id uuid NOT NULL,
    version integer NOT NULL,
    script text NOT NULL,
    timeout_ms integer NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    source_revision integer DEFAULT 1 NOT NULL,
    validation_run_id uuid,
    script_hash text,
    workspace_settings jsonb NOT NULL,
    description text,
    background_summary text,
    summary_run_id uuid,
    editing_session_id uuid,
    workspace_context jsonb,
    script_origin text DEFAULT 'legacy'::text NOT NULL,
    module jsonb,
    stages jsonb DEFAULT '[]'::jsonb NOT NULL,
    context_revision bigint DEFAULT 0 NOT NULL,
    published_name text,
    bundle_hash text,
    summary_batch_hash text,
    suggested_tags jsonb DEFAULT '[]'::jsonb NOT NULL,
    custom_report jsonb,
    custom_report_preview_id uuid,
    CONSTRAINT test_versions_check CHECK (((custom_report_preview_id IS NULL) OR (custom_report IS NOT NULL))),
    CONSTRAINT test_versions_custom_report_check CHECK (((custom_report IS NULL) OR (((jsonb_typeof(custom_report) = 'object'::text) AND ((custom_report -> 'schemaVersion'::text) = '1'::jsonb) AND (jsonb_typeof((custom_report -> 'items'::text)) = 'array'::text)) IS TRUE))),
    CONSTRAINT test_versions_script_origin_check CHECK ((script_origin = ANY (ARRAY['ai'::text, 'manual'::text, 'legacy'::text]))),
    CONSTRAINT test_versions_source_revision_check CHECK ((source_revision > 0)),
    CONSTRAINT test_versions_stages_check CHECK ((jsonb_typeof(stages) = 'array'::text)),
    CONSTRAINT test_versions_suggested_tags_check CHECK ((jsonb_typeof(suggested_tags) = 'array'::text)),
    CONSTRAINT test_versions_timeout_ms_check CHECK ((timeout_ms > 0)),
    CONSTRAINT test_versions_version_check CHECK ((version > 0))
);

CREATE TABLE public.tests (
    id uuid NOT NULL,
    workspace_id uuid NOT NULL,
    name text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    published_version_id uuid,
    kind text DEFAULT 'test'::text NOT NULL,
    slug text,
    deleted_at timestamp with time zone,
    metadata_revision integer DEFAULT 1 NOT NULL,
    tags jsonb,
    archived_at timestamp with time zone,
    CONSTRAINT archived_tests_are_hidden CHECK (((archived_at IS NULL) OR (deleted_at IS NOT NULL))),
    CONSTRAINT module_slug CHECK ((((kind = 'module'::text) AND (slug IS NOT NULL) AND (slug ~ '^[a-z][a-z0-9-]{0,63}$'::text)) OR ((kind <> 'module'::text) AND (slug IS NULL)))),
    CONSTRAINT tests_kind_check CHECK ((kind = ANY (ARRAY['test'::text, 'module'::text, 'usecase'::text]))),
    CONSTRAINT tests_tags_check CHECK ((jsonb_typeof(tags) = 'array'::text))
);

CREATE TABLE public.version_dependencies (
    version_id uuid NOT NULL,
    module_version_id uuid NOT NULL,
    CONSTRAINT version_dependencies_check CHECK ((version_id <> module_version_id))
);

CREATE TABLE public.workspace_gateway_configs (
    workspace_id uuid NOT NULL,
    corgi_workspace_id text NOT NULL,
    corgi_project_id text NOT NULL,
    key_version integer DEFAULT 1 NOT NULL,
    key_nonce bytea NOT NULL,
    key_ciphertext bytea NOT NULL,
    key_expires_at timestamp with time zone,
    author_target_type text,
    author_target_id text,
    external_target_type text,
    external_target_id text,
    browser_target_type text,
    browser_target_id text,
    last_health_error_code text,
    last_health_checked_at timestamp with time zone,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT workspace_gateway_configs_check CHECK ((((author_target_type IS NULL) = (author_target_id IS NULL)) AND ((author_target_type IS NULL) OR ((author_target_type = ANY (ARRAY['agent'::text, 'group'::text])) AND (author_target_id <> ''::text))))),
    CONSTRAINT workspace_gateway_configs_check1 CHECK ((((external_target_type IS NULL) = (external_target_id IS NULL)) AND ((external_target_type IS NULL) OR ((external_target_type = ANY (ARRAY['agent'::text, 'group'::text])) AND (external_target_id <> ''::text))))),
    CONSTRAINT workspace_gateway_configs_check2 CHECK ((((browser_target_type IS NULL) = (browser_target_id IS NULL)) AND ((browser_target_type IS NULL) OR ((browser_target_type = ANY (ARRAY['agent'::text, 'group'::text])) AND (browser_target_id <> ''::text))))),
    CONSTRAINT workspace_gateway_configs_corgi_project_id_check CHECK ((corgi_project_id ~ '^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,127}$'::text)),
    CONSTRAINT workspace_gateway_configs_corgi_workspace_id_check CHECK ((corgi_workspace_id ~ '^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,127}$'::text)),
    CONSTRAINT workspace_gateway_configs_key_version_check CHECK ((key_version > 0))
);

CREATE TABLE public.workspace_memberships (
    workspace_id uuid NOT NULL,
    user_id text NOT NULL,
    role text NOT NULL,
    CONSTRAINT workspace_memberships_role_check CHECK ((role = ANY (ARRAY['workspace_admin'::text, 'qa'::text])))
);

CREATE TABLE public.workspace_proposals (
    id uuid NOT NULL,
    workspace_id uuid NOT NULL,
    conversation_id uuid NOT NULL,
    source_run_id uuid NOT NULL,
    base_revision integer NOT NULL,
    context_revision bigint NOT NULL,
    status text NOT NULL,
    content jsonb NOT NULL,
    scope_hash text NOT NULL,
    scope_confirmed boolean DEFAULT false NOT NULL,
    invalidation_reason text,
    applied_revision integer,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    login_state jsonb DEFAULT '{}'::jsonb NOT NULL,
    CONSTRAINT workspace_proposals_status_check CHECK ((status = ANY (ARRAY['pending'::text, 'applied'::text, 'cancelled'::text, 'stale'::text, 'superseded'::text])))
);

CREATE TABLE public.workspace_roles (
    id uuid NOT NULL,
    workspace_id uuid NOT NULL,
    secret_ref uuid,
    secret_version integer,
    configured boolean DEFAULT false NOT NULL,
    CONSTRAINT workspace_roles_check CHECK (((secret_ref IS NULL) = (secret_version IS NULL)))
);

CREATE TABLE public.workspace_secrets (
    workspace_id uuid NOT NULL,
    role_id uuid NOT NULL,
    secret_ref uuid NOT NULL,
    secret_version integer NOT NULL,
    nonce bytea NOT NULL,
    ciphertext bytea NOT NULL,
    revoked_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT workspace_secrets_secret_version_check CHECK ((secret_version > 0))
);

CREATE TABLE public.workspaces (
    id uuid NOT NULL,
    name text NOT NULL,
    settings jsonb DEFAULT '{"sites": [], "revision": 1, "timeoutMs": 60000, "defaultTestUrl": ""}'::jsonb NOT NULL,
    lifecycle text DEFAULT 'needs_confirmation'::text NOT NULL,
    canonical_config jsonb,
    authorization_revision bigint DEFAULT 0 NOT NULL,
    scope_status text DEFAULT 'unconfirmed'::text NOT NULL,
    current_proposal_id uuid,
    author_engine text DEFAULT 'builtin'::text NOT NULL,
    agent_runtime jsonb DEFAULT '{"profileId": "builtin", "skillProfiles": {}}'::jsonb NOT NULL,
    management_name text,
    management_revision integer DEFAULT 1 NOT NULL,
    archive_status text DEFAULT 'active'::text NOT NULL,
    archive_mode text,
    archive_started_at timestamp with time zone,
    archived_at timestamp with time zone,
    agent_routing_revision integer DEFAULT 1 NOT NULL,
    login_state jsonb DEFAULT '{}'::jsonb NOT NULL,
    team_routing_revision integer DEFAULT 1 NOT NULL,
    team_run_kinds text[] DEFAULT '{}'::text[] NOT NULL,
    gateway_mode text DEFAULT 'legacy'::text NOT NULL,
    CONSTRAINT workspace_archive_fields CHECK ((((archive_status = 'active'::text) AND (archive_mode IS NULL) AND (archive_started_at IS NULL) AND (archived_at IS NULL)) OR ((archive_status = 'archiving'::text) AND (archive_mode IS NOT NULL) AND (archive_started_at IS NOT NULL) AND (archived_at IS NULL)) OR ((archive_status = 'archived'::text) AND (archive_mode IS NOT NULL) AND (archive_started_at IS NOT NULL) AND (archived_at IS NOT NULL)))),
    CONSTRAINT workspaces_agent_routing_revision_check CHECK ((agent_routing_revision > 0)),
    CONSTRAINT workspaces_archive_mode_check CHECK ((archive_mode = ANY (ARRAY['drain'::text, 'cancel'::text]))),
    CONSTRAINT workspaces_archive_status_check CHECK ((archive_status = ANY (ARRAY['active'::text, 'archiving'::text, 'archived'::text]))),
    CONSTRAINT workspaces_author_engine_check CHECK ((author_engine = ANY (ARRAY['builtin'::text, 'external'::text]))),
    CONSTRAINT workspaces_gateway_mode_check CHECK ((gateway_mode = ANY (ARRAY['legacy'::text, 'gateway'::text, 'draining'::text]))),
    CONSTRAINT workspaces_lifecycle_check CHECK ((lifecycle = ANY (ARRAY['draft'::text, 'needs_confirmation'::text, 'active'::text]))),
    CONSTRAINT workspaces_management_revision_check CHECK ((management_revision > 0)),
    CONSTRAINT workspaces_scope_status_check CHECK ((scope_status = ANY (ARRAY['unconfirmed'::text, 'confirmed'::text, 'revoking'::text]))),
    CONSTRAINT workspaces_team_routing_revision_check CHECK ((team_routing_revision > 0)),
    CONSTRAINT workspaces_team_run_kinds_check CHECK ((team_run_kinds <@ ARRAY['run'::text, 'validation'::text, 'author'::text]))
);

ALTER TABLE ONLY public.plan_candidates ALTER COLUMN sequence SET DEFAULT nextval('public.plan_candidates_sequence_seq'::regclass);

ALTER TABLE ONLY public.agent_browser_calls
    ADD CONSTRAINT agent_browser_calls_pkey PRIMARY KEY (session_id, call_id);

ALTER TABLE ONLY public.agent_browser_leases
    ADD CONSTRAINT agent_browser_leases_lease_id_key UNIQUE (lease_id);

ALTER TABLE ONLY public.agent_browser_leases
    ADD CONSTRAINT agent_browser_leases_pkey PRIMARY KEY (session_id);

ALTER TABLE ONLY public.agent_browser_leases
    ADD CONSTRAINT agent_browser_leases_token_id_request_id_key UNIQUE (token_id, request_id);

ALTER TABLE ONLY public.agent_draft_sources
    ADD CONSTRAINT agent_draft_sources_pkey PRIMARY KEY (test_id);

ALTER TABLE ONLY public.agent_interactive_operations
    ADD CONSTRAINT agent_interactive_operations_pkey PRIMARY KEY (token_id, tool_name, request_id);

ALTER TABLE ONLY public.agent_tokens
    ADD CONSTRAINT agent_tokens_id_workspace_id_key UNIQUE (id, workspace_id);

ALTER TABLE ONLY public.agent_tokens
    ADD CONSTRAINT agent_tokens_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.agent_tokens
    ADD CONSTRAINT agent_tokens_successor_id_key UNIQUE (successor_id);

ALTER TABLE ONLY public.agent_tokens
    ADD CONSTRAINT agent_tokens_token_hash_key UNIQUE (token_hash);

ALTER TABLE ONLY public.agent_tool_audit
    ADD CONSTRAINT agent_tool_audit_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.artifacts
    ADD CONSTRAINT artifacts_pkey PRIMARY KEY (run_id, name);

ALTER TABLE ONLY public.author_chain_budgets
    ADD CONSTRAINT author_chain_budgets_pkey PRIMARY KEY (run_id);

ALTER TABLE ONLY public.author_chain_budgets
    ADD CONSTRAINT author_chain_budgets_root_run_id_ordinal_key UNIQUE (root_run_id, ordinal);

ALTER TABLE ONLY public.author_continuations
    ADD CONSTRAINT author_continuations_pkey PRIMARY KEY (source_run_id);

ALTER TABLE ONLY public.author_continuations
    ADD CONSTRAINT author_continuations_run_id_key UNIQUE (run_id);

ALTER TABLE ONLY public.conversations
    ADD CONSTRAINT conversations_editing_session_id_key UNIQUE (editing_session_id);

ALTER TABLE ONLY public.conversations
    ADD CONSTRAINT conversations_id_test_unique UNIQUE (id, test_id);

ALTER TABLE ONLY public.conversations
    ADD CONSTRAINT conversations_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.custom_report_adoptions
    ADD CONSTRAINT custom_report_adoptions_pkey PRIMARY KEY (editing_session_id, actor_id, request_id);

ALTER TABLE ONLY public.custom_report_previews
    ADD CONSTRAINT custom_report_previews_editing_session_id_request_id_key UNIQUE (editing_session_id, request_id);

ALTER TABLE ONLY public.custom_report_previews
    ADD CONSTRAINT custom_report_previews_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.custom_report_sessions
    ADD CONSTRAINT custom_report_sessions_pkey PRIMARY KEY (editing_session_id);

ALTER TABLE ONLY public.deployment_retests
    ADD CONSTRAINT deployment_retests_pkey PRIMARY KEY (run_id);

ALTER TABLE ONLY public.deployment_retests
    ADD CONSTRAINT deployment_retests_project_slug_environment_deployment_id_t_key UNIQUE (project_slug, environment, deployment_id, test_id, version_id);

ALTER TABLE ONLY public.draft_revisions
    ADD CONSTRAINT draft_revisions_pkey PRIMARY KEY (test_id, revision);

ALTER TABLE ONLY public.drafts
    ADD CONSTRAINT drafts_pkey PRIMARY KEY (test_id);

ALTER TABLE ONLY public.editing_sessions
    ADD CONSTRAINT editing_sessions_conversation_id_key UNIQUE (conversation_id);

ALTER TABLE ONLY public.editing_sessions
    ADD CONSTRAINT editing_sessions_id_test_id_key UNIQUE (id, test_id);

ALTER TABLE ONLY public.editing_sessions
    ADD CONSTRAINT editing_sessions_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.external_author_claims
    ADD CONSTRAINT external_author_claims_attempt_id_key UNIQUE (attempt_id);

ALTER TABLE ONLY public.external_author_claims
    ADD CONSTRAINT external_author_claims_lease_id_key UNIQUE (lease_id);

ALTER TABLE ONLY public.external_author_claims
    ADD CONSTRAINT external_author_claims_pkey PRIMARY KEY (run_id);

ALTER TABLE ONLY public.external_author_claims
    ADD CONSTRAINT external_author_claims_token_id_request_id_key UNIQUE (token_id, request_id);

ALTER TABLE ONLY public.external_author_tool_calls
    ADD CONSTRAINT external_author_tool_calls_pkey PRIMARY KEY (run_id, call_id);

ALTER TABLE ONLY public.gateway_author_dispatches
    ADD CONSTRAINT gateway_author_dispatches_gateway_attempt_id_key UNIQUE (gateway_attempt_id);

ALTER TABLE ONLY public.gateway_author_dispatches
    ADD CONSTRAINT gateway_author_dispatches_pkey PRIMARY KEY (run_id);

ALTER TABLE ONLY public.gateway_author_dispatches
    ADD CONSTRAINT gateway_author_dispatches_task_id_key UNIQUE (task_id);

ALTER TABLE ONLY public.gateway_browser_reservations
    ADD CONSTRAINT gateway_browser_reservations_lease_id_key UNIQUE (lease_id);

ALTER TABLE ONLY public.gateway_browser_reservations
    ADD CONSTRAINT gateway_browser_reservations_pkey PRIMARY KEY (session_id);

ALTER TABLE ONLY public.gateway_external_candidates
    ADD CONSTRAINT gateway_external_candidates_pkey PRIMARY KEY (run_id);

ALTER TABLE ONLY public.gateway_external_requests
    ADD CONSTRAINT gateway_external_requests_pkey PRIMARY KEY (run_id);

ALTER TABLE ONLY public.gateway_external_requests
    ADD CONSTRAINT gateway_external_requests_token_id_claim_receipt_request_id_key UNIQUE (token_id, claim_receipt_request_id);

ALTER TABLE ONLY public.gateway_external_requests
    ADD CONSTRAINT gateway_external_requests_token_id_request_id_key UNIQUE (token_id, request_id);

ALTER TABLE ONLY public.gateway_tool_calls
    ADD CONSTRAINT gateway_tool_calls_pkey PRIMARY KEY (run_id, call_id);

ALTER TABLE ONLY public.harness_history_calls
    ADD CONSTRAINT harness_history_calls_pkey PRIMARY KEY (run_id, attempt_id, call_id);

ALTER TABLE ONLY public.inspection_report_links
    ADD CONSTRAINT inspection_report_links_pkey PRIMARY KEY (run_id);

ALTER TABLE ONLY public.inspection_runs
    ADD CONSTRAINT inspection_runs_pkey PRIMARY KEY (run_id);

ALTER TABLE ONLY public.inspection_runs
    ADD CONSTRAINT inspection_runs_terminal_seq_key UNIQUE (terminal_seq);

ALTER TABLE ONLY public.inspection_runs
    ADD CONSTRAINT inspection_runs_workspace_id_environment_request_id_key UNIQUE (workspace_id, environment, request_id);

ALTER TABLE ONLY public.inspection_terminal_sequence
    ADD CONSTRAINT inspection_terminal_sequence_pkey PRIMARY KEY (singleton);

ALTER TABLE ONLY public.managers
    ADD CONSTRAINT managers_access_token_hash_key UNIQUE (access_token_hash);

ALTER TABLE ONLY public.managers
    ADD CONSTRAINT managers_access_token_id_key UNIQUE (access_token_id);

ALTER TABLE ONLY public.managers
    ADD CONSTRAINT managers_id_key UNIQUE (id);

ALTER TABLE ONLY public.managers
    ADD CONSTRAINT managers_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.messages
    ADD CONSTRAINT messages_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.messages
    ADD CONSTRAINT messages_run_id_role_key UNIQUE (run_id, role);

ALTER TABLE ONLY public.messages
    ADD CONSTRAINT messages_sequence_key UNIQUE (sequence);

ALTER TABLE ONLY public.module_validation_requests
    ADD CONSTRAINT module_validation_requests_pkey PRIMARY KEY (source_run_id);

ALTER TABLE ONLY public.module_version_candidates
    ADD CONSTRAINT module_version_candidates_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.module_version_candidates
    ADD CONSTRAINT module_version_candidates_test_id_editing_session_id_revisi_key UNIQUE (test_id, editing_session_id, revision, bundle_hash);

ALTER TABLE ONLY public.new_test_reviews
    ADD CONSTRAINT new_test_reviews_id_key UNIQUE (id);

ALTER TABLE ONLY public.new_test_reviews
    ADD CONSTRAINT new_test_reviews_pkey PRIMARY KEY (editing_session_id);

ALTER TABLE ONLY public.plan_candidates
    ADD CONSTRAINT plan_candidates_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.plan_candidates
    ADD CONSTRAINT plan_candidates_sequence_key UNIQUE (sequence);

ALTER TABLE ONLY public.plan_module_candidates
    ADD CONSTRAINT plan_module_candidates_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.plan_module_candidates
    ADD CONSTRAINT plan_module_candidates_plan_id_stage_id_revision_key UNIQUE (plan_id, stage_id, revision);

ALTER TABLE ONLY public.plan_module_candidates
    ADD CONSTRAINT plan_module_candidates_source_run_id_key UNIQUE (source_run_id);

ALTER TABLE ONLY public.plan_operations
    ADD CONSTRAINT plan_operations_pkey PRIMARY KEY (plan_id, operation, request_revision);

ALTER TABLE ONLY public.plan_publications
    ADD CONSTRAINT plan_publications_pkey PRIMARY KEY (plan_id);

ALTER TABLE ONLY public.plan_stage_author_bindings
    ADD CONSTRAINT plan_stage_author_bindings_pkey PRIMARY KEY (run_id);

ALTER TABLE ONLY public.plan_stage_continuations
    ADD CONSTRAINT plan_stage_continuations_pkey PRIMARY KEY (source_run_id);

ALTER TABLE ONLY public.plan_stage_continuations
    ADD CONSTRAINT plan_stage_continuations_plan_id_request_plan_revision_key UNIQUE (plan_id, request_plan_revision);

ALTER TABLE ONLY public.plan_stage_continuations
    ADD CONSTRAINT plan_stage_continuations_run_id_key UNIQUE (run_id);

ALTER TABLE ONLY public.plan_stage_retries
    ADD CONSTRAINT plan_stage_retries_new_author_run_id_key UNIQUE (new_author_run_id);

ALTER TABLE ONLY public.plan_stage_retries
    ADD CONSTRAINT plan_stage_retries_pkey PRIMARY KEY (plan_id, request_plan_revision);

ALTER TABLE ONLY public.plan_stage_split_runs
    ADD CONSTRAINT plan_stage_split_runs_pkey PRIMARY KEY (plan_id, stage_id);

ALTER TABLE ONLY public.plan_stage_split_runs
    ADD CONSTRAINT plan_stage_split_runs_run_id_key UNIQUE (run_id);

ALTER TABLE ONLY public.plan_stage_splits
    ADD CONSTRAINT plan_stage_splits_pkey PRIMARY KEY (plan_id, source_stage_id);

ALTER TABLE ONLY public.plan_stage_splits
    ADD CONSTRAINT plan_stage_splits_plan_id_request_revision_key UNIQUE (plan_id, request_revision);

ALTER TABLE ONLY public.plan_summaries
    ADD CONSTRAINT plan_summaries_pkey PRIMARY KEY (run_id);

ALTER TABLE ONLY public.plans
    ADD CONSTRAINT plans_editing_session_id_key UNIQUE (editing_session_id);

ALTER TABLE ONLY public.plans
    ADD CONSTRAINT plans_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.platform_tool_calls
    ADD CONSTRAINT platform_tool_calls_pkey PRIMARY KEY (run_id, attempt_id, call_id);

ALTER TABLE ONLY public.platform_users
    ADD CONSTRAINT platform_users_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.run_events
    ADD CONSTRAINT run_events_pkey PRIMARY KEY (run_id, event_id);

ALTER TABLE ONLY public.runs
    ADD CONSTRAINT runs_attempt_id_key UNIQUE (attempt_id);

ALTER TABLE ONLY public.runs
    ADD CONSTRAINT runs_id_test_unique UNIQUE (id, test_id);

ALTER TABLE ONLY public.runs
    ADD CONSTRAINT runs_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.runs
    ADD CONSTRAINT runs_queue_seq_key UNIQUE (queue_seq);

ALTER TABLE ONLY public.site_ai_agent_keys
    ADD CONSTRAINT site_ai_agent_keys_pkey PRIMARY KEY (agent_id, version);

ALTER TABLE ONLY public.site_ai_agent_routes
    ADD CONSTRAINT site_ai_agent_routes_pkey PRIMARY KEY (workspace_id, skill_id);

ALTER TABLE ONLY public.site_ai_agents
    ADD CONSTRAINT site_ai_agents_id_workspace_id_key UNIQUE (id, workspace_id);

ALTER TABLE ONLY public.site_ai_agents
    ADD CONSTRAINT site_ai_agents_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.site_ai_agents
    ADD CONSTRAINT site_ai_agents_token_id_key UNIQUE (token_id);

ALTER TABLE ONLY public.site_ai_mcp_registrations
    ADD CONSTRAINT site_ai_mcp_registrations_challenge_id_key UNIQUE (challenge_id);

ALTER TABLE ONLY public.site_ai_mcp_registrations
    ADD CONSTRAINT site_ai_mcp_registrations_id_key UNIQUE (id);

ALTER TABLE ONLY public.site_ai_mcp_registrations
    ADD CONSTRAINT site_ai_mcp_registrations_pkey PRIMARY KEY (token_id);

ALTER TABLE ONLY public.site_ai_provisions
    ADD CONSTRAINT site_ai_provisions_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.site_ai_requests
    ADD CONSTRAINT site_ai_requests_pkey PRIMARY KEY (actor_kind, actor_id, operation, request_id);

ALTER TABLE ONLY public.site_ai_run_bindings
    ADD CONSTRAINT site_ai_run_bindings_pkey PRIMARY KEY (run_id);

ALTER TABLE ONLY public.site_management_audit
    ADD CONSTRAINT site_management_audit_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.team_dispatches
    ADD CONSTRAINT team_dispatches_attempt_id_key UNIQUE (attempt_id);

ALTER TABLE ONLY public.team_dispatches
    ADD CONSTRAINT team_dispatches_lease_id_key UNIQUE (lease_id);

ALTER TABLE ONLY public.team_dispatches
    ADD CONSTRAINT team_dispatches_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.team_requests
    ADD CONSTRAINT team_requests_pkey PRIMARY KEY (actor_kind, actor_id, workspace_scope, operation, request_id);

ALTER TABLE ONLY public.team_supervisor_probes
    ADD CONSTRAINT team_supervisor_probes_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.team_supervisor_registrations
    ADD CONSTRAINT team_supervisor_registrations_connection_id_key UNIQUE (connection_id);

ALTER TABLE ONLY public.team_supervisor_registrations
    ADD CONSTRAINT team_supervisor_registrations_pkey PRIMARY KEY (workspace_id, supervisor_id);

ALTER TABLE ONLY public.team_supervisor_workspaces
    ADD CONSTRAINT team_supervisor_workspaces_credential_hash_key UNIQUE (credential_hash);

ALTER TABLE ONLY public.team_supervisor_workspaces
    ADD CONSTRAINT team_supervisor_workspaces_credential_id_key UNIQUE (credential_id);

ALTER TABLE ONLY public.team_supervisor_workspaces
    ADD CONSTRAINT team_supervisor_workspaces_pkey PRIMARY KEY (workspace_id, supervisor_id);

ALTER TABLE ONLY public.team_supervisors
    ADD CONSTRAINT team_supervisors_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.team_worker_registrations
    ADD CONSTRAINT team_worker_registrations_pkey PRIMARY KEY (worker_id);

ALTER TABLE ONLY public.team_worker_registrations
    ADD CONSTRAINT team_worker_registrations_registration_id_key UNIQUE (registration_id);

ALTER TABLE ONLY public.team_workers
    ADD CONSTRAINT team_workers_id_workspace_id_key UNIQUE (id, workspace_id);

ALTER TABLE ONLY public.team_workers
    ADD CONSTRAINT team_workers_launch_id_key UNIQUE (launch_id);

ALTER TABLE ONLY public.team_workers
    ADD CONSTRAINT team_workers_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.team_workers
    ADD CONSTRAINT team_workers_token_id_key UNIQUE (token_id);

ALTER TABLE ONLY public.test_version_notes
    ADD CONSTRAINT test_version_notes_pkey PRIMARY KEY (version_id);

ALTER TABLE ONLY public.test_versions
    ADD CONSTRAINT test_versions_id_test_id_key UNIQUE (id, test_id);

ALTER TABLE ONLY public.test_versions
    ADD CONSTRAINT test_versions_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.test_versions
    ADD CONSTRAINT test_versions_test_id_version_key UNIQUE (test_id, version);

ALTER TABLE ONLY public.tests
    ADD CONSTRAINT tests_id_workspace_unique UNIQUE (id, workspace_id);

ALTER TABLE ONLY public.tests
    ADD CONSTRAINT tests_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.version_dependencies
    ADD CONSTRAINT version_dependencies_pkey PRIMARY KEY (version_id, module_version_id);

ALTER TABLE ONLY public.workspace_gateway_configs
    ADD CONSTRAINT workspace_gateway_configs_pkey PRIMARY KEY (workspace_id);

ALTER TABLE ONLY public.workspace_memberships
    ADD CONSTRAINT workspace_memberships_pkey PRIMARY KEY (workspace_id, user_id);

ALTER TABLE ONLY public.tests
    ADD CONSTRAINT workspace_module_slug UNIQUE (workspace_id, slug);

ALTER TABLE ONLY public.workspace_proposals
    ADD CONSTRAINT workspace_proposals_id_workspace_id_key UNIQUE (id, workspace_id);

ALTER TABLE ONLY public.workspace_proposals
    ADD CONSTRAINT workspace_proposals_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.workspace_proposals
    ADD CONSTRAINT workspace_proposals_source_run_id_key UNIQUE (source_run_id);

ALTER TABLE ONLY public.workspace_roles
    ADD CONSTRAINT workspace_roles_id_workspace_id_key UNIQUE (id, workspace_id);

ALTER TABLE ONLY public.workspace_roles
    ADD CONSTRAINT workspace_roles_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.workspace_secrets
    ADD CONSTRAINT workspace_secrets_pkey PRIMARY KEY (secret_ref, secret_version);

ALTER TABLE ONLY public.workspaces
    ADD CONSTRAINT workspaces_pkey PRIMARY KEY (id);

CREATE UNIQUE INDEX agent_browser_calls_one_inflight ON public.agent_browser_calls USING btree (session_id) WHERE (state = 'sent'::text);

CREATE INDEX agent_browser_leases_manager_live ON public.agent_browser_leases USING btree (manager_id) WHERE (NOT reclaimed);

CREATE UNIQUE INDEX agent_browser_leases_one_live_token ON public.agent_browser_leases USING btree (token_id) WHERE (NOT reclaimed);

CREATE UNIQUE INDEX agent_browser_leases_one_per_author_run ON public.agent_browser_leases USING btree (author_run_id) WHERE (author_run_id IS NOT NULL);

CREATE INDEX agent_browser_leases_workspace_live_idx ON public.agent_browser_leases USING btree (workspace_id) WHERE (NOT reclaimed);

CREATE INDEX agent_tokens_workspace_idx ON public.agent_tokens USING btree (workspace_id, created_at DESC);

CREATE INDEX agent_tool_audit_workspace_idx ON public.agent_tool_audit USING btree (workspace_id, occurred_at DESC, id DESC);

CREATE UNIQUE INDEX conversations_workspace_setup_idx ON public.conversations USING btree (workspace_id) WHERE (owner_type = 'workspace'::text);

CREATE UNIQUE INDEX editing_sessions_open_idx ON public.editing_sessions USING btree (test_id) WHERE (status = ANY (ARRAY['active'::text, 'discarding'::text]));

CREATE UNIQUE INDEX external_author_claims_one_active_token ON public.external_author_claims USING btree (token_id) WHERE (state = 'active'::text);

CREATE INDEX external_author_claims_workspace_active_idx ON public.external_author_claims USING btree (workspace_id) WHERE (state = 'active'::text);

CREATE INDEX gateway_author_pending ON public.gateway_author_dispatches USING btree (workspace_id, run_id) WHERE (settled_at IS NULL);

CREATE INDEX gateway_browser_pending ON public.gateway_browser_reservations USING btree (session_id) WHERE (settled_at IS NULL);

CREATE INDEX inspection_terminal_feed ON public.inspection_runs USING btree (workspace_id, environment, project_slug, terminal_seq) WHERE (terminal_seq IS NOT NULL);

CREATE UNIQUE INDEX managers_legacy_node ON public.managers USING btree (legacy_node) WHERE legacy_node;

CREATE INDEX messages_conversation_idx ON public.messages USING btree (conversation_id, sequence);

CREATE INDEX module_validation_requests_pending_idx ON public.module_validation_requests USING btree (source_run_id) WHERE (NOT resolved);

CREATE INDEX module_validation_requests_validation_idx ON public.module_validation_requests USING btree (validation_run_id) WHERE (validation_run_id IS NOT NULL);

CREATE INDEX plans_running_idx ON public.plans USING btree (id) WHERE (status = 'running'::text);

CREATE INDEX runs_active_test_idx ON public.runs USING btree (test_id, queue_seq DESC) WHERE ((test_id IS NOT NULL) AND (status = ANY (ARRAY['queued'::text, 'dispatched'::text, 'running'::text, 'collecting'::text, 'cancelling'::text])));

CREATE INDEX runs_activity_author_result_idx ON public.runs USING btree (test_id, COALESCE(finished_at, created_at) DESC, queue_seq DESC) WHERE ((kind = 'author'::text) AND (status = ANY (ARRAY['succeeded'::text, 'failed'::text, 'cancelled'::text, 'timed_out'::text, 'interrupted'::text])));

CREATE INDEX runs_activity_change_idx ON public.runs USING btree (workspace_id, activity_xid, queue_seq) WHERE (activity_xid IS NOT NULL);

CREATE INDEX runs_activity_completion_idx ON public.runs USING btree (workspace_id, activity_completion_xid, queue_seq) WHERE (activity_completion_xid IS NOT NULL);

CREATE INDEX runs_activity_result_idx ON public.runs USING btree (test_id, COALESCE(finished_at, created_at) DESC, queue_seq DESC) WHERE (status = ANY (ARRAY['succeeded'::text, 'failed'::text, 'cancelled'::text, 'timed_out'::text, 'interrupted'::text]));

CREATE INDEX runs_editing_session_history_idx ON public.runs USING btree (test_id, editing_session_id, queue_seq DESC) WHERE (kind = ANY (ARRAY['author'::text, 'validation'::text]));

CREATE INDEX runs_editing_session_idx ON public.runs USING btree (editing_session_id);

CREATE INDEX runs_fifo_idx ON public.runs USING btree (queue_seq) WHERE (status = 'queued'::text);

CREATE INDEX runs_formal_test_history_idx ON public.runs USING btree (test_id, queue_seq DESC) WHERE (kind = 'run'::text);

CREATE INDEX runs_formal_workspace_history_idx ON public.runs USING btree (workspace_id, created_at DESC, queue_seq DESC) WHERE (kind = 'run'::text);

CREATE UNIQUE INDEX runs_login_request_unique ON public.runs USING btree (workspace_id, scope_proposal_id, login_request_id) WHERE (login_request_id IS NOT NULL);

CREATE INDEX runs_manager_slots_idx ON public.runs USING btree (manager_id) WHERE (NOT slot_released);

CREATE UNIQUE INDEX runs_one_active_author_idx ON public.runs USING btree (test_id) WHERE ((kind = 'author'::text) AND (status = ANY (ARRAY['queued'::text, 'dispatched'::text, 'running'::text, 'collecting'::text, 'cancelling'::text])));

CREATE INDEX runs_test_idx ON public.runs USING btree (test_id, queue_seq DESC);

CREATE UNIQUE INDEX runs_workspace_author_active_idx ON public.runs USING btree (workspace_id) WHERE ((test_id IS NULL) AND (kind = 'author'::text) AND (status = ANY (ARRAY['queued'::text, 'dispatched'::text, 'running'::text, 'collecting'::text, 'cancelling'::text])));

CREATE INDEX runs_workspace_unfinished_idx ON public.runs USING btree (workspace_id) WHERE ((status = ANY (ARRAY['queued'::text, 'dispatched'::text, 'running'::text, 'collecting'::text, 'cancelling'::text])) OR (NOT slot_released));

CREATE INDEX site_ai_agents_workspace_id ON public.site_ai_agents USING btree (workspace_id, id);

CREATE UNIQUE INDEX site_ai_one_active_key ON public.site_ai_agent_keys USING btree (agent_id) WHERE (revoked_at IS NULL);

CREATE INDEX site_ai_provisions_manager_active ON public.site_ai_provisions USING btree (manager_id) WHERE (NOT reclaimed);

CREATE UNIQUE INDEX site_ai_provisions_one_per_agent ON public.site_ai_provisions USING btree (agent_id) WHERE (NOT reclaimed);

CREATE INDEX site_ai_provisions_workspace_active ON public.site_ai_provisions USING btree (workspace_id) WHERE (NOT reclaimed);

CREATE INDEX site_ai_run_bindings_by_agent ON public.site_ai_run_bindings USING btree (agent_id, secret_version);

CREATE INDEX site_ai_run_bindings_by_token ON public.site_ai_run_bindings USING btree (token_id) WHERE (token_id IS NOT NULL);

CREATE INDEX team_dispatch_history ON public.team_dispatches USING btree (run_id, created_at DESC);

CREATE INDEX team_node_worker_slots ON public.team_workers USING btree (node_id) WHERE ((node_id IS NOT NULL) AND (NOT process_reclaimed));

CREATE UNIQUE INDEX team_one_live_dispatch_per_run ON public.team_dispatches USING btree (run_id) WHERE (state = ANY (ARRAY['offered'::text, 'active'::text]));

CREATE UNIQUE INDEX team_one_live_dispatch_per_worker ON public.team_dispatches USING btree (worker_id) WHERE (state = ANY (ARRAY['offered'::text, 'active'::text]));

CREATE UNIQUE INDEX team_one_live_probe ON public.team_supervisor_probes USING btree (workspace_id, supervisor_id, registration_id, config_version) WHERE (state = ANY (ARRAY['pending'::text, 'running'::text]));

CREATE INDEX team_runs_queue ON public.runs USING btree (workspace_id, id) WHERE ((team_mode IS NOT NULL) AND (status = 'queued'::text));

CREATE INDEX team_supervisor_probe_history ON public.team_supervisor_probes USING btree (workspace_id, supervisor_id, registration_id, config_version, created_at DESC, id DESC);

CREATE INDEX team_supervisor_probe_node_occupancy ON public.team_supervisor_probes USING btree (node_id) WHERE (NOT reclaimed);

CREATE INDEX team_supervisor_probe_workspace_occupancy ON public.team_supervisor_probes USING btree (workspace_id) WHERE (NOT reclaimed);

CREATE INDEX team_workers_workspace_supervisor ON public.team_workers USING btree (workspace_id, supervisor_id, id);

CREATE INDEX tests_active_workspace_idx ON public.tests USING btree (workspace_id, id) WHERE (deleted_at IS NULL);

CREATE INDEX tests_archived_workspace_idx ON public.tests USING btree (workspace_id, id) WHERE (archived_at IS NOT NULL);

CREATE UNIQUE INDEX versions_validation_once_idx ON public.test_versions USING btree (test_id, validation_run_id) WHERE (validation_run_id IS NOT NULL);

CREATE INDEX workspace_memberships_by_user ON public.workspace_memberships USING btree (user_id, workspace_id);

CREATE UNIQUE INDEX workspace_secrets_account_version ON public.workspace_secrets USING btree (workspace_id, role_id, secret_version);

CREATE TRIGGER immutable_author_chain_budgets BEFORE DELETE OR UPDATE ON public.author_chain_budgets FOR EACH ROW EXECUTE FUNCTION public.whippet_reject_snapshot_mutation();

CREATE TRIGGER immutable_author_continuations BEFORE DELETE OR UPDATE ON public.author_continuations FOR EACH ROW EXECUTE FUNCTION public.whippet_reject_snapshot_mutation();

CREATE TRIGGER immutable_author_partial BEFORE UPDATE ON public.runs FOR EACH ROW EXECUTE FUNCTION public.whippet_protect_author_partial();

CREATE TRIGGER immutable_custom_report_adoptions BEFORE DELETE OR UPDATE ON public.custom_report_adoptions FOR EACH ROW EXECUTE FUNCTION public.whippet_reject_snapshot_mutation();

CREATE TRIGGER immutable_custom_report_previews BEFORE DELETE OR UPDATE ON public.custom_report_previews FOR EACH ROW EXECUTE FUNCTION public.whippet_reject_snapshot_mutation();

CREATE TRIGGER immutable_dependencies BEFORE DELETE OR UPDATE ON public.version_dependencies FOR EACH ROW EXECUTE FUNCTION public.whippet_reject_snapshot_mutation();

CREATE TRIGGER immutable_login_verification_snapshot BEFORE UPDATE OF login_verification, login_request_id, login_requested_by, login_requested_bootstrap ON public.runs FOR EACH ROW EXECUTE FUNCTION public.whippet_protect_login_verification_snapshot();

CREATE TRIGGER immutable_module_version_candidates BEFORE DELETE OR UPDATE ON public.module_version_candidates FOR EACH ROW EXECUTE FUNCTION public.whippet_reject_snapshot_mutation();

CREATE TRIGGER immutable_plan_module_candidates BEFORE DELETE OR UPDATE ON public.plan_module_candidates FOR EACH ROW EXECUTE FUNCTION public.whippet_reject_snapshot_mutation();

CREATE TRIGGER immutable_plan_operations BEFORE DELETE OR UPDATE ON public.plan_operations FOR EACH ROW EXECUTE FUNCTION public.whippet_reject_snapshot_mutation();

CREATE TRIGGER immutable_plan_stage_author_bindings BEFORE DELETE OR UPDATE ON public.plan_stage_author_bindings FOR EACH ROW EXECUTE FUNCTION public.whippet_reject_snapshot_mutation();

CREATE TRIGGER immutable_plan_stage_continuations BEFORE DELETE OR UPDATE ON public.plan_stage_continuations FOR EACH ROW EXECUTE FUNCTION public.whippet_reject_snapshot_mutation();

CREATE TRIGGER immutable_plan_stage_retries BEFORE DELETE OR UPDATE ON public.plan_stage_retries FOR EACH ROW EXECUTE FUNCTION public.whippet_reject_snapshot_mutation();

CREATE TRIGGER immutable_plan_stage_split_runs BEFORE DELETE OR UPDATE ON public.plan_stage_split_runs FOR EACH ROW EXECUTE FUNCTION public.whippet_reject_snapshot_mutation();

CREATE TRIGGER immutable_plan_stage_splits BEFORE DELETE OR UPDATE ON public.plan_stage_splits FOR EACH ROW EXECUTE FUNCTION public.whippet_reject_snapshot_mutation();

CREATE TRIGGER immutable_revisions BEFORE DELETE OR UPDATE ON public.draft_revisions FOR EACH ROW EXECUTE FUNCTION public.whippet_reject_snapshot_mutation();

CREATE TRIGGER immutable_run_bundle BEFORE UPDATE ON public.runs FOR EACH ROW EXECUTE FUNCTION public.whippet_protect_run_bundle();

CREATE TRIGGER immutable_run_custom_report BEFORE UPDATE ON public.runs FOR EACH ROW WHEN ((old.custom_report IS DISTINCT FROM new.custom_report)) EXECUTE FUNCTION public.whippet_reject_snapshot_mutation();

CREATE TRIGGER immutable_run_snapshot BEFORE UPDATE ON public.runs FOR EACH ROW EXECUTE FUNCTION public.whippet_protect_run_snapshot();

CREATE TRIGGER immutable_site_ai_run_binding BEFORE DELETE OR UPDATE ON public.site_ai_run_bindings FOR EACH ROW EXECUTE FUNCTION public.whippet_reject_snapshot_mutation();

CREATE TRIGGER immutable_test_kind BEFORE UPDATE ON public.tests FOR EACH ROW EXECUTE FUNCTION public.whippet_protect_test_kind();

CREATE TRIGGER immutable_versions BEFORE DELETE OR UPDATE ON public.test_versions FOR EACH ROW EXECUTE FUNCTION public.whippet_reject_snapshot_mutation();

CREATE TRIGGER inspections_terminal AFTER UPDATE OF status ON public.runs FOR EACH ROW WHEN (((old.status <> ALL (ARRAY['succeeded'::text, 'failed'::text, 'cancelled'::text, 'timed_out'::text, 'interrupted'::text])) AND (new.status = ANY (ARRAY['succeeded'::text, 'failed'::text, 'cancelled'::text, 'timed_out'::text, 'interrupted'::text])))) EXECUTE FUNCTION public.sequence_inspection_terminal();

CREATE TRIGGER preserve_run_cancel_history BEFORE INSERT OR UPDATE ON public.runs FOR EACH ROW EXECUTE FUNCTION public.whippet_preserve_cancel_history();

CREATE TRIGGER run_activity_change BEFORE INSERT OR UPDATE OF status, attempt_id, started_at, finished_at, author_partial ON public.runs FOR EACH ROW EXECUTE FUNCTION public.whippet_run_activity_change();

CREATE TRIGGER run_activity_progress AFTER INSERT ON public.run_events FOR EACH ROW WHEN (((new.kind = 'log'::text) AND (octet_length(new.message) <= 128) AND (new.message ~ '^author:(model|tool):[0-9]+:([a-z_]+:)?(started|succeeded|failed)$'::text))) EXECUTE FUNCTION public.whippet_run_activity_progress();

CREATE TRIGGER run_activity_report AFTER INSERT ON public.artifacts FOR EACH ROW WHEN ((new.name = 'report.html'::text)) EXECUTE FUNCTION public.whippet_run_activity_report();

CREATE TRIGGER valid_dependency BEFORE INSERT ON public.version_dependencies FOR EACH ROW EXECUTE FUNCTION public.whippet_check_dependency();

ALTER TABLE ONLY public.agent_browser_calls
    ADD CONSTRAINT agent_browser_calls_session_id_fkey FOREIGN KEY (session_id) REFERENCES public.agent_browser_leases(session_id);

ALTER TABLE ONLY public.agent_browser_leases
    ADD CONSTRAINT agent_browser_leases_author_run_id_fkey FOREIGN KEY (author_run_id) REFERENCES public.external_author_claims(run_id);

ALTER TABLE ONLY public.agent_browser_leases
    ADD CONSTRAINT agent_browser_leases_manager_id_fkey FOREIGN KEY (manager_id) REFERENCES public.managers(id);

ALTER TABLE ONLY public.agent_browser_leases
    ADD CONSTRAINT agent_browser_leases_token_id_fkey FOREIGN KEY (token_id) REFERENCES public.agent_tokens(id);

ALTER TABLE ONLY public.agent_browser_leases
    ADD CONSTRAINT agent_browser_leases_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES public.workspaces(id);

ALTER TABLE ONLY public.agent_draft_sources
    ADD CONSTRAINT agent_draft_sources_test_id_fkey FOREIGN KEY (test_id) REFERENCES public.tests(id);

ALTER TABLE ONLY public.agent_draft_sources
    ADD CONSTRAINT agent_draft_sources_token_id_fkey FOREIGN KEY (token_id) REFERENCES public.agent_tokens(id);

ALTER TABLE ONLY public.agent_draft_sources
    ADD CONSTRAINT agent_draft_sources_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES public.workspaces(id);

ALTER TABLE ONLY public.agent_interactive_operations
    ADD CONSTRAINT agent_interactive_operations_token_id_fkey FOREIGN KEY (token_id) REFERENCES public.agent_tokens(id);

ALTER TABLE ONLY public.agent_tokens
    ADD CONSTRAINT agent_tokens_issued_agent_id_workspace_id_fkey FOREIGN KEY (issued_agent_id, workspace_id) REFERENCES public.site_ai_agents(id, workspace_id);

ALTER TABLE ONLY public.agent_tokens
    ADD CONSTRAINT agent_tokens_successor_id_fkey FOREIGN KEY (successor_id) REFERENCES public.agent_tokens(id);

ALTER TABLE ONLY public.agent_tokens
    ADD CONSTRAINT agent_tokens_team_worker_id_workspace_id_fkey FOREIGN KEY (team_worker_id, workspace_id) REFERENCES public.team_workers(id, workspace_id);

ALTER TABLE ONLY public.agent_tokens
    ADD CONSTRAINT agent_tokens_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES public.workspaces(id);

ALTER TABLE ONLY public.agent_tool_audit
    ADD CONSTRAINT agent_tool_audit_token_id_fkey FOREIGN KEY (token_id) REFERENCES public.agent_tokens(id);

ALTER TABLE ONLY public.agent_tool_audit
    ADD CONSTRAINT agent_tool_audit_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES public.workspaces(id);

ALTER TABLE ONLY public.artifacts
    ADD CONSTRAINT artifacts_run_id_fkey FOREIGN KEY (run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.author_chain_budgets
    ADD CONSTRAINT author_chain_budgets_root_run_id_fkey FOREIGN KEY (root_run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.author_chain_budgets
    ADD CONSTRAINT author_chain_budgets_run_id_fkey FOREIGN KEY (run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.author_continuations
    ADD CONSTRAINT author_continuations_editing_session_id_fkey FOREIGN KEY (editing_session_id) REFERENCES public.editing_sessions(id);

ALTER TABLE ONLY public.author_continuations
    ADD CONSTRAINT author_continuations_run_id_fkey FOREIGN KEY (run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.author_continuations
    ADD CONSTRAINT author_continuations_source_run_id_fkey FOREIGN KEY (source_run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.conversations
    ADD CONSTRAINT conversations_editing_session_id_test_id_fkey FOREIGN KEY (editing_session_id, test_id) REFERENCES public.editing_sessions(id, test_id);

ALTER TABLE ONLY public.conversations
    ADD CONSTRAINT conversations_test_id_fkey FOREIGN KEY (test_id) REFERENCES public.tests(id);

ALTER TABLE ONLY public.conversations
    ADD CONSTRAINT conversations_test_id_workspace_id_fkey FOREIGN KEY (test_id, workspace_id) REFERENCES public.tests(id, workspace_id);

ALTER TABLE ONLY public.conversations
    ADD CONSTRAINT conversations_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES public.workspaces(id);

ALTER TABLE ONLY public.custom_report_adoptions
    ADD CONSTRAINT custom_report_adoptions_actor_id_fkey FOREIGN KEY (actor_id) REFERENCES public.platform_users(id);

ALTER TABLE ONLY public.custom_report_adoptions
    ADD CONSTRAINT custom_report_adoptions_editing_session_id_fkey FOREIGN KEY (editing_session_id) REFERENCES public.custom_report_sessions(editing_session_id);

ALTER TABLE ONLY public.custom_report_adoptions
    ADD CONSTRAINT custom_report_adoptions_preview_id_fkey FOREIGN KEY (preview_id) REFERENCES public.custom_report_previews(id);

ALTER TABLE ONLY public.custom_report_previews
    ADD CONSTRAINT custom_report_previews_editing_session_id_fkey FOREIGN KEY (editing_session_id) REFERENCES public.custom_report_sessions(editing_session_id);

ALTER TABLE ONLY public.custom_report_previews
    ADD CONSTRAINT custom_report_previews_evidence_run_id_fkey FOREIGN KEY (evidence_run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.custom_report_previews
    ADD CONSTRAINT custom_report_previews_source_preview_id_fkey FOREIGN KEY (source_preview_id) REFERENCES public.custom_report_previews(id);

ALTER TABLE ONLY public.custom_report_previews
    ADD CONSTRAINT custom_report_previews_validation_run_id_fkey FOREIGN KEY (validation_run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.custom_report_sessions
    ADD CONSTRAINT custom_report_sessions_adopted_preview_id_fkey FOREIGN KEY (adopted_preview_id) REFERENCES public.custom_report_previews(id);

ALTER TABLE ONLY public.custom_report_sessions
    ADD CONSTRAINT custom_report_sessions_editing_session_id_fkey FOREIGN KEY (editing_session_id) REFERENCES public.editing_sessions(id);

ALTER TABLE ONLY public.custom_report_sessions
    ADD CONSTRAINT custom_report_sessions_latest_preview_id_fkey FOREIGN KEY (latest_preview_id) REFERENCES public.custom_report_previews(id);

ALTER TABLE ONLY public.custom_report_sessions
    ADD CONSTRAINT custom_report_sessions_validation_run_id_fkey FOREIGN KEY (validation_run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.deployment_retests
    ADD CONSTRAINT deployment_retests_run_id_fkey FOREIGN KEY (run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.deployment_retests
    ADD CONSTRAINT deployment_retests_test_id_fkey FOREIGN KEY (test_id) REFERENCES public.tests(id);

ALTER TABLE ONLY public.deployment_retests
    ADD CONSTRAINT deployment_retests_version_id_fkey FOREIGN KEY (version_id) REFERENCES public.test_versions(id);

ALTER TABLE ONLY public.deployment_retests
    ADD CONSTRAINT deployment_retests_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES public.workspaces(id);

ALTER TABLE ONLY public.draft_revisions
    ADD CONSTRAINT draft_revisions_test_id_fkey FOREIGN KEY (test_id) REFERENCES public.tests(id);

ALTER TABLE ONLY public.drafts
    ADD CONSTRAINT drafts_editing_session_id_test_id_fkey FOREIGN KEY (editing_session_id, test_id) REFERENCES public.editing_sessions(id, test_id);

ALTER TABLE ONLY public.drafts
    ADD CONSTRAINT drafts_summary_run_id_fkey FOREIGN KEY (summary_run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.drafts
    ADD CONSTRAINT drafts_test_id_current_revision_fkey FOREIGN KEY (test_id, current_revision) REFERENCES public.draft_revisions(test_id, revision);

ALTER TABLE ONLY public.drafts
    ADD CONSTRAINT drafts_test_id_fkey FOREIGN KEY (test_id) REFERENCES public.tests(id);

ALTER TABLE ONLY public.drafts
    ADD CONSTRAINT drafts_validation_run_id_test_id_fkey FOREIGN KEY (validation_run_id, test_id) REFERENCES public.runs(id, test_id);

ALTER TABLE ONLY public.editing_sessions
    ADD CONSTRAINT editing_sessions_conversation_id_test_id_fkey FOREIGN KEY (conversation_id, test_id) REFERENCES public.conversations(id, test_id) DEFERRABLE INITIALLY DEFERRED;

ALTER TABLE ONLY public.editing_sessions
    ADD CONSTRAINT editing_sessions_published_version_id_test_id_fkey FOREIGN KEY (published_version_id, test_id) REFERENCES public.test_versions(id, test_id);

ALTER TABLE ONLY public.editing_sessions
    ADD CONSTRAINT editing_sessions_replacement_test_id_fkey FOREIGN KEY (replacement_test_id) REFERENCES public.tests(id);

ALTER TABLE ONLY public.editing_sessions
    ADD CONSTRAINT editing_sessions_source_version_id_test_id_fkey FOREIGN KEY (source_version_id, test_id) REFERENCES public.test_versions(id, test_id);

ALTER TABLE ONLY public.editing_sessions
    ADD CONSTRAINT editing_sessions_test_id_fkey FOREIGN KEY (test_id) REFERENCES public.tests(id);

ALTER TABLE ONLY public.external_author_claims
    ADD CONSTRAINT external_author_claims_browser_session_id_fkey FOREIGN KEY (browser_session_id) REFERENCES public.agent_browser_leases(session_id);

ALTER TABLE ONLY public.external_author_claims
    ADD CONSTRAINT external_author_claims_run_id_fkey FOREIGN KEY (run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.external_author_claims
    ADD CONSTRAINT external_author_claims_token_id_fkey FOREIGN KEY (token_id) REFERENCES public.agent_tokens(id);

ALTER TABLE ONLY public.external_author_claims
    ADD CONSTRAINT external_author_claims_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES public.workspaces(id);

ALTER TABLE ONLY public.external_author_tool_calls
    ADD CONSTRAINT external_author_tool_calls_run_id_fkey FOREIGN KEY (run_id) REFERENCES public.external_author_claims(run_id);

ALTER TABLE ONLY public.gateway_author_dispatches
    ADD CONSTRAINT gateway_author_dispatches_actor_id_fkey FOREIGN KEY (actor_id) REFERENCES public.platform_users(id);

ALTER TABLE ONLY public.gateway_author_dispatches
    ADD CONSTRAINT gateway_author_dispatches_actor_token_id_fkey FOREIGN KEY (actor_token_id) REFERENCES public.agent_tokens(id);

ALTER TABLE ONLY public.gateway_author_dispatches
    ADD CONSTRAINT gateway_author_dispatches_run_id_fkey FOREIGN KEY (run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.gateway_author_dispatches
    ADD CONSTRAINT gateway_author_dispatches_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES public.workspaces(id);

ALTER TABLE ONLY public.gateway_browser_reservations
    ADD CONSTRAINT gateway_browser_reservations_session_id_fkey FOREIGN KEY (session_id) REFERENCES public.agent_browser_leases(session_id);

ALTER TABLE ONLY public.gateway_external_candidates
    ADD CONSTRAINT gateway_external_candidates_run_id_fkey FOREIGN KEY (run_id) REFERENCES public.gateway_external_requests(run_id);

ALTER TABLE ONLY public.gateway_external_requests
    ADD CONSTRAINT gateway_external_requests_run_id_fkey FOREIGN KEY (run_id) REFERENCES public.gateway_author_dispatches(run_id);

ALTER TABLE ONLY public.gateway_external_requests
    ADD CONSTRAINT gateway_external_requests_token_id_fkey FOREIGN KEY (token_id) REFERENCES public.agent_tokens(id);

ALTER TABLE ONLY public.gateway_tool_calls
    ADD CONSTRAINT gateway_tool_calls_run_id_fkey FOREIGN KEY (run_id) REFERENCES public.gateway_author_dispatches(run_id);

ALTER TABLE ONLY public.harness_history_calls
    ADD CONSTRAINT harness_history_calls_run_id_fkey FOREIGN KEY (run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.inspection_report_links
    ADD CONSTRAINT inspection_report_links_run_id_fkey FOREIGN KEY (run_id) REFERENCES public.inspection_runs(run_id);

ALTER TABLE ONLY public.inspection_runs
    ADD CONSTRAINT inspection_runs_run_id_fkey FOREIGN KEY (run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.inspection_runs
    ADD CONSTRAINT inspection_runs_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES public.workspaces(id);

ALTER TABLE ONLY public.messages
    ADD CONSTRAINT messages_conversation_id_fkey FOREIGN KEY (conversation_id) REFERENCES public.conversations(id);

ALTER TABLE ONLY public.messages
    ADD CONSTRAINT messages_run_id_fkey FOREIGN KEY (run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.messages
    ADD CONSTRAINT messages_validation_run_id_fkey FOREIGN KEY (validation_run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.module_validation_requests
    ADD CONSTRAINT module_validation_requests_editing_session_id_fkey FOREIGN KEY (editing_session_id) REFERENCES public.editing_sessions(id);

ALTER TABLE ONLY public.module_validation_requests
    ADD CONSTRAINT module_validation_requests_source_run_id_fkey FOREIGN KEY (source_run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.module_validation_requests
    ADD CONSTRAINT module_validation_requests_test_id_fkey FOREIGN KEY (test_id) REFERENCES public.tests(id);

ALTER TABLE ONLY public.module_validation_requests
    ADD CONSTRAINT module_validation_requests_validation_run_id_fkey FOREIGN KEY (validation_run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.module_version_candidates
    ADD CONSTRAINT module_version_candidates_editing_session_id_fkey FOREIGN KEY (editing_session_id) REFERENCES public.editing_sessions(id);

ALTER TABLE ONLY public.module_version_candidates
    ADD CONSTRAINT module_version_candidates_test_id_fkey FOREIGN KEY (test_id) REFERENCES public.tests(id);

ALTER TABLE ONLY public.module_version_candidates
    ADD CONSTRAINT module_version_candidates_test_id_revision_fkey FOREIGN KEY (test_id, revision) REFERENCES public.draft_revisions(test_id, revision);

ALTER TABLE ONLY public.new_test_reviews
    ADD CONSTRAINT new_test_reviews_continued_run_id_fkey FOREIGN KEY (continued_run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.new_test_reviews
    ADD CONSTRAINT new_test_reviews_editing_session_id_fkey FOREIGN KEY (editing_session_id) REFERENCES public.editing_sessions(id);

ALTER TABLE ONLY public.new_test_reviews
    ADD CONSTRAINT new_test_reviews_matched_test_id_fkey FOREIGN KEY (matched_test_id) REFERENCES public.tests(id);

ALTER TABLE ONLY public.plan_candidates
    ADD CONSTRAINT plan_candidates_editing_session_id_fkey FOREIGN KEY (editing_session_id) REFERENCES public.editing_sessions(id);

ALTER TABLE ONLY public.plan_candidates
    ADD CONSTRAINT plan_candidates_run_id_fkey FOREIGN KEY (run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.plan_module_candidates
    ADD CONSTRAINT plan_module_candidates_editing_session_id_fkey FOREIGN KEY (editing_session_id) REFERENCES public.editing_sessions(id);

ALTER TABLE ONLY public.plan_module_candidates
    ADD CONSTRAINT plan_module_candidates_plan_id_fkey FOREIGN KEY (plan_id) REFERENCES public.plans(id);

ALTER TABLE ONLY public.plan_module_candidates
    ADD CONSTRAINT plan_module_candidates_source_run_id_fkey FOREIGN KEY (source_run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.plan_module_candidates
    ADD CONSTRAINT plan_module_candidates_test_id_fkey FOREIGN KEY (test_id) REFERENCES public.tests(id);

ALTER TABLE ONLY public.plan_module_candidates
    ADD CONSTRAINT plan_module_candidates_test_id_revision_fkey FOREIGN KEY (test_id, revision) REFERENCES public.draft_revisions(test_id, revision);

ALTER TABLE ONLY public.plan_operations
    ADD CONSTRAINT plan_operations_plan_id_fkey FOREIGN KEY (plan_id) REFERENCES public.plans(id);

ALTER TABLE ONLY public.plan_publications
    ADD CONSTRAINT plan_publications_plan_id_fkey FOREIGN KEY (plan_id) REFERENCES public.plans(id);

ALTER TABLE ONLY public.plan_publications
    ADD CONSTRAINT plan_publications_summary_run_id_fkey FOREIGN KEY (summary_run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.plan_stage_author_bindings
    ADD CONSTRAINT plan_stage_author_bindings_plan_id_fkey FOREIGN KEY (plan_id) REFERENCES public.plans(id);

ALTER TABLE ONLY public.plan_stage_author_bindings
    ADD CONSTRAINT plan_stage_author_bindings_run_id_fkey FOREIGN KEY (run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.plan_stage_continuations
    ADD CONSTRAINT plan_stage_continuations_plan_id_fkey FOREIGN KEY (plan_id) REFERENCES public.plans(id);

ALTER TABLE ONLY public.plan_stage_continuations
    ADD CONSTRAINT plan_stage_continuations_run_id_fkey FOREIGN KEY (run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.plan_stage_continuations
    ADD CONSTRAINT plan_stage_continuations_source_run_id_fkey FOREIGN KEY (source_run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.plan_stage_retries
    ADD CONSTRAINT plan_stage_retries_new_author_run_id_fkey FOREIGN KEY (new_author_run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.plan_stage_retries
    ADD CONSTRAINT plan_stage_retries_plan_id_fkey FOREIGN KEY (plan_id) REFERENCES public.plans(id);

ALTER TABLE ONLY public.plan_stage_retries
    ADD CONSTRAINT plan_stage_retries_source_author_run_id_fkey FOREIGN KEY (source_author_run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.plan_stage_retries
    ADD CONSTRAINT plan_stage_retries_source_validation_run_id_fkey FOREIGN KEY (source_validation_run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.plan_stage_split_runs
    ADD CONSTRAINT plan_stage_split_runs_plan_id_fkey FOREIGN KEY (plan_id) REFERENCES public.plans(id);

ALTER TABLE ONLY public.plan_stage_split_runs
    ADD CONSTRAINT plan_stage_split_runs_run_id_fkey FOREIGN KEY (run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.plan_stage_splits
    ADD CONSTRAINT plan_stage_splits_plan_id_fkey FOREIGN KEY (plan_id) REFERENCES public.plans(id);

ALTER TABLE ONLY public.plan_summaries
    ADD CONSTRAINT plan_summaries_plan_id_fkey FOREIGN KEY (plan_id) REFERENCES public.plans(id);

ALTER TABLE ONLY public.plan_summaries
    ADD CONSTRAINT plan_summaries_run_id_fkey FOREIGN KEY (run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.plans
    ADD CONSTRAINT plans_editing_session_id_test_id_fkey FOREIGN KEY (editing_session_id, test_id) REFERENCES public.editing_sessions(id, test_id);

ALTER TABLE ONLY public.plans
    ADD CONSTRAINT plans_gateway_actor_id_fkey FOREIGN KEY (gateway_actor_id) REFERENCES public.platform_users(id);

ALTER TABLE ONLY public.plans
    ADD CONSTRAINT plans_test_id_fkey FOREIGN KEY (test_id) REFERENCES public.tests(id);

ALTER TABLE ONLY public.plans
    ADD CONSTRAINT plans_validation_run_id_fkey FOREIGN KEY (validation_run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.platform_tool_calls
    ADD CONSTRAINT platform_tool_calls_run_id_fkey FOREIGN KEY (run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.run_events
    ADD CONSTRAINT run_events_run_id_fkey FOREIGN KEY (run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.runs
    ADD CONSTRAINT runs_draft_revision_fk FOREIGN KEY (test_id, draft_revision) REFERENCES public.draft_revisions(test_id, revision);

ALTER TABLE ONLY public.runs
    ADD CONSTRAINT runs_editing_session_id_test_id_fkey FOREIGN KEY (editing_session_id, test_id) REFERENCES public.editing_sessions(id, test_id);

ALTER TABLE ONLY public.runs
    ADD CONSTRAINT runs_login_requested_by_fkey FOREIGN KEY (login_requested_by) REFERENCES public.platform_users(id);

ALTER TABLE ONLY public.runs
    ADD CONSTRAINT runs_manager_id_fkey FOREIGN KEY (manager_id) REFERENCES public.managers(id);

ALTER TABLE ONLY public.runs
    ADD CONSTRAINT runs_scope_proposal_id_workspace_id_fkey FOREIGN KEY (scope_proposal_id, workspace_id) REFERENCES public.workspace_proposals(id, workspace_id);

ALTER TABLE ONLY public.runs
    ADD CONSTRAINT runs_test_id_fkey FOREIGN KEY (test_id) REFERENCES public.tests(id);

ALTER TABLE ONLY public.runs
    ADD CONSTRAINT runs_test_id_workspace_id_fkey FOREIGN KEY (test_id, workspace_id) REFERENCES public.tests(id, workspace_id);

ALTER TABLE ONLY public.runs
    ADD CONSTRAINT runs_version_id_test_id_fkey FOREIGN KEY (version_id, test_id) REFERENCES public.test_versions(id, test_id);

ALTER TABLE ONLY public.runs
    ADD CONSTRAINT runs_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES public.workspaces(id);

ALTER TABLE ONLY public.site_ai_agent_keys
    ADD CONSTRAINT site_ai_agent_keys_agent_id_workspace_id_fkey FOREIGN KEY (agent_id, workspace_id) REFERENCES public.site_ai_agents(id, workspace_id);

ALTER TABLE ONLY public.site_ai_agent_routes
    ADD CONSTRAINT site_ai_agent_routes_agent_id_workspace_id_fkey FOREIGN KEY (agent_id, workspace_id) REFERENCES public.site_ai_agents(id, workspace_id);

ALTER TABLE ONLY public.site_ai_agents
    ADD CONSTRAINT site_ai_agents_token_id_workspace_id_fkey FOREIGN KEY (token_id, workspace_id) REFERENCES public.agent_tokens(id, workspace_id);

ALTER TABLE ONLY public.site_ai_agents
    ADD CONSTRAINT site_ai_agents_verified_manager_id_fkey FOREIGN KEY (verified_manager_id) REFERENCES public.managers(id);

ALTER TABLE ONLY public.site_ai_agents
    ADD CONSTRAINT site_ai_agents_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES public.workspaces(id);

ALTER TABLE ONLY public.site_ai_mcp_registrations
    ADD CONSTRAINT site_ai_mcp_registrations_token_id_fkey FOREIGN KEY (token_id) REFERENCES public.agent_tokens(id);

ALTER TABLE ONLY public.site_ai_provisions
    ADD CONSTRAINT site_ai_provisions_agent_id_secret_version_fkey FOREIGN KEY (agent_id, secret_version) REFERENCES public.site_ai_agent_keys(agent_id, version);

ALTER TABLE ONLY public.site_ai_provisions
    ADD CONSTRAINT site_ai_provisions_agent_id_workspace_id_fkey FOREIGN KEY (agent_id, workspace_id) REFERENCES public.site_ai_agents(id, workspace_id);

ALTER TABLE ONLY public.site_ai_provisions
    ADD CONSTRAINT site_ai_provisions_manager_id_fkey FOREIGN KEY (manager_id) REFERENCES public.managers(id);

ALTER TABLE ONLY public.site_ai_run_bindings
    ADD CONSTRAINT site_ai_run_bindings_agent_id_workspace_id_fkey FOREIGN KEY (agent_id, workspace_id) REFERENCES public.site_ai_agents(id, workspace_id);

ALTER TABLE ONLY public.site_ai_run_bindings
    ADD CONSTRAINT site_ai_run_bindings_run_id_fkey FOREIGN KEY (run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.site_ai_run_bindings
    ADD CONSTRAINT site_ai_run_bindings_token_id_workspace_id_fkey FOREIGN KEY (token_id, workspace_id) REFERENCES public.agent_tokens(id, workspace_id);

ALTER TABLE ONLY public.team_dispatches
    ADD CONSTRAINT team_dispatches_node_id_fkey FOREIGN KEY (node_id) REFERENCES public.managers(id);

ALTER TABLE ONLY public.team_dispatches
    ADD CONSTRAINT team_dispatches_run_id_fkey FOREIGN KEY (run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.team_dispatches
    ADD CONSTRAINT team_dispatches_supervisor_id_fkey FOREIGN KEY (supervisor_id) REFERENCES public.team_supervisors(id);

ALTER TABLE ONLY public.team_dispatches
    ADD CONSTRAINT team_dispatches_worker_id_workspace_id_fkey FOREIGN KEY (worker_id, workspace_id) REFERENCES public.team_workers(id, workspace_id);

ALTER TABLE ONLY public.team_supervisor_probes
    ADD CONSTRAINT team_supervisor_probes_node_id_fkey FOREIGN KEY (node_id) REFERENCES public.managers(id);

ALTER TABLE ONLY public.team_supervisor_probes
    ADD CONSTRAINT team_supervisor_probes_workspace_id_supervisor_id_fkey FOREIGN KEY (workspace_id, supervisor_id) REFERENCES public.team_supervisor_workspaces(workspace_id, supervisor_id);

ALTER TABLE ONLY public.team_supervisor_registrations
    ADD CONSTRAINT team_supervisor_registrations_workspace_id_supervisor_id_fkey FOREIGN KEY (workspace_id, supervisor_id) REFERENCES public.team_supervisor_workspaces(workspace_id, supervisor_id) ON DELETE CASCADE;

ALTER TABLE ONLY public.team_supervisor_workspaces
    ADD CONSTRAINT team_supervisor_workspaces_supervisor_id_fkey FOREIGN KEY (supervisor_id) REFERENCES public.team_supervisors(id);

ALTER TABLE ONLY public.team_supervisor_workspaces
    ADD CONSTRAINT team_supervisor_workspaces_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES public.workspaces(id);

ALTER TABLE ONLY public.team_worker_registrations
    ADD CONSTRAINT team_worker_registrations_token_id_fkey FOREIGN KEY (token_id) REFERENCES public.agent_tokens(id);

ALTER TABLE ONLY public.team_worker_registrations
    ADD CONSTRAINT team_worker_registrations_worker_id_fkey FOREIGN KEY (worker_id) REFERENCES public.team_workers(id);

ALTER TABLE ONLY public.team_workers
    ADD CONSTRAINT team_workers_created_by_supervisor_id_fkey FOREIGN KEY (created_by_supervisor_id) REFERENCES public.team_supervisors(id);

ALTER TABLE ONLY public.team_workers
    ADD CONSTRAINT team_workers_node_id_fkey FOREIGN KEY (node_id) REFERENCES public.managers(id);

ALTER TABLE ONLY public.team_workers
    ADD CONSTRAINT team_workers_supervisor_id_fkey FOREIGN KEY (supervisor_id) REFERENCES public.team_supervisors(id);

ALTER TABLE ONLY public.team_workers
    ADD CONSTRAINT team_workers_token_id_workspace_id_fkey FOREIGN KEY (token_id, workspace_id) REFERENCES public.agent_tokens(id, workspace_id);

ALTER TABLE ONLY public.team_workers
    ADD CONSTRAINT team_workers_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES public.workspaces(id);

ALTER TABLE ONLY public.test_version_notes
    ADD CONSTRAINT test_version_notes_version_id_fkey FOREIGN KEY (version_id) REFERENCES public.test_versions(id);

ALTER TABLE ONLY public.test_versions
    ADD CONSTRAINT test_versions_custom_report_preview_id_fkey FOREIGN KEY (custom_report_preview_id) REFERENCES public.custom_report_previews(id);

ALTER TABLE ONLY public.test_versions
    ADD CONSTRAINT test_versions_editing_session_id_test_id_fkey FOREIGN KEY (editing_session_id, test_id) REFERENCES public.editing_sessions(id, test_id);

ALTER TABLE ONLY public.test_versions
    ADD CONSTRAINT test_versions_summary_run_id_fkey FOREIGN KEY (summary_run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.test_versions
    ADD CONSTRAINT test_versions_test_id_fkey FOREIGN KEY (test_id) REFERENCES public.tests(id);

ALTER TABLE ONLY public.tests
    ADD CONSTRAINT tests_published_version_fk FOREIGN KEY (published_version_id, id) REFERENCES public.test_versions(id, test_id);

ALTER TABLE ONLY public.tests
    ADD CONSTRAINT tests_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES public.workspaces(id);

ALTER TABLE ONLY public.version_dependencies
    ADD CONSTRAINT version_dependencies_module_version_id_fkey FOREIGN KEY (module_version_id) REFERENCES public.test_versions(id);

ALTER TABLE ONLY public.version_dependencies
    ADD CONSTRAINT version_dependencies_version_id_fkey FOREIGN KEY (version_id) REFERENCES public.test_versions(id);

ALTER TABLE ONLY public.test_versions
    ADD CONSTRAINT versions_validation_run_fk FOREIGN KEY (validation_run_id, test_id) REFERENCES public.runs(id, test_id);

ALTER TABLE ONLY public.workspace_gateway_configs
    ADD CONSTRAINT workspace_gateway_configs_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES public.workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.workspace_memberships
    ADD CONSTRAINT workspace_memberships_user_id_fkey FOREIGN KEY (user_id) REFERENCES public.platform_users(id);

ALTER TABLE ONLY public.workspace_memberships
    ADD CONSTRAINT workspace_memberships_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES public.workspaces(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.workspace_proposals
    ADD CONSTRAINT workspace_proposals_conversation_id_fkey FOREIGN KEY (conversation_id) REFERENCES public.conversations(id);

ALTER TABLE ONLY public.workspace_proposals
    ADD CONSTRAINT workspace_proposals_source_run_id_fkey FOREIGN KEY (source_run_id) REFERENCES public.runs(id);

ALTER TABLE ONLY public.workspace_proposals
    ADD CONSTRAINT workspace_proposals_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES public.workspaces(id);

ALTER TABLE ONLY public.workspace_roles
    ADD CONSTRAINT workspace_roles_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES public.workspaces(id);

ALTER TABLE ONLY public.workspace_secrets
    ADD CONSTRAINT workspace_secrets_role_id_workspace_id_fkey FOREIGN KEY (role_id, workspace_id) REFERENCES public.workspace_roles(id, workspace_id);

ALTER TABLE ONLY public.workspaces
    ADD CONSTRAINT workspaces_current_proposal_id_id_fkey FOREIGN KEY (current_proposal_id, id) REFERENCES public.workspace_proposals(id, workspace_id);

INSERT INTO public.inspection_terminal_sequence VALUES (true, 0);
