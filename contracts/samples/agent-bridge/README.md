# Agent Bridge wire 樣本（AA-05 持有，AA-06 / AA-07 依此開發）

B = `/api/agent/v1`，只接受 HTTPS（本機測試可 HTTP）。UTF-8 JSON、UTC RFC3339、UUID。拒絕未知欄位與重複鍵。本目錄 JSON 為固定樣本，欄位以實作（`services/server/internal/bridge`）為準；有出入以本檔與程式為準並回報 AA-05。

## 路由
| 方法與路徑 | 樣本 |
| --- | --- |
| POST B/pair（無 Bearer） | pair.request / pair.response（201） |
| POST B/rotate | rotate.* |
| POST B/check-in | check-in.* |
| POST B/claim | claim.request、claim.response（200）、claim.204.txt |
| POST B/attempts/{attemptId}/heartbeat | heartbeat.* |
| POST B/attempts/{attemptId}/tool | tool.request、tool.response、tool.unknown_result.response |
| POST B/attempts/{attemptId}/submit | submit.candidate.request、submit.evidence.request、submit.response |
| POST B/attempts/{attemptId}/release | release.* |
| POST B/reconcile | reconcile.* |
| 管理端（Web Session，AA-07） | admin-pairing.*、admin-instances.response、admin-revoke.* |

credentials、probes、artifacts 端點本批（AA-05）尚未實作，屬後續任務。

## 認證
- 只有 `POST B/pair` 不帶 Bearer，以一次性碼（`code`）驗證。
- 其餘 B/* 一律 `Authorization: Bearer <credential>`。credential 形如 `wbi1.<instanceId>.<secret>`，只在 pair／rotate 回應出現一次，Server 只存 sha256(secret)。**不得放 URL、命令列或日誌。**
- `B/rotate` 成功後舊 credential 立即失效；回應遺失則須由管理員撤銷並重新配對。
- 個體已撤銷或憑證不符：401 `invalid_identity`。身分有效但授權被撤（如工作區授權移除）：403 `grant_revoked`。

## 租約三元組
`attemptId`（路徑）+ `leaseId` + `generation`（body）。Bridge 每 `heartbeatSeconds`（30）秒 heartbeat，租約 `leaseSeconds`（90）秒，逾期轉 reconciling；心跳不能延長 `deadlineAt`。三元組任一不符或租約已逾期／已撤銷 → 409 `lease_stale`。

## 狀態碼
| 狀況 | HTTP | error.code |
| --- | --- | --- |
| 輸入錯誤／未知欄位 | 400 | invalid_request |
| 身分錯、碼過期／已兌換／錯誤 | 401 | invalid_identity |
| 已撤權、範圍外 | 403 | grant_revoked／forbidden |
| 範圍外資源 | 404 | not_found |
| 租約不符或已過期 | 409 | lease_stale |
| 同 requestId／callId／submitId 異內容 | 409 | idempotency_conflict |
| 副作用結果不明（先對帳，勿盲重送） | 409 | unknown_result |
| 配對／兌換限速 | 429 | rate_limited（含 Retry-After） |
| 容量不足 | 429 | capacity_busy（含 Retry-After） |
| 無件可領 | 204 | 無 body，含 `Retry-After` 秒數 |

錯誤格式：`{"error":{"code","message","traceId","retryable","reason"?}}`。

## 冪等
claim 以 `requestId`、tool 以 `callId`、submit 以 `submitId` 為鍵：同鍵同本文回原結果（`replayed:true`，不重跑副作用），異內容 409 `idempotency_conflict`。遲到（取消／撤銷後）的 submit 回 409 `lease_stale`，不覆蓋取消。
