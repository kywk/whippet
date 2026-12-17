# 部署（AA-14b）

兩種部署使用同一組映像與 compose；差別只在是否於管理 API 設定 Corgi 母案。Corgi 不再有任何環境變數，無 `WHIPPET_AGENT_GATEWAY_*`。

## 變數對照

| 舊 | 新 |
| --- | --- |
| `WHIPPET_AGENT_GATEWAY_URL/NODE_*/MANAGER_ID/MODEL_IDS/EXTERNAL_*`（Server） | 移除；混合部署改在管理 API 設定母案（見 docs/requirements/agent-access/corgi.md） |
| `WHIPPET_AGENT_GATEWAY_AUTHOR`（Manager） | `WHIPPET_MANAGED_AUTHOR`（受管直連 author）＋ `WHIPPET_MANAGED_BROWSER`（受管瀏覽器能力），兩者皆需 HTTPS `SERVER_URL` |

## 獨立部署（無 Corgi）

```sh
sh deploy/init-local.sh                                    # 產生 deploy/.env（postgres、manager token、WHIPPET_SECRET_MASTER_KEY）
docker compose -f deploy/compose.server.yml up -d --build  # postgres → migrate(V1) → server → web
docker compose -f deploy/compose.runner.yml -f deploy/compose.runner.local.yml --profile build build worker
docker compose -f deploy/compose.runner.yml -f deploy/compose.runner.local.yml up -d manager
```

- 受管（Manager）：`.env` 設 `WHIPPET_MANAGED_AUTHOR=true`、`WHIPPET_MANAGED_BROWSER=true`，並加 `compose.server.tls.yml`／`compose.runner.ca.yml`（HTTPS 與私有 CA）；`SERVER_URL` 需 https，改用 Server 的 HTTPS 位址而非 `compose.runner.local.yml` 的 http。模型端點在 Web／管理 API 加入 `agent_policy.allowed_origins` 後核准，金鑰封存於 Server 保險庫，Worker 不持金鑰。
- 外部（Bridge）：不在 compose 內，於 Agent 主機依 `runtimes/agent-bridge/README.md`「Agent 主機安裝」。
- 離線：預載 `postgres`、`flyway`、server/web/manager/worker 映像（Worker 含 Chromium）。

## 混合部署（加 Corgi）

部署步驟同上，另在管理 API 設定母案並測兩個工作區，完成後關閉測試 Gateway，確認未選用 Corgi 的任務仍可完成。

## 演練

`IMAGE_TAG=<tag> sh scripts/test/deploy/drill.sh`：空庫 migrate/validate、錯庫與錯 checksum／舊版本拒啟、停派→快照→新庫還原→不雙開。只動隔離容器 `whippet-aa-testdb` 內自建的隨機庫。
