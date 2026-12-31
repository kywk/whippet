# Whippet 與 Corgi Go SDK v2 契約

[English](../docs/en/contracts/corgi-consumer-sdk-v2.md) | 繁體中文

Server 使用 Rudy v0.2.0 與[Corgi Go SDK v0.1.0](https://github.com/kywk/corgi/tree/sdks/go/v0.1.0/sdks/go)。Gateway 位址包含部署前綴，省略 SDK 自動加入的 `/v1`。Server 以站台來源保存的 Workspace API Key 驗證。金鑰不進入任務、診斷或前端回應。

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

新派工由 Rudy Resolve 依正式子案 ID 與角色別名核對可用性、路由與名片。Send 再驗目錄、名片及業務契約，設定 `configuration.returnImmediately=true`，message 含固定 messageId、ROLE_USER 和單一 data part。任務以 taskId 識別。Whippet 不補件，新任務可不存 contextId，舊值原樣保留。既有任務依原來源版本、Gateway、子案與別名查件，不重新解析暫停的別名。以 Get 查件。Rudy 依任務的 `status.state` 產生 `a2a.state`，缺少狀態時不採用遠端 metadata 自填的同名欄位。先保存取消意圖與查件標記才呼叫 Cancel。取消結果不明時先 Get，確認任務仍未結束才對同一 taskId 再送取消。取消回應不作為停止證據。

自 Rudy v0.1.2 起，A2A 協定欄位重複或只有大小寫不同（例如 `parts` 與 `PARTS`）時，Rudy 回報 `InvalidResponse`，Whippet 不採用該回覆的成果。已確認的 taskId 仍可用於查件。送件後無法確認 taskId 時，只能依原 messageId 查回。這項欄位檢查不涵蓋 `data` 與 `metadata` 內的業務資料。

Rudy 回報 `not_sent` 時清除 Exposed，確定拒絕即結束，暫時失敗可沿用原 messageId 再試。明確拒絕的送件只有限流可依 RetryAfter 延後重試。送件結果不明時只查回，無法確認時交人工對帳。`TASK_STATE_REJECTED` 是終態，不自動重送。

本機契約或端點政策拒絕記為 `local_rejected`，Gateway 的一般拒絕記為 `gateway_rejected`。暫時未送出（`not_sent`）與驗簽金鑰暫缺（`receipt_keys_unavailable`）各自從 1 秒開始退避，連續失敗時倍增至 32 秒。沿用同一筆派工的 `retryStep`，原因改變或恢復正常時重設。若上游要求更久就依 RetryAfter 等待，原期限優先。到期時未送出的派工逾時結束，已受理的任務進入取消流程。

完成任務只接受一個 Artifact，內含唯一的 part，且 `data` 必須為 JSON 物件。只從 Task metadata 的 `https://corgi.internal/ext/receipt/v1` 取得 JWS。Rudy 以 Gateway JWKS 驗證回條，核對任務、簽章、回條欄位及 `artifacts[0].parts[0].data` 值本身的原始位元組 SHA-256。不得重新編碼、簽署外層陣列、把回條放在 Artifact，或以文字包裝 JSON。缺件、竄改或無法驗證均不套用。金鑰暫時無法取得時保留任務稍後再查。workspace-setup 只接受 proposal 物件，qa-author 只接受 candidate 物件。回條不授予工具、秘密、正式驗證或發佈權限。

## 長任務斷線恢復（WP-03）

Rudy Recover 直接依原目標及 messageId 查回，不重新讀取名片。Gateway 必須支援 `https://corgi.internal/ext/recovery/v1`。不支援或查回失敗均不能據此判定未受理。

- 無 taskId 時，沿用凍結的來源版本、子案、別名及原 messageId。對 Agent HTTP base 呼叫 `GET /v1/tasks?pageSize=1`，以 `A2A-Extensions` 指定上述 URI，`Corgi-Message-Id` 為原 messageId 的 UTF-8 位元組經無填補的 base64url 編碼。
- 回應須回顯該 extension，且 `Corgi-Lookup: found` 對應 `tasks` 恰一筆、`unknown` 對應空陣列。缺欄或不一致即拒絕。查件只回摘要。找回 taskId 即保存，依該 ID 查件及驗證完成回條。即使讀取成果失敗也保留已知 ID。查無、已刪、查詢失敗都保留占用，僅補查至期限，仍無法確認則交人工對帳。
- 已知 taskId 由 Rudy Subscribe 以 `POST /v1/tasks/{id}:subscribe` 及 JSON 本文 `{}` 續訂 SSE。事件僅作通知，斷線後依到期時間查原 taskId，結算以 GetTask 取得的任務與回條為準。

## 取消與回收 stop/v1

Server 以 go.mod 和 go.sum 固定正式 SDK。回條與停止證據讀取 agentId，既有進度、對帳輸入仍使用 nodeId。Gateway 與 Server 必須同步升級。

只使用原 Gateway 的 GetTask 回應。依[上游契約](https://github.com/kywk/corgi/blob/1f1e4f76588b2efd73f5cba9ca4ee2a244da7077/contracts/a2a.md#outbound-停止查證-stopv1)，Task.metadata 的 `https://corgi.internal/ext/stop/v1` 無離線簽章。使用 SDK ConfirmedStop 核對 TASK_STATE_CANCELED、Task.id、taskId、attemptId、agentId，以及正整數 UTC 毫秒 canceledAtMs ≤ stoppedAtMs ≤ releasedAtMs ≤ 現在。預期 taskId 來自已保存的派工，執行識別來自獨立可信紀錄。單獨的停止時間只供顯示。

Run 維持 cancelling，活動摘要可帶 error 原因碼。切換或重新指派受阻時回傳 HTTP 409 與 corgi_reconciliation_required。即使查證成功，仍須完成[人工對帳](../docs/guides/corgi-operations-runbook.md#取消與人工對帳)。
