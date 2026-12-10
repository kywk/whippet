# 07: 腳本、部署與 Worker 殘留清理（第 3 階段 E）

**What to build:** 刪除里程碑專用腳本、部署殘留與 M12 spike；Gateway smoke 改寫為新規格；測試檔依行為重新命名。規格依據見 [spec.md](../spec.md) 的決策 4、9。

**Blocked by:** 02（Compose 檔由 02 先改）；與 03 可並行（寫入範圍不重疊）

**Status:** todo

- [ ] 刪除 `scripts/test/` 中的 `m1`–`m8-*`、`m10z-*`、`adm*`、`m3-key-isolation.py`、`gateway-joint-products.py`、`gateway-shared-capacity.py` 等里程碑腳本；保留 `golden/`、`acceptance/`、`gateway-whippet-smoke.py`、`custom-report-acceptance.py`、`check-report-images.cjs`。不動使用者未追蹤的 `scripts/test/manual/cp-login.py`。
- [ ] 刪除 `deploy/m11*-e2e-env.py`、`deploy/m11w3-token-bridge.py`、`deploy/compose.ai.yml`、`deploy/__pycache__`、`services/server/m10_*` 暫存產物。逐一確認 `local-mcp-service.py`、`install-local-mcp.py` 仍屬現行 MCP 指南，是則保留。
- [ ] `gateway-whippet-smoke.py`：刪除排空回切步驟與 `legacy` 參數；新增本地正式 Run、未設定 Corgi 回 `gateway_unavailable`；建庫改用 Flyway `migrate` 服務。
- [ ] Worker：刪除 `src/author/spike/` 與只供比較使用的依賴；`m7`、`m8`、`m8b`、`m10z-wave*` 測試依行為更名（內容不變）。
- [ ] `.gitignore` 補上暫存產物規則。

**Owner：** 工具與 Worker Agent。**可寫入：** `scripts/`（`scripts/db/` 除外）、`deploy/`（Compose 檔除外）、`runtimes/worker/`（`src/author/` 中引擎選擇除外）、`services/server/m10_*`、`.gitignore`。

**驗證：** Worker `npm test` 全綠；smoke `py_compile` 與 `--help` 通過；`git ls-files | grep -E "m1[0-9]?z?-|adm[0-9]"` 零命中。
