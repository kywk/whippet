# Whippet 與 Corgi Go SDK v2 契約

Server 使用[Corgi Go SDK v0.1.0](https://github.com/kywk/corgi/tree/sdks/go/v0.1.0/sdks/go)。Gateway 位址包含部署前綴，省略 SDK 自動加入的 `/v1`。Server 以站台來源保存的 Workspace API Key 驗證。金鑰不進入任務、診斷或前端回應。

## 站台與工作區

| Whippet API | 請求與回應 |
| --- | --- |
| POST /api/admin/agent-sources/{sourceId}/diagnose | 站台管理權限。即時讀取母案與 JWKS，回 `{projectId,checkedAt,ok,checks:[{check,status,reason?}]}`。status 為 ok 或 failed。HTTP 200 仍須看 ok。 |
| GET /api/workspaces/{id}/corgi-link | 回 `{link:null}` 或工作區映射。link 包含 projectId、externalProjectId、status、revision、aliases 和最近核對時間。建立中可能尚無 projectId。 |
| POST /api/workspaces/{id}/corgi-link/reconcile | 管理工作區設定者送 `{requestId}`，回更新後的 link。 |
| POST /api/workspaces/{id}/corgi-link/archive | 同一權限送 `{requestId,projectId,reason}`。正式 ID 須符合工作區映射。永久封存後保留映射。 |

診斷以 Rudy Discover 逐頁核對母案的 workspace-setup 與 qa-author，再用 FetchJWKS 檢查 Ed25519 公鑰。子案獨立探索。aliases 每項為 `{name,available,reason?}`。只接受 `status=available`。暫停回報 `alias_paused`，未列出回報 `alias_not_published`，缺少狀態或值不明回報 `alias_status_unknown`。背景核對會重新探索未封存的子案。

契約基準為 Corgi `1f1e4f76588b2efd73f5cba9ca4ee2a244da7077`。清單與單筆查詢直接讀取 SDK 的 Agent.Status。

首次指派寫入建立意圖，以 `whippet-<工作區 UUID>` 為 externalProjectId。Rudy EnsureSubproject 先按 externalProjectId 查找，確認不存在才用原名及 Idempotency-Key 建案。回應遺失時先查回，未確認則由 Whippet 排程同鍵核對。子案必須符合母案、外部代號與原名。封存繼續使用官方 SDK。GetSubproject 讀取正式 ID 與狀態。ArchiveSubproject 使用剛讀到的遠端 revision，衝突時重新核對。link.revision 屬於 Whippet。

## A2A 1.0 HTTP+JSON

每次派工、查詢與取消均以正式子案 ID 和角色別名呼叫 GetAgent，限定同一 Gateway、部署前綴與子案。新送件前重新確認 `status=available`。暫停期間仍可查回或取消原任務。SendMessage 在 message 同層設定 `configuration.returnImmediately=true`，讓長任務先回傳識別碼。message 含穩定的 messageId、ROLE_USER 和單一 data part。回應取 task.id 和 contextId。以 GetTask 觀察 TASK_STATE_*，取消先保存意圖再呼叫 CancelTask。

429 可沿用 messageId 延後再試。預算拒絕可能只回 A2A 內部錯誤，沒有專屬原因碼。結果不明時只查件，無法確認時交人工對帳。`TASK_STATE_REJECTED` 是終態，不會自動重送。確認拒絕並由管理員查明原因、核對預算後，才能由使用者另開新任務取得新的 messageId。

完成任務只接受一個 Artifact，內含唯一的 part，且 `data` 必須為 JSON 物件。只從 Task metadata 的 `https://corgi.internal/ext/receipt/v1` 取得 JWS。Server 以 Gateway JWKS 在本機呼叫 VerifyReceipt，核對任務、簽章、回條欄位及 `artifacts[0].parts[0].data` 值本身的原始位元組 SHA-256。不得重新編碼、簽署外層陣列、把回條放在 Artifact，或以文字包裝 JSON。缺件、竄改或無法驗證均不套用。workspace-setup 只接受 proposal 物件，qa-author 只接受 candidate 物件。回條不授予工具、秘密、正式驗證或發佈權限。

## 長任務斷線恢復（WP-03）

正常首送維持原流程。啟用可恢復長任務前，以正式子案與別名的 Agent Card 驗證 `capabilities.extensions[]`。同一項須含 `uri=https://corgi.internal/ext/recovery/v1` 與 `params={"lookupByMessageId":true,"retention":"taskLifetime"}`。這項宣告只適用於本地 outbound。SDK 的 `GetTaskByMessageID` 會先驗能力，缺能力不得使用原鍵追查，也不能據此推定送件失敗。

- 無 taskId 時，沿用凍結的來源版本、子案、別名及原 messageId。對 Agent HTTP base 呼叫 `GET /v1/tasks?pageSize=1`，以 `A2A-Extensions` 指定上述 URI，`Corgi-Message-Id` 為原 messageId 的 UTF-8 位元組經無填補的 base64url 編碼。
- 回應須回顯該 extension，且 `Corgi-Lookup: found` 對應 `tasks` 恰一筆、`unknown` 對應空陣列。缺欄或不一致即拒絕。查件只回摘要。找回已完成的任務時，依 taskId 再取完整成果，核對 contextId 和終態，並沿用原始回條驗證。查無、已刪、查詢失敗都保留占用，僅補查至期限，仍無法確認則交人工對帳。
- 已知 taskId 可直接以 `POST /v1/tasks/{id}:subscribe` 及 JSON 本文 `{}` 續訂 SSE。事件僅作通知，斷線可依原 taskId 補查，結算以 GetTask 取得的任務與回條為準。

## 取消與回收 stop/v1

Server 以 go.mod 和 go.sum 固定正式 SDK。回條與停止證據讀取 agentId，既有進度、對帳輸入仍使用 nodeId。Gateway 與 Server 必須同步升級。

只使用原 Gateway 的 GetTask 回應。依[上游契約](https://github.com/kywk/corgi/blob/1f1e4f76588b2efd73f5cba9ca4ee2a244da7077/contracts/a2a.md#outbound-停止查證-stopv1)，Task.metadata 的 `https://corgi.internal/ext/stop/v1` 無離線簽章。使用 SDK ConfirmedStop 核對 TASK_STATE_CANCELED、Task.id、taskId、attemptId、agentId，以及正整數 UTC 毫秒 canceledAtMs ≤ stoppedAtMs ≤ releasedAtMs ≤ 現在。預期 taskId 來自已保存的派工，執行識別來自獨立可信紀錄。單獨的停止時間只供顯示。

Run 維持 cancelling，活動摘要可帶 error 原因碼。切換或重新指派受阻時回傳 HTTP 409 與 corgi_reconciliation_required。即使查證成功，仍須完成[人工對帳](../docs/guides/corgi-operations-runbook.md#取消與人工對帳)。
