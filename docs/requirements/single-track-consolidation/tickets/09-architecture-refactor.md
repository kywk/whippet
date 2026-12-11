# 09: 依領域拆分 Server（第 4 階段）

**What to build:** 依 08 確認的草案，逐領域搬移成子套件，行為不變。08 確認後，本卡再細分為逐領域子任務並寫入實作計畫。

**Blocked by:** 08（使用者確認）

**Status:** split into tickets 12–24

- [ ] 依草案順序搬移，每搬完一個領域就提交一次，提交前 Server 整合測試全綠。
- [ ] HTTP handler 不直接執行 SQL；跨領域呼叫只經窄介面；套件之間無循環相依（以 `go list` 或 CodeGraph 檢查）。
- [ ] 搬移期間不修改既有整合測試的斷言，只調整 import 與組裝。

**Owner：** 依草案分派；同一時間每個檔案只有一位 owner。

**驗證：** 每次提交 Server 建置、`vet`、整合測試（`-race`）全綠；最終符合驗收 R8。


## 子任務

已拆為任務卡 12–24（expand：12 核心骨架；逐領域搬移：13–23；contract：24 移除舊 Store 與別名）。
