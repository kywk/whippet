# 08: 領域拆分目錄草案（第 4 階段準備，須使用者確認）

**What to build:** 第 3 階段完成後，依剩餘相依圖產出 Server（必要時含 Manager、Worker）的子套件草案，經使用者確認後才進入 09。規格依據見 [spec.md](../spec.md) 的決策 10。

**Blocked by:** 03、04、05、06、07

**Status:** todo

- [ ] 用 CodeGraph 產出 `internal/server` 剩餘符號的領域分群與跨群呼叫統計。
- [ ] 草案內容：子套件清單與職責、各套件的公開介面（service 方法、store 介面）、跨領域窄介面、交易邊界歸屬、HTTP 層組裝方式、`Postgres` struct 的拆解對照表、預估搬移順序與每步驗證。
- [ ] 標出無法乾淨歸屬的符號與建議處理方式。
- [ ] 寫入 `docs/architecture/design.md` 的「Server 模組邊界」草案節，並交使用者確認。

**Owner：** 總指揮（可委派 Plan Agent 產初稿）。**可寫入：** `docs/architecture/`。

**驗證：** 使用者明確確認草案；確認前不得修改程式碼結構。
