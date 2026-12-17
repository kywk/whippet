// 檢查結果與不可委派原因的繁體中文說明；代碼來自 server，不顯示原始錯誤。
export const REASON_TEXT: Record<string, string> = {
  instance_unavailable: '個體已撤銷或未配對到本工作區',
  policy_missing: '尚未設定執行政策',
  stage_not_delegated: '此階段未授權給此個體',
  capability_missing: '個體未回報 Chromium 能力',
  environment_unknown: '個體尚未回報環境摘要',
  probe_missing: '尚未完成環境檢查',
  probe_failed: '最近一次環境檢查未通過',
  probe_scope_changed: '目錄或站台範圍已變更，舊檢查結果作廢，請重新檢查',
  environment_drift: '個體環境（版本或工具鏈）已變更，舊檢查結果作廢，請重新檢查',
  probe_expired: '檢查結果已過期，請重新檢查',
  browser_unavailable: '無法啟動 Chromium', chromium_not_installed: '主機未安裝 Chromium', chromium_launch_failed: 'Chromium 啟動失敗', playwright_missing: '主機缺少 Playwright',
  browser_not_closed: '檢查後瀏覽器未正常關閉',
  root_not_registered: '此根目錄未在個體安裝設定中登記',
  path_escapes_root: '路徑或連結超出已登記根目錄',
  directory_not_readable: '目錄不存在或無法讀取', directory_not_writable: '目錄無法寫入', isolated_dir_unavailable: '無法建立隔離目錄',
  write_attempted_on_read_only: '唯讀目錄不應被寫入，個體卻嘗試寫入',
  test_file_not_removed: '專用測試檔未被回收',
  redirected_out_of_origin: '導向到核准範圍以外的站台（未跟隨）',
  page_marker_missing: '頁面缺少預期標記', unexpected_status: '站台回應狀態不是成功',
  site_not_checked: '該站台沒有檢查結果', unapproved_origin_visited: '個體開啟了未核准的站台',
  navigation_failed: '無法連到站台（此主機可能不可達）', invalid_site: '站台設定無效', site_probe_failed: '站台檢查失敗',
};
export const CHECK_TEXT: Record<string, string> = {
  browser: '瀏覽器啟動', browser_closed: '瀏覽器關閉', directory_root: '根目錄登記', directory_scope: '路徑範圍', directory_read: '目錄讀取',
  directory_write: '目錄寫入', directory_clean: '測試檔回收', site: '站台',
};
export const reasonText = (code?: string) => (code && REASON_TEXT[code]) || (code ? `未通過（${code}）` : '');
