// 證據採認與發佈阻擋原因的繁體中文說明；代碼來自 server。
export const EVIDENCE_STATUS: Record<string, string> = {
  accepted: '已採認', failed: '驗證未通過', rejected: '已拒收', stale: '已失效', requires_recheck: '待受管複驗',
};
export const EVIDENCE_REASON: Record<string, string> = {
  tests_failed: '測試失敗，已保存失敗報告',
  managed_recheck_required: '此工作區要求受管複驗，複驗通過前不能發佈',
  not_independently_comparable: 'Whippet 無法獨立比對此腳本的測試集合，須受管複驗',
  malformed: '證據格式不正確', stage_mismatch: '階段不符', identity_mismatch: '工作、個體或工作區不符',
  challenge_mismatch: '驗證識別碼不符', nonce_replayed: '重放了已使用的驗證識別碼',
  version_mismatch: '修訂或腳本摘要與封存的版本不符', revision_superseded: '草稿已有新的修訂',
  scope_or_policy_changed: '站台範圍或執行政策已變更', environment_changed: '個體環境已變更',
  runtime_missing: '缺少瀏覽器或 Playwright 版本', time_invalid: '起訖時間不合理',
  empty_tests: '測試集合為空', test_missing: '缺少必要測試', unexpected_test: '出現未預期的測試',
  assertion_missing: '缺少必要斷言', assertion_skipped: '必要斷言被跳過', assertion_invalid: '斷言紀錄無效',
  duplicate_test: '測試重複', test_id_invalid: '測試代碼無效', status_invalid: '狀態無效', status_inconsistent: '總結與逐項結果不一致',
  report_missing: '缺少報告附件', report_unreadable: '報告附件無法解析', report_mismatch: '報告內容與回報的結果不一致',
  artifact_missing: '宣告的附件未送達', artifact_hash_mismatch: '附件摘要或大小與實際位元組不符', artifact_undeclared: '收到未宣告的附件', artifact_invalid: '附件宣告無效',
};
export const BLOCKED_REASON: Record<string, string> = {
  evidence_missing: '尚未收到正式證據', evidence_not_accepted: '證據未被採認', evidence_invalidated: '證據已因新的修訂或變更失效',
  revision_mismatch: '證據的修訂與目前草稿不同', bundle_mismatch: '證據的腳本或模組集合與目前草稿不同',
  scope_or_policy_changed: '站台範圍、帳號或執行政策版本已變更', instance_unauthorized: '執行個體已撤銷或不再授權驗證階段',
  recheck_pending: '受管複驗尚未完成，無法發佈', recheck_failed: '受管複驗未通過或與證據不是同一版本',
};
