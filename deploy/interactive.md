# 啟用與撤回外部 AI 唯讀入口

XA-01 在 Server 提供 `POST /mcp/interactive/v1`。預設回 404。只開放 `workspace_list`，不需要模型、Worker、Corgi 或 M365。既有 `/mcp` 的管理開關與 Agent Token 獨立生效。

## 部署前

1. Server 與 Flyway 使用同一份 `services/server/db/migration/V1__schema.sql`。本卡新增身分、政策與事件表，變更單一基線的 checksum。先在空的隔離庫套用並驗證。既有庫若不符，Server 會拒絕啟動，即使入口關閉也一樣。保留原庫與原映像，待核准的資料移轉完成再切換。勿直接改 Flyway 歷史或清空既有庫。
2. 僅允許核准的服務端 MCP 用戶端經 HTTPS 連到這條路徑。入口拒絕帶 Origin 的請求。代理須保留 Authorization、Accept 及 MCP 協定標頭，不記錄憑證、本文或回應。限制入口流量，勿對外開放其他路徑。
3. 確認 Server 能透過受信任 TLS 讀取指定的 JWKS。只接受 RS256 及帶有 kid 的簽章，金鑰至少 2048 位元，不跟隨重新導向。快取五分鐘，未知 kid 最快每十秒重新取鑰，驗證失敗即拒絕。
4. 使用同版 Server 映像。自訂 `WHIPPET_TOOL_REGISTRY_PATH` 時，將 `contracts/tools/interactive-v1.json` 一起放在該註冊表旁。

## 設定檔

由平台維護者建立唯讀 JSON 陣列檔。將下列示意值換成已核准的設定。每個 id 與每組 issuer、audience、clientId 必須唯一。未知欄位、重複鍵、未支援的工具或無法讀取的設定會阻止啟動。

```json
[
  {
    "id": "enterprise",
    "kind": "oidc",
    "issuer": "https://id.example.org/tenant",
    "tenant": "tenant",
    "audience": "whippet-api",
    "clientId": "approved-client",
    "jwksUrl": "https://id.example.org/tenant/keys",
    "tools": ["workspace_list"]
  }
]
```

兩種入口都要求簽章有效、iss 完全吻合、單一 aud 為專屬 API、iat 和 exp 有效、已到 nbf（若有）且具 whippet.read。API 與登入用戶端使用不同 audience。

| kind | 可信委派條件 | 身分映射 |
| --- | --- | --- |
| oidc | typ 為 at+jwt、client_id 符合、scope 含 whippet.read，且 IdP 僅對使用者委派簽發 idtyp=user。缺少此保證不可接入 | 固定租戶的 issuer、tenant、sub，若有 tid 必須吻合 |
| entra | 租戶專屬 issuer，typ 為 JWT 或 at+jwt，tid 與 azp 符合，scp 含 whippet.read，拒絕 app-only | issuer、tid、oid |

管理員先以受管匯入流程核對現有 userId、workspaceId 及版次，再啟用身分與對應 profile 的工作區政策。工具須含 `workspace_list`，允許欄位須同時含 `workspaceId` 與 `name`。僅列出有成員使用權的有效工作區。缺少映射或無可用工作區回 403。

以私有 Compose 覆寫檔掛載設定，確保容器 UID 65532 可讀。重新建立 Server 容器後生效。

```yaml
services:
  server:
    environment:
      WHIPPET_INTERACTIVE_PROFILES: /etc/whippet/profiles.json
    volumes:
      - /opt/whippet/profiles.json:/etc/whippet/profiles.json:ro
```

## 核對與撤回

先透過 MCP 用戶端驗 initialize、tools/list、tools/call。未附有效 Bearer 回 401，scope 不足回 403。只應列出 workspace_list，傳入空物件預設回十筆，limit 最多 25。每個 Server 每人每分鐘最多 60 次讀取。游標在重啟、切換實例或授權版次異動後可能失效，請從第一頁重讀。以 X-Correlation-ID 查 interactive_event，核對工具、政策版次與結果。

撤銷個別權限時停用映射或政策，原憑證重送應立即失去該工作區。全面停用時先撤下閘道路由，移除所有 Server 的 WHIPPET_INTERACTIVE_PROFILES 或將設定改為空陣列，再重啟各實例。從內網確認新入口回 404、舊 /mcp 仍按原設定運作。保留政策與事件。若需回退舊版，配對使用切換前的映像與相符資料庫，先核對切換期間新增資料。
