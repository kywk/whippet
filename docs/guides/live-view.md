# 即時監看

[English](../en/guides/live-view.md) | 繁體中文

Whippet 提供執行中的瀏覽器唯讀畫面，主要使用 WebRTC video，無法建立媒體連線時切換經 Server 轉送的 JPEG 備援。觀看不會取得滑鼠／鍵盤控制，也不會改變測試結果。MVP 每個 Run 同時一位觀看者，沒有觀看者時不擷取畫面。

## 網路與設定

瀏覽器與 Manager 分別主動連線到 Server；控制任務與影像 WebSocket 分開，避免影像壅塞影響取消與心跳。正式 TLS 部署使用 HTTPS／WSS；本機 HTTP 對應 WS。前端 Nginx 必須代理 WebSocket Upgrade。

WebRTC 媒體不經一般 HTTP 反向代理。跨 Docker／主機或受限網路可能需要自架 TURN。Server 可透過 `WHIPPET_LIVE_ICE_SERVERS` 接受標準 RTCIceServer JSON 陣列，例如：

```dotenv
WHIPPET_LIVE_ICE_SERVERS=[{"urls":["turn:turn.example.test:3478"],"username":"viewer","credential":"replace-with-dedicated-media-credential"}]
```

使用獨立的媒體服務帳密；此設定會提供給觀看端，不能填 Manager token 或 AI API key。不提供設定時為空陣列，嘗試直接連線。跨主機 NAT 與 TURN 尚未實測。

## 範圍

- 原生 Playwright fixture browser／context／page／popup 與 AI 探索瀏覽器為目標；腳本自行啟動的獨立 browser process 不保證可觀察。
- 觀看端停止、隱藏頁籤或斷線後釋放串流，Run 繼續執行。
- 即時畫面與保存的 PNG 報告是不同功能；監看不是錄影，不提供回放。
- WebRTC 與 JPEG 備援需分別記錄實測結果。只有 WebSocket 連線或 SDP 協商成功，不代表已收到視訊。
- Worker 以獨立的 Chromium 傳送媒體，使用數字 IP 的 ICE candidate，避免 Mac 無法解析 Docker 的 `.local` 名稱。無法直連時改用 JPEG 備援。

測試執行時，在最近一次執行按「開始監看」。狀態會顯示目前使用 WebRTC 或 JPEG，可手動切換備援。「停止監看」只關閉影像。
