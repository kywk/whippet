# Whippet architecture and protocols

English | [繁體中文](../../architecture/design.md)

Enterprise AI uses the [external interactive endpoint](external-ai.md) with the user's own identity. The endpoint is off by default. The Server handles reads and proposals, while confirming and publishing stay in the Web app. See the [deployment manual](../deploy/interactive.md) for setup and rollback.

[Agent access and delegated execution](agent-access.md) is the integrated design for the three kinds of sources and the Corgi Go SDK v2. See also [Sources and dispatch](agent-gateway.md).

[QA test flow](../../architecture/qa-workflow.md) (Chinese) explains asynchronous acceptance, reconciliation and recovery. The [platform contract](../contracts/whippet-v1.md) decides the interfaces. The [implementation plan](../../tracking/implementation.md) (Chinese) covers implementation and acceptance.

## Execution boundaries

A workspace assigns a source to each role. Corgi is optional and receives work through [subprojects and A2A](corgi-consumer-sdk.md). Managed Managers take published Runs, retests, inspections and sign-in verification from the PostgreSQL queue.

The Web app manages Workspaces, Tests, Modules, Plans and versions through the Server HTTP API. The Server stores permissions, fixed task snapshots, attempts, and validation and publish results in PostgreSQL. The Manager opens a WSS connection to the Server, starts Docker Workers, uploads attachments, and frees the slot after the container is released.

## Editing and publishing

Each Test can have only one active editing session. A candidate is bound to its revision, site scope, roles and validation result. When a person confirms, the Server checks the successful report and the current revision in one transaction and creates an immutable version.

## Live view

The Worker captures the browser picture, and the Server and Manager negotiate the connection. Each Run has one viewer at a time, who can only watch. If WebRTC cannot connect, the Server relays JPEG over WebSocket. Closing the live view does not affect the test. See [Live view](../guides/live-view.md) for networking, TURN and both paths.

[Whippet communication contract](../contracts/whippet-v1.md) · [Dispatch and reconciliation](agent-gateway.md) · [Custom reports](custom-report.md)

### Site and secret boundaries

The Server fixes the targets, dependencies, exclusions and role references that the Workspace has confirmed. Regular tests, Module Harnesses and Use Cases share the same execution boundary. When the scope is reduced, tasks that use a revoked scope are stopped. Sources written by engineers keep their own audit and validation records.

The Worker installs IPv4 and IPv6 outbound rules in its own Linux Docker network namespace and runs Playwright scripts under a less privileged UID. That UID can only connect to the HTTP proxy in the same container. The proxy connects only after checking the origin against the snapshot, and returns redirects to the client to be checked again. The controlled Chromium also checks navigation, popups, subresources and WebSockets against their dependency purpose. Scripts can reach approved origins through the proxy. Live view of a test switches to JPEG because the isolated network has no outbound WebRTC. If isolation cannot be set up, the script does not run.

The Server uses a separate Responses request without tools to decide whether the latest message is about testing. The classification input contains only the text of this turn and the two most recent messages, with a size limit. If the message is rejected or cannot be decided, no author work is queued. If it passes, this is recorded on the Run. Web pages, scripts, reports, tool output and old conversations are all treated as data during authoring. New Workspace scope and publishing are still authorized through the existing confirmation by a person.

Secrets use AEAD, TLS and role references. The Worker offers sign-in over a Unix socket bound to the attempt, and the model only gets the action status and a redacted page from the sign-in tool. Reports keep the necessary evidence, and live view pauses while sensitive data is entered.

## Server module boundaries

Confirmed on 2026-12-11. STC-9 (task cards 12–24) split the Server along this section: `internal/core` is the shared core, each domain is in `internal/<domain>`, HTTP is in `internal/httpapi`, and `internal/server` keeps only startup assembly and the WSS Engine. [Symbol and file mapping, and calls between groups](../../architecture/server-modules-draft.md) (Chinese)

### Packages and public entry points

The table lists suggested service operations and the store operations they use. The method names illustrate the boundary. The caller defines the store interface, and the SQL implementation lives in the package that owns the data. Several stores can share one connection pool.

| Package | Service duties and typical operations | Typical store operations |
| --- | --- | --- |
| access | Validates administrator sessions, Agent Tokens and roles. AuthorizeAgentToken, SetWorkspaceMember | FindToken, LockMembership, SaveRole. access/audit provides Append in the same transaction |
| workspace | Maintains scope, archiving, test accounts, sign-in and secrets. Archive, ResolveCredentials | LockWorkspace, LoadAccount, SaveArchiveStatus |
| testcase | Tests, modules, editing sessions, draft revisions and versions. SaveDraft, ValidateDraft, Publish | LockDraft, CheckRevision, InsertVersion |
| run | Runs published Runs, retests and inspections, and receives events, results and Artifacts. CreateRun, Complete, ListArtifacts | InsertRun, LockAttempt, SaveResult, SaveArtifact |
| plan | Orders, retries, composes and publishes Use Case stages. ConfirmPlan, RetryPlanStage, PublishPlan | LockPlan, LoadPinnedModules, UpdateStage |
| author | Conversation intent, snapshots, output validation, continuation and external claims. CreateAuthor, ContinueAuthor, SubmitExternalAuthor | AppendTurn, LockClaim, SaveSubmission |
| corgi | Wraps the Go SDK v2, parent project diagnosis, subproject mapping, A2A dispatch and receipt verification | corgi_links, dispatch_attempts |
| browser | Interactive leases, credential authorization and call deduplication. OpenBrowserLease, ReserveBrowserCall, CloseBrowserLease | LockLease, FindRequest, SaveCall |
| node | Manager registration, WSS sessions, heartbeats, occupancy and Workspace assignment. Attach, Claim, ReleaseSlots | LockCapacity, ReadAssignments, ReserveSlot |
| customreport | Previews, validates and adopts custom reports. Preview, Decide, ForPublication | LoadEvidence, SavePreview, LockDecision |
| mcp | Passes authorized interactive tools and claim requests to the domain services. ListTools, CallTool | Reads the tool registry. The matching domain store manages leases, submissions and resend records |
| httpapi, server | The first handles routing, input parsing, authorization entry and responses. The second handles startup, schema checks and dependency assembly | Startup only needs Ping and CheckSchemaVersion |

### Calls between domains and transactions

- **Publishing a Plan.** The index shows 55 calls from Plan to testcase. The plan service opens the transaction, locks the Plan state, then publishes the pinned modules and the composed version through a version interface defined by the caller. The Plan is updated in the same transaction. A revision conflict on the way rolls everything back.
- **Authoring and validation.** author gets the snapshot of the given Workspace through ScopeReader of workspace and DraftReader of testcase. The source routing service writes the dispatch record in the transaction that creates the Run. Network calls to Corgi happen after the commit, and retries keep the dispatch ID. Results are deduplicated by attempt and submission ID before the draft or Plan operation completes. Callbacks connected in the assembly layer keep corgi and author from importing each other.
- **Nodes and execution.** A local Claim uses the capacity decision and locks of node. Reserving the slot and binding the attempt succeed or fail together. run owns the execution state, and node owns the connection epoch, capacity and occupancy. For sign-in verification, workspace provides the role and scope, and run puts it in the pure Playwright queue.
- **Interactive leases.** MCP takes the Workspace and Token identity from the validated Token. browser checks the owner, lease and request ID in one transaction, reserves the call, then sends the browser request. Access across Workspaces or Tokens returns 404 as the contract states. customreport reads the evidence of a given Run only through EvidenceReader, and testcase checks the adopted result in the publish transaction.
- For one use case, the outermost service decides the commit. For operations across domains, the assembly layer provides narrow interfaces bound to the same transaction, and each store only runs its own SQL. HTTP, MCP and WSS get the services they need and share domain authorization and deduplication checks. HTTP handlers have no DB access, and the WSS Engine holds no global Store.
