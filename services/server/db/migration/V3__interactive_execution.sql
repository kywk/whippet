-- Owned by the locked Plan. Waiting never reserves a Worker or queues an author.
CREATE TABLE public.interactive_execution (
    plan_id uuid PRIMARY KEY REFERENCES public.plans(id) ON DELETE CASCADE,
    user_id text NOT NULL,
    workspace_id uuid NOT NULL,
    profile_id text NOT NULL,
    tool_version text NOT NULL,
    policy_revision bigint NOT NULL,
    plan_revision integer NOT NULL,
    state text NOT NULL CHECK (state IN ('waiting_module','waiting_approval','validating','waiting_summary','completed','cancelled')),
    assignment_id uuid UNIQUE,
    stage_id text,
    candidate_id uuid,
    validation_run_id uuid,
    bundle_hash text,
    snapshot_hash text NOT NULL,
    expires_at timestamptz
);

CREATE TABLE public.interactive_approval (
    id uuid PRIMARY KEY,
    user_id text NOT NULL,
    workspace_id uuid NOT NULL,
    profile_id text NOT NULL,
    tool_version text NOT NULL,
    policy_revision bigint NOT NULL,
    tool text NOT NULL CHECK (tool IN ('validation_request','run_request')),
    test_id uuid NOT NULL,
    target_id uuid NOT NULL,
    snapshot_hash text NOT NULL,
    expires_at timestamptz NOT NULL DEFAULT (now() + interval '15 minutes'),
    consumed_at timestamptz
);
CREATE INDEX interactive_open_approvals ON public.interactive_approval(user_id,workspace_id,expires_at)
    WHERE consumed_at IS NULL;

-- Retain only references, never scripts or summary content.
CREATE TABLE public.interactive_execution_receipt (
    user_id text NOT NULL,
    workspace_id uuid NOT NULL,
    profile_id text NOT NULL,
    tool text NOT NULL CHECK (tool IN ('module_propose','validation_request','run_request','summary_propose')),
    request_id uuid NOT NULL,
    input_hash text NOT NULL,
    result jsonb,
    PRIMARY KEY (user_id,workspace_id,profile_id,tool,request_id)
);
