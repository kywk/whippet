# Whippet documentation

English | [繁體中文](README.zh-TW.md)

English versions of the guides, specification and contracts are in [docs/en](en), at the same paths as the Chinese ones. For READMEs, `README.md` is English and `README.zh-TW.md` is Chinese. Requirements, decision records and progress tracking are in Chinese only.

## Use

| Document | Contents |
| --- | --- |
| [User guide](en/guides/usage.md) | Sign in, set up a workspace, create, publish and run tests |
| [Live view](en/guides/live-view.md) | WebRTC, the JPEG fallback and network requirements |
| [MCP guide](en/guides/mcp-agent.md) | Use the workspace browser or claim authoring work from an AI tool |
| [Read-only inspection](en/guides/inspection-bridge.md) | Let an external system read results and request re-tests |

## Deploy and operate

| Document | Contents |
| --- | --- |
| [Deployment](../deploy/README.md) | Local startup, production Compose, subpaths, upgrade and rollback |
| [Manual release](en/deploy/release.md) | Preflight checks and release from a host |
| [Lab Masa offline deployment](../deploy/lab-masa/README.md) | Bundle, transfer and update an offline site |
| [External AI endpoint](en/deploy/interactive.md) | Turn on, limit and turn off user-delegated MCP |
| [Corgi operations](en/guides/corgi-operations-runbook.md) | Sources, subprojects, failures and reconciliation |
| [Server](../services/server/README.md), [Manager](../services/manager/README.md), [Worker](../runtimes/worker/README.md) | Settings, startup and checks of each component |

## Connect agents

| Document | Contents |
| --- | --- |
| [Agent sources and dispatch](en/architecture/agent-gateway.md) | Direct models, external agents and Corgi |
| [Worker skill setup](en/skills/whippet-worker/references/setup.md) | Install the skill for external agents |
| [Agent Bridge](../runtimes/agent-bridge/README.md) | Reference client for claiming work, with [sample messages](../contracts/samples/agent-bridge/README.md) |
| [Enterprise AI clients](../integrations/README.md) | Microsoft 365 Copilot and other MCP clients |

## Specification and contracts

| Document | Contents |
| --- | --- |
| [Product specification](en/SPEC.md), [glossary](en/GLOSSARY.md) | Behavior, states and terms |
| [Architecture](en/architecture/design.md) | Components, module boundaries and transactions |
| [Agent access](en/architecture/agent-access.md), [custom reports](en/architecture/custom-report.md), [external AI](en/architecture/external-ai.md), [Corgi SDK](en/architecture/corgi-consumer-sdk.md) | Topic designs |
| [Platform contract](en/contracts/whippet-v1.md), [HTTP routes](en/contracts/http-routes.md) | Fields, errors, messages and access conditions |
| [Agent access](en/contracts/agent-access-v1.md), [custom reports](en/contracts/custom-report-v1.md), [external AI](en/contracts/external-ai-v1.md), [Corgi SDK](en/contracts/corgi-consumer-sdk-v2.md) | Topic contracts |

## Contribute

| Document | Contents |
| --- | --- |
| [Development and verification](en/guides/development.md) | Environment, checks and rules for changes |
| [Golden tasks](../scripts/test/golden/README.md), [QA flow checks](../scripts/test/qa-workflow/README.md), [agent access checks](../scripts/test/agent-access/README.md), [external AI checks](../scripts/test/external-ai/README.md) | Acceptance tools |
| [CodeGraph](../scripts/codegraph/README.md) | Set up the code index |
| [Interface design](../DESIGN.md), [requirements](requirements), [decision records](adr), [progress](tracking/implementation.md), [image components](release/image-components.md) | Chinese documents |
