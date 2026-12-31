# Whippet

English | [繁體中文](../../GLOSSARY.md)

Whippet separates testing work by workspace and manages authoring, script validation and publishing by people.

## Agents and tasks

**Business role**
A set of testing duties taken on by an agent, such as workspace setup or QA authoring. The same role can be filled by different agents in different **Whippet workspaces**.

**Access method**
The way Whippet delegates work: using a model directly, letting an **external agent** claim it, or dispatching it through **Corgi**.

**Site-wide agent**
An agent created by a site administrator that several **Whippet workspaces** can be authorized to use.

**Workspace agent**
An agent created by an approved workspace administrator, for use in that **Whippet workspace** only.

**Role assignment**
Choosing which agent fills a **business role** in a specific **Whippet workspace**.

**External agent**
An agent that its operator manages and that connects to Whippet to take on work. It uses its own model, and uses workspace tools within the approved scope.

**Claim**
An **external agent** obtaining a specific piece of work and the time-limited right to run it. Connecting or listing the available tools is not a claim.

**Shared step**
A reusable step that several tests can reference. It is published as a fixed version after validation. The interface always says shared step, while code and contracts say Module.
_Avoid_: showing Module in the interface

**Managed execution**
A Worker managed by Whippet starts the browser and runs Playwright.

**Delegated execution**
An agent authorized by an administrator operates the tested site and runs Playwright in its own environment. A **role assignment** alone does not grant this.

**Test account**
An identity that a specific **Whippet workspace** uses to verify sign-in and business flows on a specified tested site. It is separate from the operator's **platform account**.

**Trial run**
A test run made to write or repair a script. A successful trial run still needs **formal validation**.

**Formal validation**
An end-to-end test run that decides whether a specific revision can be published. The evidence can come from **managed execution** or authorized **delegated execution**.

**Managed re-check**
A second **formal validation** of the same delegated revision, run by Whippet because the workspace requires it.

## Corgi integration

**Published alias**
The dispatch name that Corgi publishes. It can point to a single agent or a group of agents. The same alias can have different targets in different projects.

**Consumer**
A service that is authorized to delegate work by **published alias** and receive the results. Whippet delegates work on behalf of the users in a workspace.

**Execution node**
A service that registers its capabilities with Corgi, takes on work and reports results. Whippet can be both a **consumer** and an **execution node**.

**Service principal**
The service identity that Corgi recognizes. It can represent several workspace operators, and stays the same service when credentials in the same lineage are rotated.

**Result receipt**
A receipt/v1 JWS issued by Corgi. Whippet uses JWKS to check the task, execution node and output digest. Having a receipt does not mean that the work was released or may be published.

## Workspaces and Corgi

**Corgi**
An optional Agent Gateway for Whippet. It manages published aliases, subprojects and A2A dispatch.
_Avoid_: "科技", "科基"

**Whippet workspace**
The management scope for a set of tested sites, cases, test accounts and member permissions.

**Corgi workspace**
The scope in which **Corgi** manages projects and service access. One Corgi workspace can hold several projects.

**Parent project**
An existing **Corgi** project that Whippet selects in advance as the source for creating each **subproject**.

**Subproject**
A Corgi project derived from the **parent project** and dedicated to one **Whippet workspace**. Each workspace that uses **Corgi** has its own. Each subproject discovers its available published aliases on its own.

**Workspace mapping**
The link that Whippet keeps between the parent project, the external workspace key and the final subproject ID.

## Platform access

**Sign-in group**
The directory members who may sign in to Whippet. Their site and workspace permissions are assigned separately.

**Platform account**
The identity an operator uses to sign in to Whippet, separate from the accounts that test scripts use on the tested sites.

## English names

The English interface uses these names. Do not create synonyms.

| Chinese | English |
| --- | --- |
| "工作區" | Workspace |
| "共用步驟" | Shared step |
| "草稿" | Draft |
| "候選" | Candidate |
| "試跑" | Trial run |
| "正式驗證" | Formal validation |
| "受管複驗" | Managed re-check |
| "驗收摘要" | Acceptance summary |
| "發佈" | Publish |
| "正式執行" | Published run |
| "監看" | Live view |
| "全站管理" | Site admin |
| "Agent 來源" | Agent source |
| "個體" | Instance |
| "配對碼" | Pairing code |
| "母專案／子專案" | Parent project / Subproject |
