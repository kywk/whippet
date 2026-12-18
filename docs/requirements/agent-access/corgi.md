# Corgi 子案改接與上游驗證

[規格 R4](spec.md) · [AA-04](tickets/aa-04.md) · [AA-12](tickets/aa-12.md) · [AA-13](tickets/aa-13.md)

以 Corgi b5e5892 為查核基準。一般專案與子案共用依原需求名查詢及取消的 SDK 實作，惠比特仍限定由原子案執行。上游路徑相對於 ~/workspace/corgi，先讀 docs/guides/subproject-consumer.md、docs/guides/consumer-integration.md、sdks/go/README.md、contracts/http-v1.md。若 SHA 變動，重比介面與測例，不能假定公共模組已發布。

## 管理及執行流程

1. 建置鎖定 Gateway 相同 SHA 的 github.com/whippet/corgi/sdks/go 及產物摘要。本機用隔離 workspace，CI 明確簽出指定提交或取內部固定版本，不提交個人路徑。用 Go 1.25 以上運行含子案的測試，確認不是 no tests to run。
2. 母案使用 Workspace API Key、Access Client 及 Manifest 1.0，Validate → Plan → Register 或 Connect auto。宣告 workspace-setup、qa-author 與 whippet 命名空間下的八份技能，核對 namespace、requestAgent、registerSkill、discover、invoke、read 與必要的取消權。註冊與執行 Key 可分開，須共用預期 Access Client，不能用另一譜系接管原任務。建立權另由母案管理員開放。
3. 從已握手母案取得 p.Subprojects()。只做管理時可用 NewSubprojectClient 選單一 discover 母案。連線 context 跟服務生命週期，避免 HTTP 請求結束使所有子案離線。建立請求先入庫，以 whippet- 加工作區 UUID 為 externalProjectId，保存原名稱、母案與冪等鍵。CreateSubproject 成功 201，原鍵原文重播 200。結果未知先 Subproject 精查並核對正式 ID。403 無權、404 不可見、409 衝突或超限需處理原因，429 依 Retry-After 沿用原鍵。
4. 新案 PENDING_CONFIGURATION。繼承建立者已核准的需求及必要技能，當地管理員預覽後配置並啟用各個 Agent 發布，限 require-online。禁止 child Manifest、Group 及母案代送。列表以 SubprojectStatuses 每批最多 100 案查詢。執行才 Open，以 Status 檢查該需求。PARTIALLY_AVAILABLE 限已可用項，AVAILABLE 仍重驗權限。UNAVAILABLE、SUSPENDED、ARCHIVED 阻擋新件。Refresh 更新修訂，最後一個參照 Close 釋放心跳。
5. child.Invoke 傳需求名稱、穩定 messageId 與一個符合核准 Schema 的物件。SDK 帶入配給 ID 及版號，不自動重送。保存來源身分、正式子案、需求、可驗證的實際配給、contextId、taskId 及成果關聯。不可將送件前讀到的狀態當成已證實的執行版本。原生狀態與 A2A 狀態分開轉換。移轉完成後重新配置，不沿用舊對話。
6. task_budget_exhausted 與 task_price_unavailable 原生分別回 409 與 403，A2A 依 details.reason 區分。保留 traceId，不換 Key、不停整條連線。不可重複加總母子用量。執行時依原 actor、租約與角色重驗，不能把 Corgi principal 當成 Whippet 使用者。

## SP85 執行與對帳

- 派工前及採用成果前核對角色、授權、來源版本及子案。以原需求名及 taskId 查回，來源版本變更時停止，禁止改用新金鑰。若未取得 taskId 且送件結果不明，保留原 messageId 等待人工對帳。只自動續送尚未送出或收到 429 且已到重試時間的任務。
- 使用既有 Run 取消操作。Server 持久化取消意圖後呼叫 SDK，持續觀察 cancelling。保留遠端原生終態，取消後不寫入晚到草稿。403、404、409 保留拒絕原因與可用的 traceId，停止自動操作。
- 零工具快照沿用意圖審查及外部提交驗證。workspace-setup 的 proposal、qa-author 的 candidate 各包一份完整提交物件。只採用 completed 且通過業務驗證的成果。input_required、auth_required 等待合法處理。未啟用工具回填、回條採認或秘密交付。節點、attempt 與結果摘要只作對帳。
- 管理台送入來源密鑰需要 Server 的 TLS 連線或同機回環。部署時設定 TLS_CERT_FILE、TLS_KEY_FILE 及 WHIPPET_SECRET_MASTER_KEY_FILE，Web 上游使用 HTTPS 並掛載信任根。

## 必做實證

| 介面 | 上游查核位置 | 放行證據與缺口處置 |
| --- | --- | --- |
| 自訂 Skill | internal/gateway/subproject_bindings.go、registration_closure.go | 透過正常管理入口證明母案核准、子案當地資源同摘要且可引用、實際節點載入正確主文和 references。缺當地資源需 Corgi 提供受管引用途徑，不在子案註冊 |
| 原生任務查取消 | sdks/go/subproject_runtime.go、agent.go、examples/subproject/go/main.go | 使用需求名不同於發布別名，驗原生送件後查詢、重啟、取消、回應遺失與歷史讀權。使用 Subproject.GetTask／CancelTask，禁止猜測發布別名 |
| 工具授權 | internal/gateway/child_runtime_test.go | 子案拒絕工具核銷、資源租約及 agents 目錄。受管瀏覽器由 Whippet 自管。必須使用 Corgi grant 的任務直到上游提供合法核銷前阻擋相依工具，不得假造已核銷 |
| 執行身分 | contracts/worker-mcp-v1.md、agent-resource-runtime-v2.md | 核對 node 身分、工作區、attempt、實際資源、output_required 與 output 回條。未提供可信個體映射、秘密通道或正式證據時，只允許已證明的能力 |

上游交接須列 SHA、最小重現請求、預期與實際行為、阻擋哪些操作、去識別 traceId 及需補的 SDK 方法。上游開發另行協調，本專案不得手寫旁路或默認成功。
