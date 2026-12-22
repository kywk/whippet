# 2026-12-23 Corgi 取消與回收交接

develop 起點 1345142e69b35361b6a9f23fe7e8b919e6e37de6。SDK bb4b8ac，Whippet 受測程式 aa44ccd73bb0a12cd873b9452c399f958c18f7a7，提交前逐檔核對隔離副本。上游 872434964e2efabc7c05486f423a22094f1c5d24 包含 5b230d15。版本與取得方式見[契約](../../../contracts/corgi-consumer-sdk-v2.md)，部署、回退和對帳見[操作手冊](../../guides/corgi-operations-runbook.md#取消與人工對帳)。

## 驗收證據

只用合成資料。Whippet 以正式 Go SDK 接 HTTP 替身與隔離 PostgreSQL 16.11。上游另跑真實 Gateway 程式的本機整合測試，兩者未直接串站。

| 案例 | 結果與範圍 |
| --- | --- |
| C01、C09、C13 | 通過。設定訪談、QA 草稿、簽署成果、遺失回應、雙排程器和租約接手。WP11 接手約 6 秒，原端送 1 次、接手端送 0 次、原鍵查回 1 次、寫入 1 筆。 |
| C02–C04、C07、C08、C10、C12 | TestCorgiStopReconciliation 的 ack 和 lost 通過。新 Dispatcher 以原 ID 查回，403、逾時、缺證、無獨立綁定與僅退出皆保持占用。完整證據仍須對帳。每案送件及取消各 1 次，未採用成果。 |
| C05、C06 | SDK TestConfirmedStop 及 Server TestStopRequiresIndependentBinding 通過。拒絕識別不符、未綁定、缺值、零值、小數、逆序和未來時間。 |
| C11、C14 | TestCorgiWP02ExpiredTask 的晚到完成被攔，助手訊息 0 筆。未核對副作用不得結案，重複綁定、改派和新路由被拒。人工結案後原 Run 不重送。 |
| C15 | Whippet 無重開工單 API。等價的新路由與更換來源受阻，未測外部工單。 |
| C16 | Whippet 不兼任 Outbound Worker。上游 TestGatewaySeam2And3E2E 通過，涵蓋實際子程序、槽位與舊連線拒絕。 |

- SDK 全套、Server 的 corgi、agentaccess、run 使用 go test -race，對帳指令編譯及四個套件 go vet 通過。對帳交易由整合測試直接呼叫，未以正式操作員帳號執行 CLI。
- PostgreSQL assembly 以 integration 標籤及 race 執行 TestCorgi、TestWorkspaceRunActivity、TestWP11Takeover 篩選，14 個頂層測試通過。預設略過的 TestCorgiControlLatency 另啟 RF07=1 跑 instant/warmup。並行測資已拆成獨立子案，10 筆成功、0 重送、取消 1 次、狀態維持 cancelling。未跑完整負載矩陣。agentaccess 的授權、並行指派與路由快照選測通過。
- Web npm run build 通過。Chrome 兩個獨立環境重新載入合成資料，確認取消要求、待停、待回收、已回收待對帳、識別不符的徽章與進度標題，以及取消按鈕停用。未驗完整登入、實站列表看板、跨主機與正式負載。

## 後續

目前可在取消 Task 看到 stop/v1，卻未必能從其他可信來源取得執行識別。若只拿該回應的 ID 核對自身，錯誤節點也可能通過。建議上游提供依原專案及任務授權查閱的獨立領件紀錄，含唯一嘗試、節點及執行類型。現階段須以受管監督程序紀錄人工綁定，缺件或矛盾保持封鎖。下一步在受控站點驗證從派工、取消到人工結案的完整流程。
