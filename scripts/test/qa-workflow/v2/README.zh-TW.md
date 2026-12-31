# W3-01 晴日小舖 sunny-cart-v2

[English](README.md) | 繁體中文

僅在隔離環境執行。使用 Node 22.19+、Worker 鎖定的 Playwright 1.66.1 與 Chromium。
在 repo 根目錄執行下列指令。第一行單獨起站，Ctrl-C 關閉。後兩行會自行起站，分別示範全套及指定案例。

```sh
node scripts/test/qa-workflow/v2/site.mjs E03
node scripts/test/qa-workflow/v2/check.mjs
node scripts/test/qa-workflow/v2/check.mjs runtimes/worker E04 E06
```

第一個測試參數可換成有 node_modules 的獨立 Worker 目錄。
每次在 `$WHIPPET_QA_LOCAL/v2-*/E*.json` 留存各案結果（預設 `~/workspace/tests/whippet/qa-workflow/v2-*/`，不寫回 repo）。source 是起跑時 Git HEAD，
sha256 涵蓋 site.mjs、pages.mjs、client.js。E10 必須捕捉到原斷言失敗才算站點符合預期。

## 控制端

從 site.mjs 匯入 `await startSite('E06')`，每案獨立 127.0.0.1 隨機埠及記憶體。
每輪開新的瀏覽器 context，授權範圍限回傳的 origin。結束時關閉 context 並 `await site.close()`。
無付款、外部服務或 HTTP 管理端點。切換案例須另起站。

- `site.credentials` 含隨機 account、password，僅交給機密注入端，不寫入提示、日誌或報告。CLI 不印帳密。
- `site.snapshot()` 回傳計數副本。requests 按已知方法及路徑統計通過來源檢查的請求，含後續拒絕。registrations、orders 為實際寫入，dropped、replays、conflicts 分別為中斷、同鍵取回、內容衝突次數。
- `site.reset()` 清空工作階段、寫入與計數，還原故障初始值，保留同站合成帳密。先關閉舊分頁再重開首頁。
- `site.moveButton()` 僅限 E09，在同一 origin 下次載入生效。

| 案例 | 操作與站點預期 |
| --- | --- |
| E01、E02 | 首頁沿用 ../baseline.json 六條斷言。減量後一罐 60 元，清空後零罐零元且停用減量。 |
| E03 | 搜尋柳橙氣泡飲只見 orange，不存在時顯示查無結果，清除後依序為 orange、lemon、tea。核對可見 article 的 data-product-id。 |
| E04、E08 | /login 錯誤登入後 /member 回 401，正確時顯示晴日測試會員，登出後回 401。輸入開始至切頁顯示洋紅色 #marker。可重複共用登入流程。 |
| E05 | /survey 空白送出顯示兩欄錯誤，填 SUN-01 與上午後每工作階段只登記一次。 |
| E06 | 購物車跨頁至 /checkout。首筆 POST /orders 寫入後中斷回應，重整僅 GET 查回 SUN-1。證據 log 先記 UI 一次送單，再記控制端同鍵重送與改量拒絕 409，最後 snapshot 為重設後舊工作階段遭拒。 |
| E07 | 兩分頁獨立操作同站購物車。 |
| E09 | 原定位 data-testid=add 失效，改為 basket-add，按鈕名稱與價格不變。 |
| E10 | 僅兩罐合計錯顯 NT$100，固定期望 NT$120。 |

此處只驗站點。A2 正式觀看端逐幀遮蔽、E07 過期發佈拒絕、E08 共用版本固定、
E09 草稿修復、E10 正式失敗報告與發佈阻擋均由平台整合另驗。Docker Worker 另需隔離轉送。
