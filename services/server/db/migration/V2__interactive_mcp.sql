-- XA-01: delegated users are never inferred from email or display name.
CREATE TABLE public.external_identity (
    issuer text NOT NULL,
    tenant text NOT NULL,
    subject text NOT NULL,
    user_id text NOT NULL REFERENCES public.platform_users(id),
    enabled boolean NOT NULL DEFAULT false,
    revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
    PRIMARY KEY (issuer, tenant, subject)
);

CREATE TABLE public.interactive_policy (
    workspace_id uuid NOT NULL REFERENCES public.workspaces(id),
    profile_id text NOT NULL,
    enabled boolean NOT NULL DEFAULT false,
    tools text[] NOT NULL DEFAULT '{}',
    allowed_fields text[] NOT NULL DEFAULT '{}',
    budget jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(budget) = 'object'),
    revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
    PRIMARY KEY (workspace_id, profile_id)
);

CREATE TABLE public.interactive_event (
    correlation_id uuid PRIMARY KEY,
    occurred_at timestamptz NOT NULL DEFAULT now(),
    user_id text,
    profile_id text,
    tool text NOT NULL,
    tool_version text NOT NULL,
    resources jsonb NOT NULL DEFAULT '[]',
    elapsed_ms bigint NOT NULL,
    outcome text NOT NULL CHECK (outcome IN ('allowed','denied','failed')),
    denial_code text
);
CREATE INDEX interactive_event_actor ON public.interactive_event (user_id, occurred_at DESC);

-- XA-04. Retain operation keys even after the referenced resource disappears.
CREATE TABLE public.interactive_receipt (
    id uuid PRIMARY KEY,
    user_id text NOT NULL,
    profile_id text NOT NULL,
    workspace_id uuid NOT NULL,
    tool text NOT NULL CHECK (tool IN ('draft_create','plan_propose')),
    request_id uuid NOT NULL,
    input_hash text NOT NULL,
    status text NOT NULL DEFAULT 'pending',
    test_id uuid,
    editing_session_id uuid,
    plan_id uuid,
    plan_revision integer,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (user_id,profile_id,workspace_id,tool,request_id)
);
CREATE UNIQUE INDEX interactive_editor ON public.interactive_receipt(editing_session_id)
    WHERE tool='draft_create';
CREATE INDEX interactive_session ON public.interactive_receipt(editing_session_id,plan_revision DESC);

-- Keep user text only while the Web choice is pending, outside audit/receipts.
CREATE TABLE public.interactive_review (
    receipt_id uuid PRIMARY KEY REFERENCES public.interactive_receipt(id),
    similar_test_id uuid NOT NULL,
    name text NOT NULL,
    description text NOT NULL
);
