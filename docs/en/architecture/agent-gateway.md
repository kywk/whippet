# Agent sources and dispatch

English | [繁體中文](../../architecture/agent-gateway.md)

A workspace chooses a direct model, an external agent or Corgi for each role. Whippet checks source grants and browser permissions separately. Published runs and local validation use the Manager and Workers. If Corgi is unreachable, only dispatches that use that source are affected.

- [Sources, Bridge and dispatch states](agent-access.md)
- [Corgi subprojects and A2A reconciliation](corgi-consumer-sdk.md)
- [Interface and data formats](../contracts/agent-access-v1.md)
