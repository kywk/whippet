# Corgi 單軌架構

對話撰稿與撰稿後驗證、外部 MCP 接單及 MCP 互動瀏覽器由 Corgi 派工。Workspace 缺少 Project、有效 Key 或對應目標時，入口回覆 `gateway_unavailable`。正式 Run、retest、inspection 與登入驗證由受管 Manager 從 PostgreSQL 佇列領取。兩種工作共用 Manager 的實體容量與占用計算。

## 接單預約復原

一般 MCP 接單會先在 Whippet 保存預約。若 Server 在取得遠端結果前重啟，同一 Token 可用新的 requestId 恢復未回覆的預約。Whippet 向 Gateway 重送原冪等鍵，取得任務後記錄回覆所用的 requestId；重播指向同一個 Run、attempt 與租約。已收件但仍排隊的任務也依最後查核時間分批對帳，使 Gateway 端取消能回寫 Whippet。

## 公司 Agent 撰稿快照

Whippet 核對 Corgi Assignment 的任務、Workspace、身分及租約後，在首次綁定撰稿 attempt 時保存公司設定及來源摘要。重送與重連沿用同一份快照。相同租約若回傳不同來源，Whippet 拒絕該次操作並對帳回收。瀏覽器驗證與互動瀏覽器租約使用各自既有的設定。

- 受管撰稿沿 `Assignment.Author` 傳送 `companyAgent`，包含 `id`、`harness`、`domainInstructions`。內建、Vercel、Pi 共用 Whippet 的提示與工具守衛。公司指引須遵守 Whippet 規則、已固定的 Skill 與當前授權意圖。
- Skill ID 逐字對應 Whippet 已打包的 Skill。明確清單須包含當次主 Skill 與必備輔助 Skill，例如 `test-author` 搭配 `playwright-authoring`。已核准的 `usecase-healer` 可用於 Test、Module 撰稿，`catalog-reuse` 可用於 Use Case 規劃。其他已知 ID 保留給其對應工作，未知 ID 及缺少必備項目以 `skill_unavailable` 拒絕。新增輔助 Skill 沿用既有工具、預算及模型限制，並按 ID 排序後固定內容雜湊。

- 自管 MCP 的 `task_claim` 和 `author_start` 回傳相同 `author.companyAgent` 與 Skill pins。存在打包內容時，`contextBundle.skillContents` 提供各 Skill 的 `main` 與 `references`，可比對 pins 的 SHA-256。已連接工具取 Whippet 允許項目與 Corgi 指派工具的交集，呼叫仍須核對 Token、範圍、租約、額度與 Gateway 核銷。回覆採用各入口既有的大小上限，候選仍走獨立驗證與人工發佈。
