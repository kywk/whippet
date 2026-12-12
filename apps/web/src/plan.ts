import type { Plan, PlanStageInput, PlanSummary } from './types';

export const PLAN_ACTIVE_POLL_MS = 3_000;
export const PLAN_IDLE_POLL_MS = 30_000;

export function editableStage(stage: PlanStageInput): PlanStageInput {
  return { id: stage.id, title: stage.title, action: stage.action,
    ...(stage.action !== 'create' && stage.moduleTestId ? { moduleTestId: stage.moduleTestId } : {}),
    ...(stage.action !== 'create' && stage.moduleVersionId ? { moduleVersionId: stage.moduleVersionId } : {}),
    ...(stage.module ? { module: { slug: stage.module.slug, moduleKind: stage.module.moduleKind, description: stage.module.description } } : {}),
    args: stage.args, ...(stage.bind ? { bind: stage.bind } : {}) };
}

export function parseStageEditor(text: string, priorStageIDs: Iterable<string> = []): PlanStageInput[] {
  const value: unknown = JSON.parse(text);
  if (!Array.isArray(value) || value.length < 1 || value.length > 32) throw new Error('Plan 必須包含 1–32 個 Stage。');
  const seen = new Set<string>(priorStageIDs);
  const object = (item: unknown): item is Record<string, unknown> => Boolean(item && typeof item === 'object' && !Array.isArray(item));
  for (const item of value) {
    if (!object(item) || Object.keys(item).some((key) => !['id', 'title', 'action', 'moduleTestId', 'moduleVersionId', 'module', 'args', 'bind'].includes(key))) throw new Error('Stage 只可編輯 id/title/action/moduleTestId/moduleVersionId/module/args/bind，不可送出執行狀態。');
    if (typeof item.id !== 'string' || !item.id.trim() || item.id.length > 64 || seen.has(item.id) || typeof item.title !== 'string' || !item.title.trim()) throw new Error('Stage id 必須唯一且非空，title 不可空白。');
    if (!['reuse', 'modify', 'create'].includes(String(item.action))) throw new Error('Stage action 僅支援 reuse、modify、create。');
    if (item.action === 'create') {
      const module = item.module;
      if (!object(module) || Object.keys(module).some((key) => !['slug', 'moduleKind', 'description'].includes(key)) || typeof module.slug !== 'string' || !/^[a-z][a-z0-9-]{0,63}$/.test(module.slug) || !['setup', 'step', 'page'].includes(String(module.moduleKind)) || typeof module.description !== 'string' || item.moduleVersionId !== undefined || item.moduleTestId !== undefined) throw new Error('新建 Stage 需合法 slug、moduleKind、description，不可指定既有模組版本。');
    } else if (typeof item.moduleVersionId !== 'string' || !item.moduleVersionId.trim() || item.module !== undefined) throw new Error('複用／修改 Stage 需固定 moduleVersionId，不可提供新建 module。');
    if (item.moduleTestId !== undefined && typeof item.moduleTestId !== 'string') throw new Error('moduleTestId 必須是字串。');
    if (item.bind !== undefined && typeof item.bind !== 'string') throw new Error('bind 必須是字串。');
    if (!object(item.args)) throw new Error('args 必須是參數物件。');
    for (const [key, arg] of Object.entries(item.args)) {
      if (['page', '__proto__', 'prototype', 'constructor'].includes(key) || !object(arg)) throw new Error('參數不可覆寫 page 或保留鍵。');
      if (arg.kind === 'binding') {
        if (Object.keys(arg).some((key) => !['kind', 'stageId', 'path'].includes(key)) || typeof arg.stageId !== 'string' || !seen.has(arg.stageId) || !Array.isArray(arg.path) || arg.path.some((part) => typeof part !== 'string' || ['__proto__', 'prototype', 'constructor'].includes(part))) throw new Error('binding 只能引用前面 Stage，path 必須是安全字串陣列。');
      } else if (arg.kind !== 'literal' || !Object.hasOwn(arg, 'value') || Object.keys(arg).some((key) => !['kind', 'value'].includes(key))) throw new Error('參數需為 literal/value 或 binding/stageId/path。');
    }
    seen.add(item.id);
  }
  return (value as PlanStageInput[]).map(editableStage);
}

export function batchPublishReady(plan: Plan | null | undefined, summary: PlanSummary | null | undefined): boolean {
  if (!plan || !summary || plan.status !== 'composed' || summary.planId !== plan.id || summary.planRevision !== plan.revision || summary.status !== 'succeeded' || summary.stale || !summary.publishReady || !summary.description?.trim() || !summary.backgroundSummary?.trim()) return false;
  // Verify that the visible batch lists every create/modify candidate, never reuse.
  const expected = new Map<string, string>();
  for (const stage of plan.stages) {
    if (stage.status !== 'ready') return false;
    if (stage.action !== 'reuse') {
      if (!stage.candidateVersionId || !stage.moduleTestId) return false;
      expected.set(stage.candidateVersionId, stage.moduleTestId);
    }
  }
  return expected.size === summary.candidates.length && new Set(summary.candidates.map((item) => item.versionId)).size === summary.candidates.length && summary.candidates.every((item) => expected.get(item.versionId) === item.testId);
}

export function validRepairContent(content: string): boolean {
  // UTF-16 lone surrogates cannot represent valid UTF-8 scalar values.
  return Boolean(content.trim()) && !content.includes('\0') && Array.from(content).length <= 16000 && !/[\uD800-\uDBFF](?![\uDC00-\uDFFF])|(?<![\uD800-\uDBFF])[\uDC00-\uDFFF]/u.test(content);
}

const phaseActions: Record<string, string[]> = {
  preparing: ['cancel', 'view_progress'], running: ['cancel', 'view_progress'],
  awaiting_input: ['reply', 'open_similar'], awaiting_confirmation: ['confirm_plan', 'edit_plan'],
  reconciling: ['refresh', 'view_evidence'],
  blocked: ['revalidate', 'retry_author', 'continue', 'retry_summary', 'view_difference'],
  ready_to_publish: ['review', 'publish'], published: ['run_version', 'edit'],
};

const reasons: Record<string, string> = {
  intent_rejected: '需求未受理，已保留草稿。請補充測試範圍與預期。',
  rate_limited: 'AI 服務暫時限流，已保留進度。請稍後查詢。',
  invalid_output: 'AI 回覆格式不符，已保留上次草稿。請核對需求或聯絡管理員。',
  budget_exhausted: '可用額度已用完，已保留目前成果。請縮小範圍或聯絡管理員。',
  site_unreachable: '無法連線至測試網站，請管理員確認網址與連線設定。',
  assertion_failed: '驗收結果與預期不符。保留原預期與失敗紀錄，請核對差異。',
  user_cancelled: '已依要求停止，原紀錄保留，不會自動續跑。',
  lease_expired: '租約已逾期，原驗證仍為取消。請先查核網站是否已建立訂單或變更資料。',
  result_unknown: '結果尚未確認，請先查核網站上的訂單與資料，切勿重送。',
  missing_report: '缺少驗證報告，請查詢原任務，暫時無法發佈。',
  snapshot_mismatch: '版本或設定已變更，舊紀錄保留。請重新載入並核對。',
  gateway_unavailable: '服務暫時無法連線，請查詢原任務。',
  gateway_capability_mismatch: '執行環境不支援這項工作，請聯絡管理員。',
  locator_failed: '找不到畫面元素，請核對失敗步驟與原始報告。',
};

export function planControls(plan: Plan, revision: number, contextRevision?: number) {
  const w = plan.workflow;
  const stage = plan.stages.find(s => s.status !== 'ready');
  const reason = w?.reasonCode;
  const known = !!w && w.sequence > 0 && Number.isFinite(Date.parse(w.lastProgressAt)) &&
    w.completedStages === (stage ? plan.stages.indexOf(stage) : plan.stages.length) && w.stageId === stage?.id &&
    Object.hasOwn(phaseActions, w.phase) && w.actions.every(a => phaseActions[w.phase].includes(a)) &&
    (reason === undefined || Object.hasOwn(reasons, reason));
  const current = known && w.revision === revision && w.contextRevision === contextRevision &&
    plan.baseRevision === revision && plan.contextRevision === contextRevision;
  const allows = (action: string) => current && w.actions.includes(action);
  const stopped = plan.status === 'stopped' && plan.error !== 'cancelled';
  const review = plan.status === 'draft' || plan.status === 'confirmed';
  const source = stage?.validationRunId ?? stage?.authorRunId;
  const blocked = current && w.phase === 'blocked' && w.actions.length === 1;
  const stageSource = stopped && !plan.validationRunId && blocked && !!source && source === w.runId && !!stage?.moduleTestId && stage.action !== 'reuse';
  const safeRetry = !reason || ['invalid_output', 'rate_limited', 'site_unreachable', 'locator_failed'].includes(reason);
  const difference = reason === 'assertion_failed' || !!w?.actions.includes('view_difference');
  const message = !known ? '無法辨識目前進度，已停用操作。請重新載入。'
    : w.phase === 'reconciling' ? (reason === 'user_cancelled' ? '取消中，正在等待回收。' : '正在核對這次執行結果並等待回收。') +
      (w.delayed ? '已超過一分鐘。' : '') + '請先查核網站是否已變更，切勿重送。'
    : !current ? reasons.snapshot_mismatch : reason ? reasons[reason]
    : !w.actions.length && w.phase !== 'published' ? '已保留進度，目前沒有可用操作。請聯絡工作區管理員。'
    : undefined;
  return {
    known, current, message, stage, difference,
    active: !!w && ['running', 'preparing', 'reconciling'].includes(w.phase),
    confirm: review && !reason && allows('confirm_plan'), edit: review && !reason && allows('edit_plan'),
    cancel: plan.status !== 'stopped' && plan.status !== 'done' && allows('cancel') && (!reason || reason === 'rate_limited'),
    publish: !reason && allows('publish'),
    retry: stageSource && safeRetry && allows('retry_author') && stage?.status === 'failed',
    resume: stageSource && !reason && allows('continue') && stage?.status === 'authoring' && !stage.validationRunId,
    revalidate: stopped && blocked && reason === 'lease_expired' && allows('revalidate') && !!w.runId &&
      (stage ? stageSource && stage.status === 'failed' && stage.validationRunId === w.runId &&
        !!w.candidateVersionId && w.candidateVersionId === stage.candidateVersionId
        : !!w.bundleHash && plan.validationRunId === w.runId),
    retrySummary: blocked && safeRetry && allows('retry_summary') && plan.status === 'composed',
  };
}

export function summaryMatches(plan: Plan, summary?: PlanSummary | null) {
  return !!summary && !summary.stale && summary.planRevision === plan.revision &&
    summary.planId === plan.id && summary.runId === plan.workflow?.runId;
}

// Read sequence changes on every GET. Only evidence and permissions bind human approval.
export function batchKey(plan: Plan, summary: PlanSummary, report: string, updated: string) {
  return JSON.stringify([{ ...plan, workflow: undefined }, summary, report, updated]);
}

export function olderWorkflow(old: Plan | undefined, next: Plan | null) {
  return old && next && old.id === next.id && old.editingSessionId === next.editingSessionId &&
    old.workflow && next.workflow && next.workflow.sequence < old.workflow.sequence;
}
