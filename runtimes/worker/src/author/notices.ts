// Fixed sentences the Worker writes into author output. The Server names them by
// code (services/server/internal/notice), so both sides are tested against
// contracts/testdata/worker-notices.json.
export const workerNotices = {
  worker_module_saved_partial: "Module 候選稿已保存；仍有剩餘工作，尚未排正式驗證。",
  worker_module_trial_passed: "Module 候選稿已通過自我試跑；仍須正式驗證。",
  worker_plan_saved: "Plan 提案已保存；本輪模型請求 {used}/{limit}。Stage 尚未執行或發佈；下一步請確認 Stage，再執行與正式驗證，最後確認整批發佈。",
  worker_candidate_trial_passed: "候選稿已通過自我試跑，接續正式驗證。",
  worker_module_checkpoint_saved: "已保留完整且通過自我試跑的 Module 候選；仍有剩餘工作，尚未排正式驗證或發佈。",
  worker_model_requests_used: "本輪模型請求 {used}/{limit}。",
  worker_input_capacity: "輸入已達容量保護界限。",
  worker_output_truncated: "模型輸出達固定上限而截斷。",
  worker_budget_reached: "已達預算上限，",
  worker_checkpoint_saved: "已保留最後通過自我試跑的候選稿；剩餘工作尚未完成，仍須正式驗證。",
  worker_no_checkpoint: "尚無可保留的已驗證候選稿。請縮小剩餘工作後繼續。",
  worker_next_reduce_input: "輸入已達模型容量保護界限。保留原始目標、限制與已驗候選，將目前 Stage 縮小後再繼續；不要提高模型或工具預算。",
  worker_next_reduce_output: "模型輸出達固定上限而截斷；已停止且未執行半份工具參數。請從最後通過自試的候選縮小剩餘工作後繼續，不自動重試或提高上限。",
  worker_next_check_candidate: "繼續目前任務，先檢查最後通過自我試跑的候選稿，再完成剩餘驗證。",
  worker_next_try_candidate: "目前沒有通過自我試跑的候選稿。若已有足夠的目標與頁面證據，請保留原有斷言並優先呼叫 update_draft 自試；不足時再做必要探索或請使用者確認。",
  worker_next_no_candidate: "目前沒有通過自我試跑的候選稿。請依已提供的目標完成必要工作；資訊不足時向使用者確認。",
  worker_remaining_work: "剩餘工作：",
} as const;

export function workerNotice(code: keyof typeof workerNotices, params: Record<string, number> = {}): string {
  return workerNotices[code].replace(/\{(\w+)\}/g, (_, name: string) => String(params[name]));
}
