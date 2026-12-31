# Whippet product specification

English | [繁體中文](../../SPEC.md)

This is the main specification of product behavior. Together with [DESIGN.md](../../DESIGN.md) (interface, Chinese) and [contracts/](contracts/whippet-v1.md) (fields and error codes), it is enough to rebuild a product that behaves the same. Topic specifications add detail. If they conflict, this file decides product behavior and the contracts decide interface formats. Completion and verification gaps are recorded only in the [implementation plan](../tracking/implementation.md) (Chinese).

The interface calls a Module a "shared step". See the [glossary](GLOSSARY.md) for terms, and [PRODUCT.md](../../PRODUCT.md) (Chinese) for positioning and principles.

## 1. Goals and scope

Let QA people who do not know Playwright create tests in a conversation on a self-hosted web platform and publish them after seeing real validation. Remote runners then execute the tests and provide reports and a live view.

Success means that QA can create, change, validate, publish and run tests without reading code, and that published tests still run when the model or Corgi is offline.

**Out of scope:** real account registration, SSO/MFA, LDAP, remote manual control of the browser, real-time collaboration, schedules or CI triggers, cross-browser matrices, automatic publishing, deleting Workspaces, sharing between Workspaces, conditional or looping Stages, and dependencies between Modules.

## 2. Rules that must hold

Every entry point, engine and later change must follow these rules.

1. **People decide what to publish.** AI, MCP and external agents cannot publish. Confirming a plan does not authorize publishing, and publishing does not start a run.
2. **Only real evidence counts.** "Passed" must match a Run stored by the Server. AI text, trial runs and results reported by clients do not count.
3. **Expectations are not changed to get a pass.** A repair may adjust locators and waits, but must not weaken assertions or expected values.
4. **Evidence belongs to a revision.** Any change to the script, settings, background, source or timeout immediately invalidates earlier validation and summaries.
5. **Versions are immutable.** Published versions and the script and settings snapshots of past Runs are never modified.
6. **External actions are not repeated automatically.** When a connection drops or a result is unknown, work stops for reconciliation. Find out what happened first, then a person decides. Resending the same request creates only one piece of work.
7. **A slot is freed only after cleanup.** The next piece of work must not start until the container and browser are confirmed as released.
8. **Secrets never reach the model.** Credentials only pass through dedicated fields and trusted sign-in tools. They do not appear in conversations, scripts, logs, reports or on screen. The only exception is a delegated delivery that an administrator explicitly approves.
9. **People approve the scope.** Every script, whether written by AI or by hand, can only reach the origins confirmed for the Workspace. AI cannot extend the scope.
10. **Every operation is authorized again.** The Server checks the role, Workspace and resource ownership each time. Access across Workspaces always returns 404.

## 3. Roles and permissions

The MVP signs in with four fixed development identities. QA User is preselected. The Server session is bound to the user.

| Capability | Super Admin | Site Manager | Workspace Admin | Workspace User (`qa`) |
| --- | --- | --- | --- | --- |
| Create, archive and restore Workspaces | Yes | Yes | — | — |
| Assign Workspace Admins | Yes | Yes | — | — |
| Manage regular Workspace members | Yes | Yes | Own | — |
| Workspace settings and test accounts | Yes | Yes | Own | — |
| Create, validate, publish and run tests | Yes | Yes | Own | Own |
| Site roles, runners and Agent Tokens | Yes | — | — | — |

- Site roles are `superadmin`, `site_admin` and `none`. Member roles are `workspace_admin` and `qa`.
- The site always keeps at least one Super Admin.
- Revoking access takes effect on the next request and closes any live view that is no longer allowed.

Details: [site administration](../requirements/site-management/spec.md) (Chinese).

## 4. Domain model

```text
Workspace ─┬─ Settings revisions (purpose, site scope, dependencies, login roles, background, timeout)
           ├─ Test accounts and sign-in verification for each site
           ├─ Members, agent role assignments, execution policy
           └─ Test (kind = test | module | usecase)
                ├─ Version (immutable; script, notes, background, validation Run, pinned Module versions)
                └─ Editing session (at most one active)
                     ├─ Conversation
                     ├─ Draft (increasing revision, optimistic locking)
                     ├─ Plan (usecase only) → Stage[]
                     └─ Run (author | module | validation)
Run (published) ── pinned published version ── Artifact (report, trace, screenshots, logs)
```

| Term | Definition |
| --- | --- |
| Test | An executable test asset that produces one Playwright spec |
| Module | A reusable step (`setup`, `step` or `page`). It has a slug that cannot change, an exported function, inputs and return values, and a Harness for validating it on its own |
| Use Case | An ordered list of Stages. Each Stage references a pinned Module version or contains inline steps |
| Plan | The stage plan inside a Use Case editing session. Each Stage is marked as reuse, modify or create |
| Run | One piece of work queued by the Server, with a fixed snapshot of the script, settings and permissions |

### States

| Object | States and transitions |
| --- | --- |
| Workspace | `active → archiving → archived → active`. Archiving first stops new work, then waits for or cancels current work |
| Site scope | `unconfirmed → confirmed`, and `revoking` while it is being reduced |
| Settings proposal | `pending → applied`, or `cancelled`, `stale`, `superseded` |
| Editing session | `active → published`, or `active → discarding → discarded` |
| Plan | `draft → confirmed → running → composed → done`, or `stopped` from any stage |
| Run | `queued → dispatched → running → collecting → succeeded`, or `failed`, `timed_out`, `cancelled` (through `cancelling`), `interrupted` (needs reconciliation) |
| Message receipt | `accepted → classifying → dispatched`, or `needs_input`, `similar`, `rejected`, `failed`, `cancelled` |

Final states cannot be rewritten. A late success cannot replace a cancellation or bring back a discarded draft.

## 5. Main flows

In the normal case, QA makes only two decisions: **start building the test** and **confirm the publish**.

### 5.1 Set up a Workspace

1. In a conversation, AI clarifies the testing goal, target sites, required dependencies and exclusions. For each site it asks whether to test the guest flow, the signed-in flow or both.
2. AI can explore only after the user confirms the site scope.
3. For sites that need sign-in, test accounts are entered in dedicated fields. The Worker signs in with a new browser. It counts as successful only if content available after sign-in is visible on the target site.
4. A Workspace Admin confirms and applies the proposal. The old settings stay in effect during the update.

Sites tested only as a guest need no account. Every site that needs sign-in must have at least one valid success record, even when sites share a sign-in service. Changing the credentials, entry point or success condition requires verification again. Details: [test accounts for each site](../requirements/workspace-test-accounts/spec.md) (Chinese).

### 5.2 Create and change tests

1. QA selects "Add test" and describes the scenario and expected results in the conversation. No form comes first.
2. The Server first uses a separate request without tools to decide whether the message is about testing. It rejects messages that are off topic, carry other tasks or ask to bypass permissions. It asks for more detail when the message is unclear, and dispatches nothing when it cannot decide.
3. The first three messages of a new test are compared with published cases. If one is similar, the user first chooses to edit the existing script or continue with a new one.
4. AI lists the steps, assertions, side effects and open questions, and prefers to reuse Modules. Work starts after QA confirms.
5. The system then writes the draft, runs trials, validates Modules, composes them, validates the whole test and creates a summary. If any step fails, it stops there and offers to repair, change the plan or discard.
6. Changing a published test creates a new draft from the current version. If the purpose changes, AI suggests a separate test.
7. Discarding a draft needs confirmation. Work is cancelled and released first, then the session ends. A test that was never published also leaves the list, while past evidence is kept.

Closing the page does not affect background work. On return, the user sees the last trusted progress and the next safe action. Details: [conversation workspace](../requirements/ai-workspace.md) and [QA flow](../requirements/qa-workflow/spec.md) (Chinese).

### 5.3 Publish

The following conditions are checked in **one transaction**. If any of them fails, the publish is rejected:

- The user explicitly confirms, and the revision is the latest.
- The formal validation of the current revision is `succeeded`, and the script hash, source, settings, background and timeout all match.
- The validation report is saved and readable.
- The AI summary succeeded and belongs to the same validation.
- If the Workspace requires a managed re-check, that re-check succeeded.
- If the custom report is enabled, the user has adopted it.

A Use Case is published together with the Modules added or changed in the same batch, or nothing is published. A new Module version does not affect existing Use Cases.

### 5.4 Published runs and reports

- Only the current published version runs. Runs can be cancelled and have a timeout.
- A report contains the result, time, errors, logs and the Playwright HTML report. A failed run keeps any available trace and screenshots. For a Use Case, the failed Stage is visible.
- A read-only live view is available during a run. WebRTC is the main path and relayed JPEG is the fallback. Closing the live view does not affect the run.
- Browsers opened by interactive agents are listed in the Workspace settings and can be watched read-only. They are no longer listed, viewable or able to obtain credentials once the lease expires, the Token is revoked or the approved scope changes.
- The home page covers published runs of the last 7 days. Pass rate = passed ÷ (passed + failed + timed out + interrupted), without runs in progress or cancelled.

## 6. Writing tests with AI

### 6.1 Who writes and where it runs

Each Workspace has two business roles, **workspace setup** and **QA authoring**. Each can be assigned to one of these sources.

| Source | How it works |
| --- | --- |
| Direct model | The Server keeps the key and a managed Worker runs the work. The engine is `builtin`, `vercel` or `pi` |
| External agent | Connects to Whippet and claims work. Supports MCP, A2A and local CLIs |
| Corgi | Optional. One subproject for each Workspace, dispatched over A2A |

By default, Whippet runs the browser itself. Delegating to external execution must be authorized for each stage and first pass environment and site checks. If a source is unavailable, Whippet explains why and waits for a person to choose. It never switches the source, model or execution location by itself. Changed settings only affect new work. Details: [agent access](../requirements/agent-access/spec.md) (Chinese).

### 6.2 Shared Harness

All sources share the same permissions, tool definitions (`contracts/tools/registry.json`) and result checks. The Server, Manager and Worker each validate tool arguments and must reach the same decision for the same input. Web pages, reports, old conversations and tool output are only data and can never become instructions.

| Skill | Output | Default budget (model requests / tools / time) |
| --- | --- | --- |
| `workspace-author` | Settings proposal | 8 / 12 / 3 minutes |
| `usecase-planner` (optionally with `catalog-reuse`) | Plan | 8 / 12 / 3 minutes |
| `test-author`, `module-authoring` (with `playwright-authoring`, plus `usecase-healer` for repairs) | Candidate script | See each `manifest.json` |
| `acceptance-summary` | Notes, background summary and up to 5 tags | 2 / 0 / 3 minutes |

- A conversation carries the latest 12 messages, up to 32,000 characters. The rest is read when needed.
- When the budget is almost used up, the work wraps up and saves a checkpoint that passed a trial run. The user decides whether to continue. One chain of work has at most 3 Runs, which share the original budget.
- After a failed validation, only locator or syntax fixes that provably keep the original intent can be applied automatically.

Details: [Module, Plan and Harness](../requirements/usecase-agent-platform.md) (Chinese).

## 7. Execution and reliability

- The Manager connects out to the Server over WSS, takes work, starts Docker Workers, uploads attachments and releases resources. After reconnecting, it reconciles with the original IDs.
- The queue is in PostgreSQL. Eligible work is taken first in, first out. Interactive browsers and tests share the same slots.
- The Worker runs scripts as a less privileged user in an isolated network. Outgoing traffic must go through a proxy in the same container, which checks each approved origin. If isolation fails, nothing runs.
- Messages are accepted with an `Idempotency-Key`. After a disconnect, look up the receipt first and resend with the original key only if there is none.

| Limit | Value |
| --- | --- |
| One message | 1–16,000 characters |
| Plan parameter values | 16 nesting levels, 16 KiB, integers within ±(2⁵³−1) |
| Script | 2 MiB |
| AI work time limit | 15 minutes |
| Single attachment / total evidence | 64 MiB / 128 MiB |
| Screenshots | 32, at most 10 MiB each |
| Interactive browser | Released after 10 idle minutes or 30 minutes in total |
| External work lease | 30-second heartbeat, expires after 90 seconds without renewal |
| Live view of each Run | One viewer at a time |

## 8. System components

| Component | Technology | Responsibility |
| --- | --- | --- |
| Web `apps/web` | React, TypeScript, Vite, nginx | SPA with a same-origin proxy for `/api` |
| Server `services/server` | Go modular monolith | API, permissions, queue, versions, conversations, MCP, attachments |
| Manager `services/manager` | Go | Runner, container lifecycle, masking |
| Worker `runtimes/worker` | Node.js, TypeScript, Playwright | Agent loop and test execution |
| External agent `runtimes/agent-bridge` | Node.js | Reference client for claiming work |
| Data | PostgreSQL, Flyway, persistent directories | State, queue, encrypted secrets, attachments |

When rebuilding the product, use these sources for details not covered here:

| Needed | Source |
| --- | --- |
| Tables, constraints and triggers | The Flyway files in `services/server/db/migration/` |
| All HTTP routes and access conditions | [Route index](contracts/http-routes.md) |
| Fields, error codes, WSS messages and development identities | [Platform contract](contracts/whippet-v1.md) |
| Arguments and limits of AI tools | `contracts/tools/registry.json` |
| Skill instructions and budgets | `runtimes/worker/skills/*/` |
| Environment variables | [Server](../../services/server/README.md#run), [Manager](../../services/manager/README.md#settings), [deployment](../../deploy/README.md) |

See the [architecture](architecture/design.md) for module boundaries and transactions.

## 9. Topic specifications

| Topic | Documents |
| --- | --- |
| Conversations, drafts, overview and failure evidence | [ai-workspace](../requirements/ai-workspace.md) · [screens and actions](../requirements/qa-workflow/qa-experience.md) (Chinese) |
| Module, Plan, Use Case, Harness, MCP | [usecase-agent-platform](../requirements/usecase-agent-platform.md) (Chinese) |
| Sources, execution location, credentials, accepting evidence | [agent-access](../requirements/agent-access/spec.md) (Chinese) · [contract](contracts/agent-access-v1.md) |
| Custom reports | [Specification](../requirements/custom-report/spec.md) (Chinese) · [contract](contracts/custom-report-v1.md) |
| Enterprise AI endpoint (off by default) | [Specification](../requirements/external-ai/spec.md) (Chinese) · [contract](contracts/external-ai-v1.md) · [integration](../../integrations/README.md) |
| Corgi (optional) | [Contract](contracts/corgi-consumer-sdk-v2.md) · [operations](guides/corgi-operations-runbook.md) |
| Reliability and performance | [Integrated acceptance](../requirements/acceptance-reliability/spec.md) · [AI performance](../requirements/ai-performance/spec.md) (Chinese) |

## 10. Acceptance

After a rebuild or major change, prove at least each of these:

1. **Main flow.** Go from a description to a published run with only two main decisions. After a reload, the same case continues without duplicate work.
2. **Reject a false pass.** When a product should cost 120 but costs 100, show the difference and refuse to publish. An old revision, a trial run alone, a missing report or a missing required re-check is also refused.
3. **Offline.** Authoring and validation work without Corgi. Published tests still run while the model is offline.
4. **Isolation.** Credentials, browsers and reports of another Workspace cannot be read. Sites that were not approved cannot be reached, also not from a manual script.
5. **Capacity.** With one slot, the second piece of work starts only after the first is released.
6. **Recovery.** Manager reconnects, lost replies, double clicks and cancel races never run work twice, and late results do not change a final state.
7. **Scope.** Guest-only sites need no account. Submitting a sign-in form alone does not count as signing in.
8. **Interface.** Matches [DESIGN.md](../../DESIGN.md#變更與驗收) (Chinese): shareable URLs, keyboard operation, no horizontal overflow from 320 to 1920px, WCAG 2.2 AA.

Full cases: [QA acceptance matrix](../requirements/qa-workflow/acceptance.md) and [access acceptance matrix](../requirements/agent-access/acceptance.md) (Chinese). See [Development and verification](guides/development.md) for how to run the checks.
