# Whippet 可獨立於 Corgi 執行 Agent 任務

部分部署只需要內網模型，或只能讓外部 Agent 主動連進 Whippet。Whippet 支援直連 OpenAI 相容端點、外部 Agent 接單、Corgi 派工三種方式，取消所有工作區都必須依賴 Corgi 的前提。

這項決策限縮 [0002](0002-whippet-fresh-baseline.md) 的子專案要求至採用 Corgi 的工作區。獨立部署必須能在沒有 Corgi 服務、憑證與網路連線時完成撰稿和驗證，Whippet 仍須執行共同的工作區權限、工具限制、結果驗證與人工發佈規則。
