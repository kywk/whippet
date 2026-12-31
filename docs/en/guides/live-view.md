# Live view

English | [繁體中文](../../guides/live-view.md)

Whippet shows a read-only picture of the browser while a test runs. It mainly uses WebRTC video, and switches to JPEG images forwarded by the Server when no media connection can be made. Watching gives no mouse or keyboard control and does not change the test result. In the MVP, each Run has one viewer at a time, and no picture is captured without a viewer.

## Network and settings

The browser and the Manager each connect to the Server. Control tasks and pictures use separate WebSockets, so heavy picture traffic does not affect cancelling or heartbeats. Production deployments with TLS use HTTPS and WSS. Local HTTP uses WS. The frontend Nginx must proxy WebSocket Upgrade.

WebRTC media does not pass through a regular HTTP reverse proxy. Across Docker networks or hosts, or in restricted networks, you may need your own TURN server. The Server accepts a standard RTCIceServer JSON array through `WHIPPET_LIVE_ICE_SERVERS`, for example:

```dotenv
WHIPPET_LIVE_ICE_SERVERS=[{"urls":["turn:turn.example.test:3478"],"username":"viewer","credential":"replace-with-dedicated-media-credential"}]
```

Use separate credentials for the media service. Viewers receive this setting, so never enter a Manager token or AI API key. Without it, the array is empty and a direct connection is tried. NAT across hosts and TURN have not been tested.

## Scope

- The targets are the native Playwright fixture browser, context, page and popups, and the browser of AI exploration. A separate browser process that a script starts itself may not be visible.
- The stream is released when the viewer stops, hides the tab or disconnects. The Run continues.
- The live picture and the saved PNG report are different features. Live view is not a recording and has no playback.
- Record measured results for WebRTC and the JPEG fallback separately. A WebSocket connection or successful SDP negotiation does not show that video was received.
- The Worker sends media from a separate Chromium and uses ICE candidates with numeric IPs, because a Mac cannot resolve the `.local` names of Docker. If no direct connection is possible, it uses the JPEG fallback.

While a test runs, select the start button for live view in the latest run. The status shows whether WebRTC or JPEG is in use, and you can switch to the fallback yourself. Stopping live view only closes the picture.
