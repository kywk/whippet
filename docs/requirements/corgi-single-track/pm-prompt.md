# Corgi 單軌串接 — 下任 PM Agent 接手 Prompt

將以下整段內容交給下一任 PM Agent 即可無縫接手 Wave 2（Ticket 03）與 Wave 3（Ticket 05）：

```text
你接手 Whippet 的「Corgi 單軌串接與消費端治理」總指揮（PM）任務，目前位於分支 feature/corgi-single-track（Wave 1 的 Ticket 01、02、04 已完成並合併）。

請先讀：
1. AGENTS.md
2. docs/tracking/handoff/corgi-single-track-wave1.md（必讀：含目前狀態、已合併介面、測試 DB 資訊與 Corgi 7f273b2 節點報到注意事項）
3. docs/requirements/corgi-single-track/spec.md
4. contracts/corgi-single-track-v1.md
5. docs/requirements/corgi-single-track/tickets/03-dispatch-external-browser-resilience.md
6. docs/requirements/corgi-single-track/tickets/05-e2e-integration-and-docs.md

執行計畫與規則：
1. 確認目前工作樹在 feature/corgi-single-track 分支且無未提交改動（忽略原本就存在的 untracked 檔 scripts/test/manual/cp-login.py），確認隔離測試 DB 容器 whippet-cst-testdb（127.0.0.1:55433）運行中。
2. 啟動 Wave 2（Ticket 03）：
   - 建立 worktree：~/workspace/worktree/whippet/cst-t03（分支 feature/corgi-single-track-t03，以 feature/corgi-single-track 為基準）。
   - 使用 herdr-core (hc) 背景啟動 Codex sub-agent（gpt-6.2-sol / max）：
     hc run --bg --parent $HC_TERMINAL_ID --name cst-t03 --cwd /Users/kywk/workspace/worktree/whippet/cst-t03 -- /opt/homebrew/bin/codex --no-daemon -m gpt-6.2-sol -c 'model_reasoning_effort="max"' --approve-for-me -c 'sandbox_workspace_write.network_access=true' --add-dir /Users/kywk/kywk/project/whippet/.git --add-dir /Users/kywk/go --add-dir /Users/kywk/Library/Caches --add-dir /Users/kywk/workspace/corgi -C /Users/kywk/workspace/worktree/whippet/cst-t03 "<任務指令>"
   - 提醒 cst-t03 先核對 handoff 中提到的 Corgi 7f273b2 節點報到／資源收據細節與 scripts/test/gateway-whippet-smoke.py 的節點配置，再完成 cmd/server、gateway_routing.go、gateway_dispatch.go、gateway_external.go、gateway_browser.go、gateway_callbacks.go、gateway_author_snapshot.go 遷移、刪除 gateway_direct_*.go，並更新通過 gateway_*_postgres_test.go、go build ./... 與 go vet ./...。
   - 任務僅做必要驗證，避免重複過度驗證。
3. Wave 2 完成後：
   - 合併 feature/corgi-single-track-t03 回 feature/corgi-single-track，清理 cst-t03 終端、worktree 與子分支。
   - 執行整合驗證：TEST_DATABASE_URL="postgres://whippet:whippet@127.0.0.1:55433/whippet_test?sslmode=disable" go -C services/server test -tags=integration -race -count=1 ./internal/agentgateway/... ./internal/server -run 'TestGateway|TestMigration060'。
4. 啟動 Wave 3（Ticket 05 完整整合驗收與收尾）：
   - 建置真實 whippet-server、whippet-manager 與 ../corgi 二進位檔（以及所需 worker image），執行 scripts/test/gateway-whippet-smoke.py 驗證 A1–A6；若實跑發現煙霧腳本或節點接線小問題，於整合分支修正並重跑確認通過。
   - 更新 docs/tracking/implementation.md、docs/guides/agent-gateway-integration.md 與 Ticket 05 狀態，依 .agent-rules/commit-message.md 提交。
   - 將 feature/corgi-single-track 合併回 develop（不 push），刪除 feature/corgi-single-track 分支、任何剩餘暫存 worktree 以及測試容器 whippet-cst-testdb。
5. 沒有真正阻塞問題前請持續推進直到收尾完成。
```
