![Whippet 測試流程，從對話撰稿、瀏覽器驗證、檢視報告到人工發佈](docs/assets/brand/hero.png)

# Whippet

自架的 Playwright 測試平台。QA 用對話描述情境，檢查實際的驗證報告後再決定發佈。

[English](README.md) | 繁體中文

[![官網](https://github.com/kywk/whippet/actions/workflows/pages.yml/badge.svg)](https://github.com/kywk/whippet/actions/workflows/pages.yml)

## 為什麼需要

熟悉產品流程的 QA 不一定會寫 Playwright。AI 可以代寫腳本，但它說「通過」不代表真的通過，腳本也可能為了通過而放寬預期。

Whippet 適合想用對話建立瀏覽器測試，同時保留驗證證據、存取範圍與發佈決定權的團隊。服務與資料都放在自己的環境。

## 如何解決

```text
描述情境 ─▶ AI 撰寫草稿 ─▶ 真實瀏覽器驗證 ─▶ QA 看報告並發佈 ─▶ 重複執行（不需要 AI）
```

- **以證據判定**：「通過」必須對應已保存的執行紀錄。草稿改過後，舊驗證立即失效。
- **由人決定發佈**：AI 與外部 Agent 都不能發佈，修復時不得放寬預期。
- **限制存取範圍**：腳本只能連到工作區核准的網站，測試帳密預設不會交給模型。
- **共用步驟**：登入等流程做成固定版本，供多個測試引用。
- **自選 AI**：直連模型、接入外部 Agent，或使用 [Corgi](https://github.com/kywk/corgi)。已發佈的測試不依賴它們。
- **看得到過程**：可即時觀看瀏覽器，結束後查看截圖、紀錄與 Playwright 報告。介面提供繁體中文與英文。

## 快速開始

**先看介面。** 需要 Node.js 22.12 以上與 Python 3。以下指令在本機建置官網與使用合成資料的 Demo，不需要資料庫。

```sh
npm ci --prefix apps/web
node scripts/site/build.mjs --out _site
python3 -m http.server 8000 --bind 127.0.0.1 -d _site
```

開啟 <http://127.0.0.1:8000/demo/>，會看到測試、執行紀錄與報告。

**啟動完整平台。** 需要 Docker、Compose v2 以上與 `openssl`。第一次建置會下載瀏覽器映像，需要較長時間。

```sh
sh deploy/init-local.sh
docker compose --env-file deploy/.env -f deploy/compose.server.yml build server web
docker compose --env-file deploy/.env -f deploy/compose.runner.yml build manager worker
docker compose --env-file deploy/.env -f deploy/compose.server.yml -f deploy/compose.server.local.yml --profile local up -d --no-build --wait
docker compose --env-file deploy/.env -f deploy/compose.runner.yml -f deploy/compose.runner.local.yml up -d --no-build manager
```

1. 開啟 <http://localhost:18080>，以預選的 **QA User** 登入。
2. 執行「固定頁面：成功範例」，結果為通過，並可開啟報告。
3. 執行「固定頁面：斷言失敗範例」，結果為失敗，報告會列出不符的預期。

執行範例不需要 AI。要用對話建立測試，接著看[使用指南](docs/guides/usage.md)。停止方式見[部署說明](deploy/README.zh-TW.md#本機啟動)。

**升級既有環境。** 新版 Server 需要資料庫先套用 V4 遷移，舊版 Server 無法使用升級後的資料庫。升級前先備份，退版時還原該備份。步驟見[切換與復原](deploy/README.zh-TW.md#切換與復原)。

## 文件

| 目的 | 文件 |
| --- | --- |
| 建立與執行測試 | [使用指南](docs/guides/usage.md) |
| 部署、升級與復原 | [部署說明](deploy/README.zh-TW.md)、[Server 設定](services/server/README.zh-TW.md) |
| 接入模型或 Agent | [Agent 來源](docs/architecture/agent-gateway.md)、[MCP 指南](docs/guides/mcp-agent.md) |
| 了解行為與設計 | [產品規格](SPEC.md)、[架構](docs/architecture/design.md)、[詞彙表](GLOSSARY.md) |
| 串接 API | [平台契約](contracts/whippet-v1.md)、[HTTP 路由](contracts/http-routes.md) |
| 其他主題 | [文件索引](docs/README.zh-TW.md) |

## 狀態、參與與授權

Whippet 仍在開發，尚未發布版本。目前以四個固定的開發身分登入，沒有帳號註冊或 SSO，對外開放前請先閱讀[部署說明](deploy/README.zh-TW.md)。未完成項目見[實作計畫](docs/tracking/implementation.md)。

歡迎提出 Issue 與 Pull Request。修改前請先讀[開發與驗證](docs/guides/development.md)，並附上執行過的檢查。

採用 [Apache License 2.0](LICENSE) 授權，著作權聲明見 [NOTICE](NOTICE)。容器映像內的第三方組件各有授權，待補的聲明列在[組件盤點](docs/release/image-components.md)。
