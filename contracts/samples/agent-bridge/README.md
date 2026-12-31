# Agent Bridge wire samples (owned by AA-05, used by AA-06 and AA-07)

English | [繁體中文](README.zh-TW.md)

B = `/api/agent/v1`, HTTPS only (HTTP is allowed for local tests). UTF-8 JSON, UTC RFC3339 times and UUIDs. Unknown fields and duplicate keys are rejected. The JSON files here are fixed samples, and the implementation (`services/server/internal/bridge`) decides the fields. If they differ, this file and the code are right. Report it to AA-05.

## Routes
| Method and path | Sample |
| --- | --- |
| POST B/pair (no Bearer) | pair.request / pair.response (201) |
| POST B/rotate | rotate.* |
| POST B/check-in | check-in.* |
| POST B/claim | claim.request, claim.response (200), claim.204.txt |
| POST B/attempts/{attemptId}/heartbeat | heartbeat.* |
| POST B/attempts/{attemptId}/tool | tool.request, tool.response, tool.unknown_result.response |
| POST B/attempts/{attemptId}/submit | submit.candidate.request, submit.evidence.request, submit.response |
| POST B/attempts/{attemptId}/release | release.* |
| POST B/reconcile | reconcile.* |
| Admin side (Web Session, AA-07) | admin-pairing.*, admin-instances.response, admin-revoke.* |

The credentials, probes and artifacts endpoints are not part of this batch (AA-05) and belong to later tasks.

## Authentication
- Only `POST B/pair` has no Bearer. It is verified with a one-time code (`code`).
- Every other B/* request uses `Authorization: Bearer <credential>`. The credential looks like `wbi1.<instanceId>.<secret>` and appears only once, in the pair or rotate response. The Server stores only sha256(secret). **Never put it in a URL, command line or log.**
- After `B/rotate` succeeds, the old credential stops working immediately. If the response is lost, an administrator must revoke the instance and pair it again.
- Revoked instance or wrong credential: 401 `invalid_identity`. Valid identity with revoked authorization, for example when the workspace grant was removed: 403 `grant_revoked`.

## Lease triple
`attemptId` (path) + `leaseId` + `generation` (body). The Bridge sends a heartbeat every `heartbeatSeconds` (30) seconds. A lease lasts `leaseSeconds` (90) seconds and changes to reconciling when it expires. Heartbeats cannot extend `deadlineAt`. If any part of the triple does not match, or the lease expired or was revoked → 409 `lease_stale`.

## Status codes
| Situation | HTTP | error.code |
| --- | --- | --- |
| Invalid input or unknown field | 400 | invalid_request |
| Wrong identity, or a code that is expired, used or wrong | 401 | invalid_identity |
| Access revoked or out of scope | 403 | grant_revoked / forbidden |
| Resource out of scope | 404 | not_found |
| Lease mismatch or expired | 409 | lease_stale |
| Same requestId, callId or submitId with different content | 409 | idempotency_conflict |
| Unknown side effect (reconcile first, do not resend blindly) | 409 | unknown_result |
| Pairing or redemption rate limit | 429 | rate_limited (with Retry-After) |
| Not enough capacity | 429 | capacity_busy (with Retry-After) |
| No work to claim | 204 | No body, `Retry-After` in seconds |

Error format: `{"error":{"code","message","traceId","retryable","reason"?,"params"?}}`.

## Idempotency
The key is `requestId` for claim, `callId` for tool and `submitId` for submit. The same key with the same body returns the original result (`replayed:true`) without repeating side effects. Different content returns 409 `idempotency_conflict`. A late submit (after cancelling or revoking) returns 409 `lease_stale` and does not replace the cancellation.

## Execution probes (AA-08)

- `probe-challenge.json` shows the shape of a `probes[]` element in `check-in.response.json`. The challenge is unpredictable, valid for 5 minutes, and bound to the instance, `environmentHash` and `scopeRevision`. It contains only the approved `rootId`, site origins, paths and markers, with no free commands or URLs.
- `probe-result.request.json` shows the body of `POST probes/{id}/result`. The Bridge produces it from a real Chromium and reports only facts: the browser version, directory booleans, and the final origin, status and marker presence of each site. It contains no directory listing or page content, and unknown fields return 400. The Server computes the conclusion itself from the policy.
- Errors: a wrong challenge returns 403 `forbidden` and does not use up the challenge. A challenge that was used or expired, or whose environment or scope changed, returns 409 `probe_stale`. Another party's instance returns 404.
