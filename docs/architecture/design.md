# Whippet 架構與協定

## 執行邊界

對話撰稿與撰稿後驗證、外部 MCP 接單及 MCP 互動瀏覽器由 Corgi 派工。Workspace 缺少 Project、有效 Key 或對應目標時，入口回覆 `gateway_unavailable`。正式 Run、retest、inspection 與登入驗證由受管 Manager 從 PostgreSQL 佇列領取。兩種工作共用 Manager 的實體容量與占用計算。

Web 經 Server HTTP API 管理 Workspace、Test、Module、Plan 與版本。Server 在 PostgreSQL 保存權限、固定的任務快照、attempt、驗證與發佈結果。Manager 主動建立 WSS，啟動 Docker Worker 並上傳附件，回收容器後釋放名額。

## 編輯與發佈

每個 Test 同時只允許一個作用中的編輯週期。候選稿綁定 revision、網站範圍、角色與驗證結果。人工確認時由 Server 在同一交易核對成功報告與目前 revision，建立不可變版本。

## 即時畫面

Worker 擷取瀏覽器畫面 → 媒體傳輸元件 → 前端；Server／Manager 提供 session 與 signaling。
WebRTC 作主要方向，預留 TURN；受限環境可用 WSS 畫面轉送備援。控制連線可用不代表媒體連線可用。
先以可替換 LiveView 介面串出畫面；套件由執行 Agent 在功能實作時選擇，不設獨立長期研究階段。
只讀、不要求音訊／滑鼠鍵盤接管。無人觀看可停止串流；觀看中斷不影響測試。WebRTC 未完成時明列狀態，備援不能被回報成 WebRTC 已驗證。

[Whippet 通訊契約](../../contracts/whippet-v1.md) · [派工與對帳](agent-gateway.md) · [客製報告](custom-report.md)

### 網站與機密邊界

Server 固定 Workspace 已確認 targets、dependencies、排除項目及角色引用。一般測試、Module Harness 與 Use Case 使用相同執行邊界。範圍縮減時終止使用已撤銷範圍的任務。工程師來源保留獨立的稽核與驗證記錄。

Worker 在自己的 Linux Docker 網路命名空間安裝 IPv4／IPv6 出站規則，並以降權 UID 執行 Playwright 腳本。該 UID 的連線只能送往同容器內的 HTTP 代理。代理核對快照中的 origin 後才連線，轉址交回用戶端重新核對。受控 Chromium 另外檢查導覽、popup、子資源及 WebSocket 的相依用途。腳本可用代理連線至核准的 origin，測試監看會切至 JPEG，補足隔離網路無 WebRTC 出站的情況。隔離初始化失敗時停止腳本。

Server 使用獨立、無工具的 Responses 請求判斷最新對話是否與測試相關。分類輸入只含當輪文字與最近兩則有界對話。拒絕或無法判定時不排入 author，通過時記錄至 Run。網頁、腳本、報告、工具輸出及舊對話在作者流程中皆視為資料。Workspace 新範圍與發佈仍由既有人工確認流程授權。

機密使用 AEAD、TLS 及角色引用。Worker 以 attempt 綁定的 Unix socket 提供登入，模型從登入工具取得操作狀態與去敏頁面。報告保留必要驗證證據，敏感輸入期間暫停監看。
