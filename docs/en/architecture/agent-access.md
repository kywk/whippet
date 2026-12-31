# Agent access and delegated execution architecture

English | [繁體中文](../../architecture/agent-access.md)

[Requirements](../../requirements/agent-access/spec.md) (Chinese) · [Interface and errors](../contracts/agent-access-v1.md) · [Corgi check](../../requirements/agent-access/corgi.md) (Chinese) · [Tasks](../../requirements/agent-access/tickets/README.md) (Chinese)

This page describes the target design. It keeps the modular Go Server, PostgreSQL queue, Go Manager, Node Worker, TypeScript Bridge and React. New boundaries are first built inside the Server without another scheduling service. The names, time limits and tables below are starting values. If tests show that they must change, the owner of the shared contract updates them together.

## 1. Control and execution boundaries

```mermaid
flowchart LR
    subgraph platform[Whippet platform]
      U[Web and MCP interaction] -->|User or workspace Token| S[Server authorization and scheduling]
      S -->|Snapshots and receipts| P[(PostgreSQL)]
      S -->|Reports and files| F[(File storage)]
    end
    subgraph runtime[Execution environments]
      M[Manager and Worker] -->|Outbound WSS| S
      B[External Bridge] -->|Outbound HTTPS to claim and report| S
    end
    S -->|Approved model requests| L[OpenAI-compatible service]
    S -->|Official SDK| C[Corgi subproject]
    B -->|Local call| A[A2A or CLI host]
```

Arrows show who starts the connection. The Server only answers verified Bridge requests. The Corgi consumer, Corgi runners and Whippet instances are authorized separately. A pure model result cannot declare itself a trusted node. The browser connects to the tested site from the chosen execution environment.

| Boundary | Source location and responsibility |
| --- | --- |
| Administration and routing | A new internal/agentaccess manages sources, defaults, assignment, grants, probes and routes. httpapi checks identity and format, and server/assembly connects the parts |
| Tasks | author/service.go, message_requests.go, workspace_interviews.go, plan and testcase first bind the operation and role, then accept through a shared entry. run handles capacity, state, release and results. corgi/gateway_routing.go no longer guesses the engine from missing values |
| Managed | run/assignment_store.go only claims by an explicit execution path. browser/service.go and leases.go manage local seats. The Manager connects out, and Workers share the existing intent, scope, tool and output parsing |
| Direct | author/main.ts in the Worker chooses the model channel from the approved transport snapshot. It keeps the conversion of gateway-transport.ts. The Manager forwards requests bound to the attempt, and the Server adds provider authentication, enforces quotas and checks responses |
| External | mcp/task.go and author/external_claim_store.go check the local lease and no longer require a gateway_author_dispatches row in SQL. MCP Tokens, pairing credentials and single leases are not interchangeable |
| Corgi | internal/corgi wraps the official Go SDK. Node identity and resource loading reports stay separate. A local actor must not be treated as a remote principal |
| Evidence | Run intake, file storage and report access are shared. testcase, plan and author check publishing eligibility by evidence ID, and external tasks do not write versions directly |

## 2. Source and execution location are decided separately

```mermaid
flowchart TD
    In[Accept operation] --> Role{Does it need an Agent}
    Role -->|Yes| Route[Pin role and source version]
    Role -->|No| Stage[Look up the execution policy of this stage]
    Route --> Stage
    Stage -->|Text or planning only| Text[Allow approved models and tools only]
    Stage -->|Managed| Local[Get a Manager seat]
    Stage -->|Delegated| Gate{Instance, site, directory and grants all valid}
    Gate -->|Yes| Remote[Get a lease on the chosen instance]
    Gate -->|No| Stop[Explain why and stop]
```

A normal Run pins a published bundle. A managed Run gets no model quota, and a delegated Run is bound to the QA instance of that workspace. Settings interviews and sign-in checks use the settings role. Other authoring, repair, Modules, Use Cases, formal validation and Runs use the execution policy of QA. Text authoring, remote authoring with a managed browser and remote authoring with a local browser are counted separately. When remote work uses a Whippet browser, it also takes a managed seat. The number of Bridge connections is not Manager capacity.

The accepting transaction locks the workspace and related revisions, and checks the person or Token, source, role, Skill, site, account, budget and target version again. It writes the Run, route snapshot and event to send, then commits. Until sites of a new workspace are confirmed, only text interviews are allowed. Outside the transaction, a single claimant sends the task. Every tool call, secret, submission and publication keeps the pinned limits and checks current permissions again. A wider policy does not extend running work. Changing a default only affects new workspaces, changing an assignment only affects new tasks, and revoking access stops existing work.

## 3. Persistence and consistency

Existing workspaces, runs, attempts, external_author_claims, files, users and memberships are reused. The table is a logical data model. Whatever fits existing columns must not get a second source of truth. All workspace foreign keys are limited by workspace_id, and relation columns are indexed. Sensitive values are only stored as encrypted references, and all times use the database UTC clock.

| Relation | Key data and invariants |
| --- | --- |
| agent_sources / source_versions | scope, owner_workspace, kind, enabled, revision, endpoint, protocol, model, credential_ref, policy. A shared source has no owner. Versions cannot be overwritten, and key rotation is recorded separately |
| source_grants / role_defaults / role_assignments | A grant binds source, workspace and role. The site has one default per role, and each workspace at most one current assignment per role. expectedRevision prevents overwriting |
| agent_instances / pairing_codes | Source, instance, public verification material, credential generation, capability summary, capacity, last_seen and revocation time. Only the digest of a pairing code is stored, and a transaction lock allows one redemption |
| execution_policies / probes | Workspace, instance, environment digest, directory settings, site scope version, stage, account grant version, sign-in mode and re-check requirement. A probe also has a challenge, result and expiry, and cannot be reused in another environment |
| corgi_links | One row per workspace: source Client, parent project, externalProjectId, original creation data and idempotency key, actual subproject, state and revision. Parent project and external ID are unique, and one subproject cannot belong to two workspaces |
| dispatches / attempts | The single route snapshot of a run, request digest, transport state, subproject alias and remote ID. Each Run has at most one active attempt, and the lease generation increases. A partial unique index and row locks prevent double claims |
| delivery_receipts / audit | Unique by verified principal, workspace, action and idempotency key, with the request digest, result reference and error. Pairing, permissions, checks, credential delivery, tools, cancellation, acceptance and publishing are recorded, without secrets |
| execution_evidence | One final evidence list per formal attempt, with the script, bundle, role and environment digests, file hashes, verdict and reason if invalid. Failed records are kept |

V1 creates this final structure directly. It removes the unconditional foreign key writes to dev-workspace-admin and dev-qa, and an isolated fixture provides test identities. Later structure is added by new migrations. Server startup and health checks compare every successful record and build checksum. Automatic repair or clean is not allowed.

## 4. Bridge pairing, probes and tasks

```mermaid
sequenceDiagram
    actor Admin as Administrator
    participant S as Whippet
    participant B as External Bridge
    participant E as Execution host
    Admin->>S: Choose source, workspace and roles, issue a pairing code
    B->>S: Redeem the one-time code and bind the instance
    S-->>B: Own credential and allowed scope
    B->>S: Check in with versions, Skills and capacity
    S-->>B: Send the probe challenge and approved scope
    B->>E: Start the browser, check directories and sites
    B->>S: Return the challenge result and environment digest
    B->>S: Claim assigned work
    alt Authorized and has capacity
        S-->>B: Timed lease and pinned task
        B->>E: Run the local CLI or call A2A
        B->>S: Heartbeat, submit result and confirm release
    else No work to claim
        S-->>B: Wait, or the reason for rejection
    end
```

The Bridge keeps a private journal. It saves requestId, attempt, the remote task and context and undelivered submissions before it sends a request. A restart only resumes reconciliation and repeats submissions with the same content. A2A connects with the Agent Card, path and credential approved on the host, and maps tasks, cancellation, final states and attachments back to the original lease. The CLI only allows executables and argument templates registered at installation and passes structured work over stdin. Model output must never be built into a shell command. MCP interaction keeps using the existing workspace Token path.

## 5. Subproject initialization

```mermaid
sequenceDiagram
    participant W as Whippet
    participant G as Corgi SDK and Gateway
    actor A as Corgi administrator
    W->>G: ListAgents of the parent project and FetchJWKS
    A->>G: Publish role aliases and grant subproject creation
    W->>W: First assignment records the intent to create
    W->>G: CreateSubproject with the original idempotency key
    alt Response lost
        W->>G: Look up by parent project and externalProjectId
    end
    G-->>W: Actual subproject ID, waiting for setup
    A->>G: Preview, set up the local Agent and enable it
    W->>G: GetSubproject and ListAgents
    G-->>W: Subproject state and available aliases
    W->>G: Rudy Resolve, then Send with a fixed messageId
    G-->>W: taskId and state
    W->>G: If the response is lost, Recover with the original messageId
    W->>G: Get or Cancel by taskId
    W->>W: Verify receipt/v1 on completion
```

## 6. Interruptions and release

```mermaid
stateDiagram-v2
    [*] --> Queued
    Queued --> Leased: Atomic claim
    Queued --> Cancelled: Cancelled or expired before dispatch
    Leased --> Running: Start confirmed
    Leased --> Reconciling: Response unknown
    Running --> Collecting: Final state received
    Running --> Cancelling: Access revoked or cancelled
    Running --> Reconciling: Disconnected or heartbeat expired
    Cancelling --> Collecting: Stopped
    Cancelling --> Reconciling: State unknown
    Reconciling --> Running: Original lease still valid, not cancelled
    Reconciling --> Collecting: Original final state checked, or terminated
    Collecting --> Closed: Evidence settled and released
    Closed --> [*]
    Cancelled --> [*]
```

This diagram shows dispatch states. The public Run states stay the same, and phase is stored separately. Closed is succeeded, failed, cancelled or timed_out. Cancellation records the intent first, and a success that arrives later cannot reverse it. Work not sent yet can be cancelled. Work sent without a response goes to reconciliation and must not be treated as not sent. A lost connection isolates the instance and unconfirmed seats, and no new grants are made. If termination cannot be proven, it is shown for manual handling. An administrator confirms that the old process stopped or the environment was destroyed, records the evidence, then releases it. A release receipt can only be settled once.

## 7. Accepting formal evidence

```mermaid
flowchart TD
    E[Receive result] --> K{Lease for this formal validation}
    K -->|No| D[Trial run or candidate]
    K -->|Yes| V{Identity, version, assertions and files all match}
    V -->|No| F[Reject and record the reason]
    V -->|Yes| R{Validation passed}
    R -->|No| Fail[Save the failure report]
    R -->|Yes| P{Managed re-check required}
    P -->|Yes| M[Managed re-check with the same version]
    M -->|Failed| Fail
    M -->|Cannot run| Hold[Wait for the re-check, publishing blocked]
    M -->|Passed| A[Check current version and summary, then publish by a person]
    P -->|No| A
```

Before a formal run, the candidate and its references are sealed, and a separate validation task bound to their digest is issued. An earlier trial run from authoring cannot be promoted later. A collector on the runner produces the report. Whippet parses it and compares the set of tests, actual assertions and trusted execution identity. A hash shows that content is identical. It cannot show that an external host did not forge the result. Accepting delegated evidence means that the administrator trusts that instance. If independent validation is needed, a managed re-check is mandatory. The result of a published Run cannot replace validation for publishing a draft.
