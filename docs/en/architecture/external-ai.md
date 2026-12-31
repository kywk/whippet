# External AI interaction architecture

English | [繁體中文](../../architecture/external-ai.md)

[Requirements](../../requirements/external-ai/spec.md) (Chinese) · [Interface](../contracts/external-ai-v1.md) · [Acceptance](../../requirements/external-ai/acceptance.md) (Chinese) · [Tasks](../../requirements/external-ai/tickets/README.md) (Chinese)

This is the target design. It builds on the [Agent Harness](../../requirements/usecase-agent-platform.md#agent-harness) (Chinese), [ADR 0003](../../adr/0003-optional-corgi.md) (Chinese), [0005](../../adr/0005-delegated-playwright.md) (Chinese) and [0006](../../adr/0006-delegated-validation.md) (Chinese). The entry point, inference source and permission to execute are decided separately.

## Integration boundaries

```mermaid
flowchart TB
  M["M365 Declarative Agent + Entra"] --> G["Approved HTTPS entry"]
  E["Other enterprise MCP clients + enterprise IdP"] --> G
  G --> X["Go Server /mcp/interactive/v1"]
  X --> A["Verify user, entry point and workspace policy"]
  A --> T["High-level tools and field selection"]
  R["Future OpenAPI adapter"] -.-> A
  T --> H["Shared Harness and domain services"]
  W["Confirmation by a person in the Web app"] --> H
  L["Existing /mcp and Agent Token"] --> H
  H --> D[("PostgreSQL and evidence storage")]
  H --> Q["Run queue"]
  Q --> B["Manager / Worker formal validation"]
  Q --> F["Confirmed background authoring or summary"]
  F --> P["Source assigned to the workspace"]
```

- Enterprise AI with user delegation and MCP can connect directly. Services with only REST Actions can get a thin adapter later that shares the same authentication, tool descriptions, receipts and field selection. Without a trusted user identity, access is refused. Services with only a text inference endpoint use an [existing source](agent-gateway.md). Unattended work uses the original Bridge, Corgi or managed schedules.
- In the first version, internal/interactive in the Server handles transport and tools, internal/identity handles identity, and server/assembly connects the existing workspace, testcase, plan, author and run. Tool schemas use the contracts/tools registry and pinned versions, and visibility is listed for each entry point, so that new tools do not reach old agents by accident. A user must not be replaced with an administrator or a synthetic Agent Token.
- The maintainer of platform settings registers the issuer, audience, tenant, allowed clients and maximum tools in the deployment settings. An administrator applies identities and workspace policies with the managed import command, which first does a dry run, checks existing IDs and expected revisions, and audits changes. Unknown fields and repeated mappings are rejected. The first version adds no admin UI.

## Persistence and revocation

| New data | Constraints and lifecycle |
| --- | --- |
| external_identity | Unique issuer, tenant and subject, linked to an existing userId, with enabled and revision. Entra uses tid and oid, and other issuers a fixed tenant and stable sub. Automatic merging by Email is not allowed |
| interactive_policy | Unique workspaceId and profileId, with enabled, tools, allowed fields, budget and revision. Access is refused without a policy, and disabling keeps the history |
| interactive_receipt | Unique actor, profile, workspace, tool and requestId, with the input digest, resource reference, state and time. Written in the same transaction as the change and dispatch intent, and kept until the resource is cleared. A marker then remains to prevent resends |
| interactive_execution | One row per Plan, with the entry point, user, policy and plan versions, current stage, time limit, hash of the input snapshot and intake state |
| interactive_approval | Bound to the operator, workspace, entry point, operation, target and snapshot, with expiry and use time |
| interactive_execution_receipt | Prevents resends by operator, workspace, entry point, tool and requestId, and only stores the input hash and result reference |
| interactive_event | Operator, entry point, tool version, resource and version, policy revision, correlation ID, duration, result and rejection code. Kept as long as the audit log, without raw text, credentials or full tool parameters |

The structure and unique indexes are added by the project's Flyway rules, with no access by default. The signature, time, issuer, audience, tenant, authorized client and delegated scope of the access token are verified, and keys only come from preset trusted sources. If an unknown key cannot be updated, access is refused. The profile is chosen from trusted claims, never by the model. The tool list is filtered by entry point. Every call, including reading a receipt, checks current membership, resource ownership and policy again. A write transaction locks the active relations in the existing domain lock order. After revocation, new submissions and reads are refused, queued work is checked again before dispatch, and running work follows the existing cancel and release rules. Unknown results are not dispatched again. A Run approved separately in the Web app keeps its own authorization.

## From request to publishing

```mermaid
sequenceDiagram
  actor U as QA
  participant C as Enterprise AI
  participant S as Whippet
  participant W as Manager and Worker
  U->>C: Describe the goal and assertions
  C->>S: Search cases and pinned module versions
  C->>S: draft_create and plan_propose
  S-->>C: Draft version and Web review link
  U->>S: Check differences, side effects and sources, confirm the Plan
  alt Everything reused
    S->>S: Pin versions and compose
  else Something missing
    S->>S: Wait for external candidates or use the confirmed background source
    S->>W: Validate the Module Harness, compose after success
  end
  S->>W: Formal E2E
  W-->>S: Results and report
  C->>S: Check status and the redacted report
  alt Passed and summary ready
    U->>S: Check the versions of the bundle and publish by hand
  else Failed or incomplete
    S-->>U: Stay in the stage, repair and validate again
  end
```

The second XA batch uses existing background sources for creating, changing and acceptance-summary. Before confirmation, the Web app shows the required sources and possible cost. If a source is missing it says which, and the plan can be saved first. Reusing everything still needs formal validation and a summary for publishing. An external conversation only saves the necessary structure and sources and does not depend on model memory. If a similar case is found, a link to choose is returned first. The user chooses to reuse or continue in the Web app, and the external path must not start the planner on its own.

In the third batch, the user explicitly chooses external authoring and summary in the Web app. It is off by default. Confirmation pins the operator, entry point, Plan version, target Stage, tool version, time limit and input snapshot. The states are waiting for a script → received → validating → completed or stopped. Only the current Stage is accepted at a time, and expiry, cancellation or a version change closes intake. Waiting does not use a Worker. External scripts go through the AI origin check and the existing separate validation, and a failure keeps the original assertions. A summary is bound to the successful evidence and the hash of the whole candidate bundle, and the shared summary check creates a traceable summary Run. A completed state cannot be faked. The user must choose again in the Web app to return to the background source, which invalidates the old intake.

V3 stores the waiting state, single approvals and receipts separately. An approval by the user in the Web app is bound to the current candidate or a published version, and MCP can only use it up. Using the approval, queueing the Run and writing the receipt happen in one transaction. A resend after a timeout checks permissions first, then reads the original reference. See the [third batch contract](../contracts/external-ai-v1.md#third-batch-intake-and-approval-13) for time limits and fields.

## Deployment and rollback

M365 uses the [MCP plugin of a declarative agent](https://learn.microsoft.com/en-us/microsoft-365/copilot/extensibility/build-mcp-plugins) and [delegated authentication](https://learn.microsoft.com/en-us/plugins/plugin-authentication). The package only contains the tool allowlist, instructions, examples and a sign-in reference. The deployment adds the actual endpoint, IDs and secrets. Only approved TLS paths are open, proxies must not log bodies, and internal Workers and tested sites are not exposed. Without an approved network path, only isolated synthetic tests are run. Check bills against the [metering rules](https://learn.microsoft.com/en-us/microsoft-copilot-studio/requirements-messages-management).

A test group enables workspaces one by one, reads first and then writes. If something goes wrong, turn off writes, disable the profile, then withdraw the package and gateway route. List pending scripts and dispatched Runs, and restore only after reconciling. Keep receipts, drafts and audit records. The old entry point continues to work.
