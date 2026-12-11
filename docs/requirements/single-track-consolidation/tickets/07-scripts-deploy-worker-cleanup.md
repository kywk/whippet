# 07: 腳本、部署與 Worker 殘留清理（第 3 階段 E）

**What to build:** 刪除里程碑專用腳本、部署殘留與 M12 spike；Gateway smoke 改寫為新規格；測試檔依行為重新命名。規格依據見 [spec.md](../spec.md) 的決策 4、9。

**Blocked by:** 02（Compose 檔由 02 先改）；與 03 可並行（寫入範圍不重疊）

**Status:** done

- [x] 刪除 `scripts/test/` 中的 `m1`–`m8-*`、`m10z-*`、`adm*`、`m3-key-isolation.py`、`gateway-joint-products.py`、`gateway-shared-capacity.py` 等里程碑腳本；保留 `golden/`、`acceptance/`、`gateway-whippet-smoke.py`、`custom-report-acceptance.py`、`check-report-images.cjs`。不動使用者未追蹤的 `scripts/test/manual/cp-login.py`。
- [x] 刪除 `deploy/m11*-e2e-env.py`、`deploy/m11w3-token-bridge.py`、`deploy/__pycache__`、`services/server/m10_*` 暫存產物。逐一確認 `local-mcp-service.py`、`install-local-mcp.py` 仍屬現行 MCP 指南，是則保留。
- [x] `gateway-whippet-smoke.py`：刪除排空回切步驟與 `legacy` 參數；新增本地正式 Run、未設定 Corgi 回 `gateway_unavailable`；建庫改用 Flyway `migrate` 服務。
- [x] Worker：刪除 `src/author/spike/` 與只供比較使用的依賴；`m7`、`m8`、`m8b`、`m10z-wave*` 測試依行為更名（內容不變）。
- [x] `.gitignore` 補上暫存產物規則。

**Owner：** 工具與 Worker Agent。**可寫入：** `scripts/`（`scripts/db/` 除外）、`deploy/`（Compose 檔除外）、`runtimes/worker/`（`src/author/` 中引擎選擇除外）、`services/server/m10_*`、`.gitignore`。

**驗證：** Worker `npm test` 全綠；smoke `py_compile` 與 `--help` 通過；`git ls-files | grep -E "m1[0-9]?z?-|adm[0-9]"` 零命中。


## 未決事項

- 依派工指示，Compose 檔由總指揮協調；原列的 `deploy/compose.ai.yml` 仍待刪除。
- 全庫檔名檢查仍命中 520 個路徑，其中 485 個超出寫入範圍（`apps/web` 3、`docs` 482），另 35 個為 scripts/test 的 M11／M12 腳本。自動核准審查拒絕未逐項明列的大範圍刪除，已還原 M9、M11、M12、team4、wla4，待總指揮裁定。合成商店與 Manager 使用的合成供應商 fixture 按用途更名並保留。
- Gateway smoke 的外部接單情境使用僅設定 externalTarget 與 browserTarget 的 Workspace；待 STC-2、STC-3 整合後驗證實際派工。

## 交接

已清理里程碑腳本、部署殘留與 Worker spike，改寫 Gateway smoke；Worker 建置與 npm test（2/2）、smoke py_compile 與 --help 通過，全庫檔名檢查剩 520 個命中，詳見未決事項。
