# 全站管理後台

## 角色與操作

| 操作 | Super Admin | Site Manager | Workspace Admin | Workspace User |
| --- | --- | --- | --- | --- |
| 進入全站管理、建立／查看／更新／封存／還原 Workspace | 全站 | 全站 | — | — |
| 指派、移除 Workspace Admin 或 User | 全站 | 全站 | 僅管理所屬 Workspace 的一般成員 | — |
| 指派、撤銷全站角色 | 可，須保留最後一位 Super Admin | — | — | — |
| 查看、指派及暫停受管 Manager | 全站 | — | — | — |

Site Manager 與 Workspace User 分別沿用資料值 `site_admin`、`qa`。既有 Workspace 內的工作權限依 Workspace 成員資格判定。Server 在每次操作查核目前角色與資源歸屬，包括舊全站角色 API。Web 依 Server 回傳的能力顯示入口。Site Manager 可搜尋帳號並修改成員關係；撤銷成員後，後續存取立即依最新權限判定。

## Workspace 與成員

Workspace 清單可查看使用中與已封存項目。建立後可立即指派既有帳號，成員頁顯示 Workspace、帳號及目前角色。管理用名稱可直接更新；涉及執行快照的網站範圍、角色設定仍走既有提案與確認流程。

刪除操作採可還原的「封存」。Server 先停止接受新任務、派工、MCP 領單與新瀏覽器租約，顯示待處理及執行中數量。排隊工作取消；執行中工作與既有租約可選擇等候結束或明確取消。清空後轉為已封存，保留成員、版本、報告與歷史稽核。還原後恢復正常授權，不重送已取消的任務。封存與領單競爭時，以 Server 成功提交的狀態轉換為準。


## 受管 Manager 狀態與指派

Super Admin 可查看 Manager 識別、連線、最近心跳、容量及占用，並指派 Workspace、暫停或恢復新派工。未知容量不得列為可用；重連以原識別對帳。暫停或改派只影響新工作，作用中的 attempt 維持原 Workspace，直到取消或執行完成並回收。
