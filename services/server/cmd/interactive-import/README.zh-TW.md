# 外部 AI 受管匯入

[English](README.md) | 繁體中文

只在可信管理環境使用。由部署端注入 PostgreSQL 的 `DATABASE_URL`，將
`WHIPPET_INTERACTIVE_PROFILES` 指向與 Server 相同的 JSON 設定檔。
管理環境須驗證操作人並綁定 `--actor`，禁止讓一般使用者指定管理員或取得資料庫憑證。
從 `services/server` 執行，先檢查再用同一份檔案套用。

```sh
go run ./cmd/interactive-import --actor "$ADMIN_ID" < "$BATCH_FILE"
go run ./cmd/interactive-import --actor "$ADMIN_ID" --apply < "$BATCH_FILE"
```

stdin 限一個 16 KiB 以內的 UTF-8 JSON 物件。兩個陣列都必填，可單獨留一個空陣列。
拒絕未知欄位、重複鍵、同一外部身分或同一工作區與入口的重複設定。
`expectedRevision` 為 0 時只能新增，更新時填入資料庫目前版本。
停用請明列 `enabled: false`，省略整筆資料會保留原設定。匯入不建立使用者、成員資格或工作區。

以下為合成範例。以實際的 issuer、租戶、穩定 subject（Entra 使用 oid）及既有平台 ID 取代。
外部身分按 issuer、tenant、subject 共用，會影響符合該組合的所有入口。
政策按工作區和 profile ID 套用。下例保留 XA-01 最小授權，`budget` 填空物件，沿用預設限制。

```json
{
  "identities": [{
    "issuer": "https://id.example.org", "tenant": "example", "subject": "reader",
    "userId": "qa", "enabled": true, "expectedRevision": 0
  }],
  "policies": [{
    "workspaceId": "aaaaaaaa-0000-4000-8000-000000000001", "profileId": "enterprise",
    "enabled": true, "tools": ["workspace_list"], "allowedFields": ["workspaceId", "name"],
    "budget": {}, "expectedRevision": 0
  }]
}
```

XA-03 依[部署欄位表](../../../../deploy/interactive.md#xa-03-唯讀政策)選取工具及欄位。tools 必含 workspace_list 且不得超出 profile，allowedFields 必含 workspaceId、name。兩者都拒絕重複值。若只增加報告摘要，可在 profile 與政策的 tools 同時加入 report_get，並在政策的 allowedFields 增加 runId、result、stages、errorCategory。更新時送完整清單。

XA-04 的草稿與計畫依[部署說明](../../../../deploy/interactive.md#xa-04-草稿與計畫)選擇工具與欄位。先以同版 profile 和註冊表核對，只有取得寫入核准的工作區才加入 draft_create、plan_propose。政策不會授予 OAuth scope。budget 維持空物件。

預設唯讀核對操作人（site_admin 或 superadmin）、入口、ID 和版本。
套用時重驗，整批異動和每筆 interactive_event 稽核一起提交，版本各加一。
若連線中斷導致提交結果不明，先核對版本與稽核再重試。
結束碼 0 表示成功，1 表示資料庫或權限、版本檢查失敗，2 表示參數、設定或輸入錯誤。

整合後執行 `go test ./cmd/interactive-import`。另將 `TEST_DATABASE_URL` 指向已套用 XA-01
結構的隔離測試庫，執行 `go test -tags integration ./cmd/interactive-import -v`。
交易測試在單一連線使用暫存表，未設定測試庫時會跳過。
