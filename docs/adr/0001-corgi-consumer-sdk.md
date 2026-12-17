# 科基消費端統一採用官方 Go SDK

Whippet Server 使用 Go，採用科基官方 Go SDK 串接 A2A 1.0，讓協定演進、重試與傳輸驗證由科基統一維護。資源租約與工具授權核銷由科基補入 SDK，獨立的執行節點協定仍由 Whippet 維護。正式建置鎖定 SDK 模組版本，本機聯合開發使用 Go Workspace。

## 切換影響

舊 Agent 或 Group ID 無法可靠推導發布別名。採一次切換，移除舊消費端與相容分支，保留工作區、有效憑證及歷史執行紀錄。管理員重新設定並驗證各用途的發布別名後，才能恢復對應派工。

共用服務憑證時，Whippet 負責保存並驗證工作區、使用者、操作、別名、對話及任務的歸屬。

## 身分、成果與維護窗口

每個工作區沿用 Project Key，科基服務主體與 Whippet 操作者分別查驗。科基保存精簡的結構化成果回條，Whippet 留存原始證據，避免重複保存敏感內容。升級時停止新派工與新租約，讓舊版結清在途工作後再切換，避免兩種協定同時接管同一工作。

[遷移規格](../requirements/corgi-consumer-sdk/spec.md) · [切換手冊](../requirements/corgi-consumer-sdk/operations.md)
