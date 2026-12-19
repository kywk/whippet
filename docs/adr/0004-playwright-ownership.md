# Whippet 統一管理 Playwright 執行與瀏覽器租約

> 執行地點與測試帳號交付規則已由 [0005](0005-delegated-playwright.md) 修訂。

三種 Agent 來源都需要相同的網站範圍、容量與驗證規則，Corgi Go SDK v2 子專案也未開放原有的瀏覽器租約路由。Whippet 統一管理 Worker、瀏覽器租約、測試執行、回收與驗證，避免更換 Agent 來源時改變執行及發佈條件。

Corgi 任務要求的工具授權仍須通過。缺少有效授權或核銷路徑時停止該操作，不借用母案權限。
