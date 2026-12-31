# 平台固定句附穩定代碼

英文介面需要顯示 Server 與 Worker 寫出的中文句子。Server 保留中文原文，另附代碼與參數，由介面翻譯。其他做法是由 Server 依請求語言輸出，但對話與執行紀錄會保存下來，同一筆資料要給不同語言的人看，且 Bridge 等既有用戶端依賴中文欄位。

句子只在 `services/server/internal/notice` 定義一次，並產生 `contracts/server-codes.json`。對話訊息另存 `notices`，舊資料不回填，顯示原文。Worker 輸出格式不接受新欄位，因此由 Server 比對 Worker 的固定句補上代碼，兩端以共用案例保持一致。
