# Agent 來源與派工

[English](../en/architecture/agent-gateway.md) | 繁體中文

工作區依角色選擇直連模型、外部 Agent 或 Corgi。來源授權與瀏覽器執行資格由 Whippet 分別檢查。正式 Run 及本地驗證使用 Manager 與 Worker。Corgi 失聯只影響選用該來源的派工。

- [來源、Bridge 及派工狀態](agent-access.md)
- [Corgi 子案與 A2A 對帳](corgi-consumer-sdk.md)
- [介面與資料格式](../../contracts/agent-access-v1.md)
