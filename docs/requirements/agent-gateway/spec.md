# Agent Gateway 服務責任

> 歷史規格。Corgi 必經與逐工作區 Project Key 已由[多來源指派](../agent-access/spec.md)及[母案與子案契約](../../../contracts/corgi-consumer-sdk-v2.md)取代。

Corgi 維護 Project 的政策、目標、模型金鑰、額度、派工與租約。Whippet 以每個 Workspace 的 Project Key 呼叫消費端 API，核對使用者權限、腳本來源與執行結果。

對話撰稿與撰稿後驗證、外部 MCP 接單及 MCP 互動瀏覽器由 Corgi 派工。Workspace 缺少 Project、有效 Key 或對應目標時，入口回覆 `gateway_unavailable`。正式 Run、retest、inspection 與登入驗證由受管 Manager 從 PostgreSQL 佇列領取。兩種工作共用 Manager 的實體容量與占用計算。

[單軌需求與驗收](../corgi-single-track/spec.md) · [傳輸契約](../../../contracts/corgi-single-track-v1.md)
