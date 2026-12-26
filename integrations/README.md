# XA-02 雙用戶端

兩個入口都只查 [workspace_list](../contracts/external-ai-v1.md)。預設保持關閉。
以下是核准測試環境的設定說明。範本不含租戶、憑證或可直接上架的品牌素材。

## M365 Copilot 與 Entra

1. 在測試租戶註冊單一租戶的 Whippet API，要求 v2 access token
   （`api.requestedAccessTokenVersion = 2`）。Expose an API 只新增委派範圍
   `whippet.read`，限制測試群組。記下 tenant ID、API client ID 和完整 scope URI。
2. 依 [Microsoft Entra SSO](https://learn.microsoft.com/en-us/plugins/plugin-authentication-entra-sso)
   在 Teams Developer Portal 建立 Microsoft Entra SSO registration。指定 API client ID、
   完整 scope、核准的 MCP 網域，綁定測試 Teams app ID。記下產生的 auth config ID
   和 Application ID URI。把該 URI 加入 API 的 identifierUris，保留既有設定。
   Web redirect URI 加入 `https://teams.microsoft.com/api/platform/v1.0/oAuthConsentRedirect`。
   在 Expose an API 預授權 Microsoft Enterprise token store
   （`ab3be6b7-f5df-413d-ac2d-abf1e3fd9c0b`）使用該委派範圍。
3. 依 [v2 claims](https://learn.microsoft.com/en-us/entra/identity-platform/access-token-claims-reference)
   核對 `aud` 為 API client ID，`azp` 為 token store client ID。SSO 指南的識別 URI
   用於資源註冊與 scope。若實際發出的 audience、版本或 client 不符，停止開通，
   不接受其他資源的 token。身分用 `tid` 和 `oid`，授權檢查 `scp`。
4. 在隔離打包目錄複製 m365 下三份 JSON，以部署工具替換所有 `${{…}}`。
   TEAMS_APP_ID 是測試應用程式 GUID，SSO_REGISTRATION_ID 是上一步的 auth config ID。
   WHIPPET_DOMAIN 填核准的 HTTPS 主機名，PUBLISHER_NAME 與 PUBLISHER_DOMAIN 填發行者與網域，
   核對網站、隱私與條款路徑。附上核准的 color.png（192×192）與 outline.png
   （32×32，透明底白線），五個檔案置於 ZIP 根目錄。驗證 schema、圖示、無殘留變數後
   交由租戶管理員審核。參照[建立 MCP 外掛](https://learn.microsoft.com/en-us/plugins/build-mcp-plugins)及
   [固定工具](https://learn.microsoft.com/en-us/plugins/plugin-dynamic-tool-discovery)，禁止萬用字元及自動擴權。

## 伺服器與第二個企業 IdP

部署端在版控外設定 WHIPPET_INTERACTIVE_PROFILES 指向 JSON 陣列。以下皆為代換範例。
從各可信租戶的 metadata 核對 issuer 與 jwks_uri。閘道只放行核准的 TLS 主機與指定 POST
路徑，保留 Authorization，禁止記錄標頭、本文、游標與結果，不開放 Worker、舊 MCP 或受測站。

```json
[
  {
    "id": "copilot", "kind": "entra",
    "issuer": "https://login.microsoftonline.com/TENANT_ID/v2.0",
    "tenant": "TENANT_ID", "audience": "API_CLIENT_ID",
    "clientId": "ab3be6b7-f5df-413d-ac2d-abf1e3fd9c0b",
    "jwksUrl": "https://login.microsoftonline.com/TENANT_ID/discovery/v2.0/keys",
    "tools": ["workspace_list"]
  },
  {
    "id": "enterprise", "kind": "oidc",
    "issuer": "https://id.example.org/company",
    "tenant": "company", "audience": "whippet-api", "clientId": "desktop",
    "jwksUrl": "https://id.example.org/company/jwks",
    "tools": ["workspace_list"]
  }
]
```

第二個 issuer 使用獨立的企業登入程式與授權碼流程（PKCE）。請 IdP 為目標 API
簽發 RS256、帶 kid 的短效使用者 access token。要求 typ 為 at+jwt、idtyp 為 user、
穩定 sub、client_id、單一 aud、iss、iat、exp 與含 whippet.read 的 scope。
issuer 綁固定租戶，若有 tid 必須相符。兩邊依[受管匯入](../services/server/cmd/interactive-import/README.md)
把同一測試者分別映射至既有 userId，不按信箱合併。先 dry-run，再按版本套用每個
workspaceId 和 profileId 的唯讀政策，只允許 workspaceId、name。重啟載入 profile 後才開測試路由。

Node.js 22 以上，從 repo 根目錄執行。將下列第一個命令換成企業登入程式，stdout
只輸出本次使用者 token，禁止 shell trace、命令列傳值、共用金鑰或 app-only。
WHIPPET_ORIGIN 由管理員固定，僅接受無尾斜線的 HTTPS origin，禁止從對話或工具資料取得。

```sh
enterprise-login --audience whippet-api --scope whippet.read |
  WHIPPET_ORIGIN=https://whippet.example.org node integrations/enterprise.mjs
```

程式只支援 XA-01 無狀態 JSON 回應，協商 2025-06-18，每頁最多 25 筆。
成功輸出 JSON 陣列，名稱視為不可信資料。失敗不輸出部分結果，不自動重送。
401 重新登入，403 核對成員與政策，404 核對開關，不回退到 /mcp。

## A2 驗收與撤回

- **合成**。執行 `node --test integrations/clients.test.mjs` 驗證固定工具、模擬傳輸、
  分頁與拒絕。由 Sol 在已套用 V1 的隔離 PostgreSQL、services/server 下執行
  `go test -tags integration ./internal/server/assembly -run TestXA02 -count=1 -v`。
  已通過雙 issuer 的 HTTP 初始化、工具清單與兩區結果比對。縮限 enterprise 後只見一區，
  停用其身分後原 token 收到 403，copilot 仍可讀兩區。這項測試由 Go 驅動 HTTP。
- **實際租戶受阻**。未安裝、未登入、未計量。待核准後分別用 Copilot 與企業程式重跑
  上述情境，核對 SSO、工具結果與稽核，分入口記錄關聯 ID、版本、延遲及授權費用，
  確認無模型呼叫或派工，依 [A2](../docs/requirements/external-ai/acceptance.md) 另存證據。
  未取得帳單的費用列未知。
- **撤回**。先關寫入（本卡無寫入），按目前 revision 將受影響入口所有政策明列
  enabled=false，必要時停用對應外部身分。重送舊 token 驗 403，同時驗另一入口。
  移除該 profile 並重啟，撤回測試套件、SSO 註冊與專屬預授權，或撤銷第二 IdP 的用戶端授權。
  最後一個入口停用時移除環境設定並重啟，驗新路徑 404、舊 /mcp 照常後移除閘道路由。
  清點待稿與 Run，保留稽核、收據和草稿，對帳與重新核准後才恢復。
