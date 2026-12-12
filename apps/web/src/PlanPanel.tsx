import { useCallback, useEffect, useRef, useState } from 'react';
import { ApiError, errorMessage } from './api';
import { Notice, RunStatusBadge, StatusBadge, SuggestedTags } from './components';
import { batchPublishReady, editableStage, parseStageEditor, PLAN_ACTIVE_POLL_MS, PLAN_IDLE_POLL_MS } from './plan';
import { isActiveRun } from './types';
import type { Draft, EditingSession, Plan, PlanSummary, StageRetryInput, Run, Version, WhippetApi } from './types';
import './platform-preview.css';
import { StageRetryForm } from './StageRetryForm';
import { StageSplitForm } from './StageSplitForm';
import { VersionMarkdown } from './VersionMarkdown';

const planLabels = { draft: '待確認', confirmed: '已暫停，等待繼續確認', running: '逐階段執行中', composed: '已組合，等待驗證／摘要', done: '整批已發佈', stopped: '已停止' };
const stageLabels = { pending: '等待前一階段', authoring: '作者任務中', validating: '驗證中', ready: '就緒', failed: '失敗' };
const actionLabels = { reuse: '複用', modify: '修改', create: '新建' };
function hasPlanActivity(plan: Plan | null | undefined, summary?: PlanSummary | null, validation?: Run, stageRun?: Run) {
  return plan?.status === 'running' || [summary, validation, stageRun].some((run) => run && isActiveRun(run));
}

interface Props {
  api: WhippetApi; testId: string; session: EditingSession; draft: Draft; runs: Run[]; blocked: boolean; visible: boolean;
  onGuardChange: (guarded: boolean) => void; onRun: (run: Run) => void;
  onPublished: (version: Version) => void; onRefresh: () => void;
}
export function PlanPanel({ api, testId, session, draft, runs, blocked, visible, onGuardChange, onRun, onPublished, onRefresh }: Props) {
  const [plan, setPlan] = useState<Plan | null>();
  const [summary, setSummary] = useState<PlanSummary | null>();
  const [validation, setValidation] = useState<Run>();
  const [activeStageRun, setActiveStageRun] = useState<Run>();
  const [fresh, setFresh] = useState(false);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string>();
  const [readError, setReadError] = useState<string>();
  const [summaryError, setSummaryError] = useState<string>();
  const [note, setNote] = useState<string>();
  const [pending, setPending] = useState(false);
  const [conflict, setConflict] = useState(false);
  const [editor, setEditor] = useState<{ text: string; planRevision: number; draftRevision: number }>();
  const [splitEditor, setSplitEditor] = useState<{ plan: Plan; index: number }>();
  const [confirmation, setConfirmation] = useState('');
  const lock = useRef(false);
  const sequence = useRef(0);
  const refreshNow = useRef<((explicit?: boolean) => void) | undefined>(undefined);
  const lastReadActive = useRef(false);
  const activeRuns = runs.filter(isActiveRun).map((run) => `${run.id}:${run.status}`).join(',');
  const mutationController = useRef<AbortController | undefined>(undefined);
  useEffect(() => { onGuardChange(pending || Boolean(editor) || Boolean(splitEditor)); return () => onGuardChange(false); }, [pending, editor, splitEditor, onGuardChange]);
  useEffect(() => () => mutationController.current?.abort(), []);

  const reload = useCallback(async (signal: AbortSignal, explicit = false) => {
    if (lock.current) return;
    const seq = ++sequence.current;
    setLoading(true);
    const current = () => !signal.aborted && sequence.current === seq;
    try {
      const next = await api.getPlan(testId, session.id, signal);
      if (!current()) return;
      let nextSummary: PlanSummary | null | undefined = null;
      let nextValidation: Run | undefined;
      let nextStageRun: Run | undefined;
      const problems: string[] = [];
      if (next) {
        const activeStageRunId = next.stages.find((stage) => stage.status === 'authoring' && stage.authorRunId)?.authorRunId;
        const results = await Promise.allSettled([
          api.getPlanSummary(next.id, signal),
          next.validationRunId ? api.getRun(next.validationRunId, signal) : Promise.resolve(undefined),
          activeStageRunId ? api.getRun(activeStageRunId, signal) : Promise.resolve(undefined),
        ]);
        if (!current()) return;
        const [summaryResult, validationResult, stageRunResult] = results;
        if (summaryResult.status === 'fulfilled') nextSummary = summaryResult.value;
        else { nextSummary = undefined; problems.push(`批次摘要不可用：${errorMessage(summaryResult.reason)}`); }
        if (validationResult.status === 'fulfilled' && (!validationResult.value || (validationResult.value.id === next.validationRunId && validationResult.value.testId === testId && validationResult.value.editingSessionId === session.id))) {
          nextValidation = validationResult.value;
        } else problems.push('Use Case 驗證結果尚未確認。');
        const stageRun = stageRunResult.status === 'fulfilled' ? stageRunResult.value : undefined;
        if (stageRun?.id === activeStageRunId && stageRun?.kind === 'author') nextStageRun = stageRun;
      }
      lastReadActive.current = hasPlanActivity(next, nextSummary, nextValidation, nextStageRun);
      setPlan(next); setSummary(nextSummary); setValidation(nextValidation); setActiveStageRun(nextStageRun);
      setSummaryError(problems.length ? problems.join(' ') : undefined);
      setFresh(true); setReadError(undefined);
      if (explicit) {
        setConflict(false); setConfirmation(''); setError(undefined);
        setNote('已重新讀取 Server 狀態，請重新檢視後操作。');
      }
    } catch (cause) { if (current()) { setFresh(false); setReadError(`Plan 尚未確認可用：${errorMessage(cause)}`); } }
    finally { if (current()) setLoading(false); }
  }, [api, testId, session.id]);

  useEffect(() => {
    if (!visible || pending) { setFresh(false); return; }
    let request: AbortController | undefined;
    let timer: ReturnType<typeof setTimeout> | undefined;
    async function poll(controller: AbortController, explicit: boolean) {
      await reload(controller.signal, explicit);
      if (!controller.signal.aborted) {
        timer = setTimeout(start, activeRuns || lastReadActive.current ? PLAN_ACTIVE_POLL_MS : PLAN_IDLE_POLL_MS);
      }
    }
    function stop() { request?.abort(); clearTimeout(timer); }
    function start(explicit = false) {
      stop();
      if (document.hidden || lock.current) return;
      request = new AbortController();
      void poll(request, explicit);
    }
    refreshNow.current = start;
    start();
    return () => { refreshNow.current = undefined; stop(); };
  }, [visible, pending, activeRuns, draft.revision, session.contextRevision, reload]);

  const checkpointPaused = plan?.status === 'stopped' && plan.error === 'Module 候選已保存，等待人工續接' && plan.stages.some(stage => stage.status === 'authoring');
  const editable = !plan || plan.status === 'draft' || plan.status === 'stopped' && !checkpointPaused;
  const workflow = plan?.workflow;
  const reconciling = workflow?.phase === 'reconciling';
  const disabled = reconciling || !visible || blocked || pending || loading || !fresh || conflict;
  const editorStale = Boolean(editor && (editor.planRevision !== (plan?.revision ?? 0) || editor.draftRevision !== draft.revision));
  const splitStale = Boolean(splitEditor && splitEditor.plan.revision !== plan?.revision);
  const confirmationKey = plan && summary ? JSON.stringify({ plan: { ...plan, workflow: undefined }, summary }) : '';
  const publishReady = !summaryError && batchPublishReady(plan, summary);
  const mayPublish = !disabled && !editor && !splitEditor && publishReady;
  const validationReady = validation?.status === 'succeeded' && validation.id === plan?.validationRunId;
  const maySummarize = !disabled && !editor && !splitEditor && plan?.status === 'composed' && plan.stages.every((stage) => stage.status === 'ready') && validationReady && !(summary && isActiveRun(summary));

  function beginMutation() {
    lock.current = true; sequence.current++;
    setPending(true); setFresh(false); setConfirmation(''); setError(undefined); setNote(undefined);
    const controller = new AbortController();
    mutationController.current = controller;
    return controller;
  }

  function finishMutation(controller: AbortController) {
    lock.current = false;
    if (!controller.signal.aborted) setPending(false);
  }

  async function revalidate() {
    if (!plan || lock.current || disabled || !api.revalidatePlan || !workflow?.actions.includes('revalidate')) return;
    if (!window.confirm('原驗證可能已送出訂單或變更資料。請先核對外部狀態，確認再次執行不會造成重複寫入。確定使用同一份內容重新驗證？')) return;
    const controller = beginMutation();
    try {
      const run = await api.revalidatePlan(plan, crypto.randomUUID(), controller.signal);
      if (controller.signal.aborted) return;
      setNote(`已受理重新驗證，原紀錄保留。新任務 ${run.id}`);
      onRefresh();
    } catch (cause) {
      if (controller.signal.aborted) return;
      setConflict(true);
      setError(cause instanceof ApiError && cause.status === 409 ? '驗證來源已變更，請重新載入。' : '未收到確認，正在查詢原計畫。請核對任務，系統不會自動重送。');
    } finally { finishMutation(controller); }
  }

  async function retryStage(stageId: string, input: StageRetryInput) {
    if (lock.current || disabled || editor || splitEditor || !plan) throw new Error('目前無法重試，請重新確認。');
    const controller = beginMutation();
    try {
      const receipt = await api.retryStage(plan.id, stageId, input, controller.signal);
      if (receipt.testId !== testId || receipt.editingSessionId !== session.id) throw new Error('重試回應所屬範圍不符。');
      if (controller.signal.aborted) return;
      // 冪等回應可能屬於過去的 Plan，寫入完畢後立即以 GET 更新畫面。
      setNote('Server 已接受修復請求，正在同步目前 Plan。');
      onRefresh();
    } catch (cause) {
      if (!controller.signal.aborted) { setConflict(true); setFresh(false); setError(`${errorMessage(cause)} 重試結果需重新確認；不會自動重送或更新 CAS。`); }
      throw cause;
    } finally { finishMutation(controller); }
  }

  async function continueStage(stageId: string, run: Run) {
    if (lock.current || disabled || editor || splitEditor || !plan || !run.authorPartial?.appliedRevision) return;
    const controller = beginMutation();
    try {
      const receipt = await api.continuePlanStage(plan.id, stageId, {planRevision: plan.revision, sourceRunId: run.id, moduleRevision: run.authorPartial.appliedRevision, confirmed: true}, controller.signal);
      if (receipt.testId !== testId || receipt.editingSessionId !== session.id) throw new Error('續接回應所屬範圍不符。');
      if (controller.signal.aborted) return;
      setNote('已接受 Stage 續接；沿用已保存候選與原剩餘額度，不重跑前段。'); onRefresh();
    } catch (cause) {
      if (!controller.signal.aborted) { setConflict(true); setFresh(false); setError(`${errorMessage(cause)} 請重新載入並檢視；不會自動重送或替換 CAS，額度不足時需縮小工作範圍。`); }
    } finally { finishMutation(controller); }
  }

  async function splitStage(stageId: string, input: Parameters<WhippetApi['splitPlanStage']>[2]) {
    if (lock.current || disabled || editor || splitStale || !plan) throw new Error('目前無法拆分，請重新確認。');
    const controller = beginMutation();
    try {
      const receipt = await api.splitPlanStage(plan.id, stageId, input, controller.signal);
      if (receipt.testId !== testId || receipt.editingSessionId !== session.id) throw new Error('拆分回應所屬範圍不符。');
      if (controller.signal.aborted) return;
      setSplitEditor(undefined);
      setNote('已儲存拆分並保留前段成果；尚未開始執行，請檢視各段額度後逐段確認。'); onRefresh();
    } catch (cause) {
      if (!controller.signal.aborted) { setConflict(true); setFresh(false); setError(`${errorMessage(cause)} 拆分結果需重新確認；保留輸入與原 CAS，不會自動重送。`); }
      throw cause;
    } finally { finishMutation(controller); }
  }

  async function mutate(action: 'save' | 'confirm' | 'cancel' | 'summary' | 'publish', throughStageId?: string) {
    if (lock.current || disabled || splitEditor) return;
    const currentPlan = plan;
    if (action === 'save' && (!editor || editorStale || !editable)) return;
    if (action !== 'save' && !currentPlan) return;
    if (action === 'confirm' && (editor || !currentPlan || !['draft', 'confirmed'].includes(currentPlan.status) || currentPlan.baseRevision !== draft.revision)) return;
    if (action === 'cancel' && (currentPlan?.status === 'done' || currentPlan?.status === 'stopped')) return;
    if (action === 'summary' && !maySummarize) return;
    if (action === 'publish' && (!mayPublish || confirmation !== confirmationKey || !summary)) return;
    let stageInputs;
    if (action === 'save') {
      try { stageInputs = parseStageEditor(editor!.text); }
      catch (cause) { setError(`Stage 格式未通過本機檢查，尚未送出：${errorMessage(cause)}`); return; }
    }
    const controller = beginMutation();
    try {
      if (action === 'publish') {
        const result = await api.publishPlan(currentPlan!.id, currentPlan!.revision, summary!.runId, controller.signal);
        if (controller.signal.aborted) return;
        const expected = new Set(summary!.candidates.map((item) => item.versionId));
        if (result.usecaseVersion.testId !== testId || result.usecaseVersion.editingSessionId !== session.id || result.moduleVersions.length !== expected.size || new Set(result.moduleVersions.map((item) => item.id)).size !== expected.size || result.moduleVersions.some((item) => !expected.has(item.id))) throw new Error('發佈回應與確認的批次不符，請重新載入確認結果。');
        onPublished(result.usecaseVersion);
        return;
      }
      if (action === 'summary') {
        const run = await api.requestPlanSummary(currentPlan!.id, currentPlan!.revision, currentPlan!.validationRunId!, controller.signal);
        if (controller.signal.aborted) return;
        if (run.testId !== testId || run.editingSessionId !== session.id || run.authorMode !== 'summary') throw new Error('批次摘要 Run 所屬範圍不符。');
        onRun(run); setNote('Server 已回傳摘要任務；是否可發佈仍以批次摘要的最新判定為準。');
      } else {
        const next = action === 'save'
          ? await api.savePlan(testId, { editingSessionId: session.id, revision: editor!.draftRevision, planRevision: editor!.planRevision, stages: stageInputs! }, controller.signal)
          : action === 'confirm' ? await api.confirmPlan(currentPlan!.id, currentPlan!.revision, controller.signal, throughStageId)
          : await api.cancelPlan(currentPlan!.id, currentPlan!.revision, controller.signal);
        if (controller.signal.aborted) return;
        if (next.testId !== testId || next.editingSessionId !== session.id) throw new Error('Plan 回應所屬範圍不符。');
        setEditor(undefined);
        setNote(`Server 回傳 Plan r${next.revision}：${planLabels[next.status]}。${action === 'cancel' ? '取消後仍須等待 Worker 回收，不表示名額已釋放。' : ''}`);
      }
      onRefresh();
    } catch (cause) {
      if (controller.signal.aborted) return;
      setConflict(true); setFresh(false);
      setError(`${errorMessage(cause)} ${cause instanceof ApiError && cause.status === 409 ? '狀態或版本衝突。' : '未確認操作成功。'}請重新載入並檢視後再決定；不會自動重送或更新 CAS revision。`);
    } finally { finishMutation(controller); }
  }

  return <section className="plan-panel" aria-label="Use Case Plan 與整批發佈">
    <header className="platform-heading"><div><h3>測試計畫</h3></div><button className="button secondary compact" disabled={pending || !visible} onClick={() => refreshNow.current?.(true)}>重新載入</button></header>
    {error ? <Notice message={error} /> : null}{readError ? <Notice message={readError} /> : null}{note ? <p role="status">{note}</p> : null}
    {activeRuns || hasPlanActivity(plan, summary, validation, activeStageRun) ? <p className="inline-hint">任務會在背景繼續，返回時會同步目前進度。</p> : null}
    {loading && plan === undefined ? <p role="status">正在讀取 Plan…</p> : null}
    {plan === null && fresh ? <p>在對話中描述測試流程，AI 擬定的步驟會顯示在這裡。</p> : null}
    {plan ? <><p className="identifier">{checkpointPaused ? '已暫停，等待候選續接' : planLabels[plan.status]} · Plan r{plan.revision} · 草稿基底 r{plan.baseRevision}</p>
      <p>{plan.stages.filter((stage) => stage.status === 'ready').length} / {plan.stages.length} 階段就緒</p>
      {reconciling ? <p role="status">{workflow.delayed ? '對帳已超過一分鐘。' : ''}正在查詢原任務並等待回收，請勿重跑。追蹤 ID {workflow.taskId ?? workflow.runId}</p>
        : workflow?.reasonCode === 'lease_expired' ? <section><p>租約已逾期，原驗證已取消。網站可能已變更，請先核對外部狀態。原任務 {workflow.runId}</p>
          {workflow.actions.includes('revalidate') && api.revalidatePlan ? <button className="button primary" disabled={disabled || Boolean(editor || splitEditor)} onClick={() => void revalidate()}>以原{workflow.stageId ? '候選' : '計畫'}重新驗證</button> : null}</section>
        : workflow?.reasonCode === 'user_cancelled' ? <p>已依要求停止，不會自動續跑。</p>
        : workflow?.reasonCode === 'result_unknown' ? <p>結果尚未確認，請核對原任務與網站狀態。</p>
        : plan.error ? checkpointPaused ? <p role="status">{plan.error}</p> : <Notice message={plan.error} /> : null}
      <ol className="platform-stages">{plan.stages.map((stage, index) => { const authorRun = stage.authorRunId === activeStageRun?.id ? activeStageRun : runs.find((run) => run.id === stage.authorRunId && run.kind === 'author'); return <li key={stage.id}><div className="platform-heading"><h4>{index + 1}. {stage.title} · {actionLabels[stage.action]}</h4><strong>{checkpointPaused && stage.status === 'authoring' ? '等待人工續接' : stageLabels[stage.status]}</strong></div>
        <p className="identifier">{stage.module?.slug ?? stage.moduleTestId ?? '待建立 Module'} · 固定來源版本 {stage.moduleVersionId ?? '新建'}</p>
        {stage.candidateVersionId ? <p className="identifier">候選版本 {stage.candidateVersionId}（尚未發佈）</p> : null}
        <details><summary>參數與回傳綁定</summary><pre className="plan-json">{JSON.stringify(stage.args, null, 2)}</pre><p>綁定別名：{stage.bind || '未設定'}</p></details>
        {stage.authorRunId ? <p className="identifier">Author Run {stage.authorRunId}</p> : null}{stage.validationRunId ? <p className="identifier">Validation Run {stage.validationRunId}</p> : null}
        {stage.error ? <Notice message={stage.error} /> : null}
        {checkpointPaused && stage.status === 'authoring' && authorRun?.authorPartial?.reason === 'checkpoint_saved' ? <section className="platform-card" aria-label="Stage 候選續接"><h5>候選已保存，等待人工續接</h5><p className="summary-content">{authorRun.authorPartial.nextStep}</p><p>沿原 Stage、已驗前段與父契約繼續，只使用原剩餘額度；自試通過尚未代表正式驗證或可發佈。</p><button className="button primary" disabled={disabled || Boolean(editor) || Boolean(splitEditor)} onClick={() => { void continueStage(stage.id, authorRun); }}>確認續接此 Stage</button><p>Server 已在回收後暫停；送出時仍會重新核對。</p></section> : null}
        {stage.decomposition ? <p>由 {stage.decomposition.sourceStageId} 拆分 · 第 {stage.decomposition.ordinal}／{stage.decomposition.count} 段 · 上限 {stage.decomposition.budget.maxModelRequests} 次模型請求、{stage.decomposition.budget.maxToolCalls} 次工具、{stage.decomposition.budget.maxDurationMs / 1000} 秒。</p> : null}
        {['draft', 'confirmed'].includes(plan.status) && stage.status === 'pending' && stage.action === 'create' && !stage.decomposition ? <button className="button secondary" disabled={disabled || Boolean(editor) || Boolean(splitEditor)} onClick={() => setSplitEditor({ plan, index })}>拆分此 Stage 並保留進度</button> : null}
        {(stage.status === 'failed' || (stage.status === 'ready' && index === plan.stages.length - 1 && plan.status === 'stopped' && Boolean(plan.validationRunId))) && stage.action !== 'reuse' ? <StageRetryForm api={api} planId={plan.id} stageId={stage.id} planRevision={plan.revision} visible={visible} blocked={disabled || Boolean(editor) || Boolean(splitEditor) || plan.status !== 'stopped'} onSubmit={retryStage} /> : null}</li>; })}</ol>
      <div className="action-row"><button className="button primary" disabled={disabled || Boolean(editor) || Boolean(splitEditor) || !['draft', 'confirmed'].includes(plan.status) || plan.baseRevision !== draft.revision} onClick={() => { void mutate('confirm'); }}>{plan.status === 'confirmed' ? '確認並繼續剩餘 Stage' : '確認 Plan 並開始'}</button>
        <button className="button secondary" disabled={disabled || Boolean(editor) || Boolean(splitEditor) || !['draft', 'confirmed'].includes(plan.status) || plan.baseRevision !== draft.revision || !plan.stages.some(stage => stage.status === 'pending')} onClick={() => { void mutate('confirm', plan.stages.find(stage => stage.status === 'pending')?.id); }}>確認並只執行下一個 Stage</button>
        <button className="button secondary" disabled={disabled || Boolean(editor) || Boolean(splitEditor) || (plan.status === 'done' || plan.status === 'stopped' && !checkpointPaused)} onClick={() => { void mutate('cancel'); }}>停止 Plan</button></div>
      {plan.status === 'stopped' ? <p className="inline-hint">{checkpointPaused ? '候選已保存，不會自動續接；可確認沿原剩餘額度繼續，或停止 Plan。' : '已停止，不會自動重跑。失敗 Stage 或整體驗證失敗後的末段可先查詢人工修復資格；修訂整份 Plan 則須儲存後重新確認。'}</p> : null}
      {plan.status === 'draft' && plan.baseRevision !== draft.revision ? <p className="blocked-hint">Plan 基底與目前草稿不同，請重新載入草稿並修訂計畫。</p> : null}
    </> : null}
    {splitEditor ? <StageSplitForm plan={splitEditor.plan} index={splitEditor.index} disabled={disabled || splitStale} onSubmit={splitStage} onClose={() => setSplitEditor(undefined)} /> : null}
    {splitStale ? <p className="blocked-hint">Server 的 Plan 已更新。請保留需要的內容，再以目前 Plan 開啟拆分。</p> : null}
    {plan?.stages.some(stage => stage.decomposition) ? <p className="inline-hint">此 Plan 已固定拆分額度，保留各段進度；整份重寫與子段重試不會重新分配額度。可繼續確認未執行且尚未拆分的工作，或停止 Plan。</p> : null}
    {editor || (editable && fresh && !plan?.stages.some(stage => stage.decomposition)) ? <div className="plan-editor">{!editor ? <button className="button secondary" disabled={disabled || Boolean(splitEditor)} onClick={() => setEditor({ text: JSON.stringify(plan?.stages.map(editableStage) ?? [], null, 2), planRevision: plan?.revision ?? 0, draftRevision: draft.revision })}>{plan ? '修訂 Stage' : '建立 Plan'}</button> : <>
      <label className="platform-field">Stage JSON（未儲存）<textarea rows={14} value={editor.text} disabled={pending} onChange={(event) => setEditor({ ...editor, text: event.target.value })} /></label>
      <p className="inline-hint">1–32 個線性 Stage；欄位 id、title、action（reuse/modify/create）、args、bind。複用／修改指定 moduleVersionId；新建指定 module（slug/moduleKind/description）。儲存不會開始執行。</p>
      <p className="muted">編輯基底：Plan r{editor.planRevision} / 草稿 r{editor.draftRevision}；重新載入不會替換這份編輯的 CAS 值。</p>
      {editorStale || !editable ? <p className="blocked-hint">Server 的 Plan 或草稿已更新。本機輸入仍保留，請核對目前版本再編輯。</p> : null}
      <div className="action-row"><button className="button primary" disabled={disabled || editorStale || !editable || Boolean(splitEditor)} onClick={() => { void mutate('save'); }}>儲存 Plan</button><button className="button quiet" disabled={pending} onClick={() => setEditor(undefined)}>放棄本機 Plan 編輯</button></div>
    </>}</div> : null}
    {plan ? <section className="platform-card"><h3>整批驗證與摘要</h3>
      {validation ? <RunStatusBadge run={validation} /> : <p>尚未取得 Use Case 真實驗證結果。</p>}
      {summaryError ? <Notice message={summaryError} /> : null}
      <button className="button secondary" disabled={!maySummarize} onClick={() => { void mutate('summary'); }}>要求整批摘要</button>
      <p className="inline-hint">只請求摘要，不重跑驗證；Server 仍核對每個候選與 Worker 回收狀態。</p>
      {summary ? <><StatusBadge status={summary.status} /><p className="identifier">摘要 Run {summary.runId} · Plan r{summary.planRevision}</p>
        {summary.stale || summary.planRevision !== plan.revision || summary.planId !== plan.id ? <p className="blocked-hint">此摘要已過期或不屬於目前 Plan，不可發佈。</p> : null}
        <h4>本批次候選 Module（{summary.candidates.length}）</h4>
        {summary.candidates.length ? <ul>{summary.candidates.map((item) => <li className="identifier" key={item.versionId}>{item.name} · @lib/{item.slug} · {item.moduleKind} · r{item.revision}<br />候選 {item.versionId}<details><summary>批次綁定</summary>Test {item.testId}<br />Bundle {item.bundleHash}</details></li>)}</ul> : <p>此批次沒有新建／修改候選；複用版本不重新發佈。</p>}
        <h4>整批摘要</h4><VersionMarkdown text={summary.description ?? '摘要尚未完成。'} /><p className="summary-content">{summary.backgroundSummary ?? '尚無背景摘要。'}</p>{summary.message ? <p className="summary-content">{summary.message}</p> : null}
        {!summary.stale && summary.status === 'succeeded' ? <SuggestedTags tags={summary.suggestedTags} /> : null}
        <details><summary>批次識別</summary><code className="identifier">{summary.batchHash}</code></details>
      </> : <p>尚無可讀取的整批摘要；不使用單一 Test 摘要替代。</p>}
      {!publishReady ? <p className="blocked-hint">整批候選／摘要／發佈資格尚未確認，不可發佈。</p> : null}
      {publishReady ? <p className="inline-hint">本批次以 AI 產生的版本會各自保留對話，供 Workspace 內使用者從版本詳情查看。</p> : null}
      <label className="checkbox-label"><input type="checkbox" checked={Boolean(confirmationKey) && confirmation === confirmationKey} disabled={!mayPublish} onChange={(event) => setConfirmation(event.target.checked ? confirmationKey : '')} />我已檢視全部候選清單與整批摘要，確認一起發佈 Use Case 與候選 Module。</label>
      <button className="button primary" disabled={!mayPublish || confirmation !== confirmationKey} onClick={() => { void mutate('publish'); }}>確認整批發佈</button>
    </section> : null}
  </section>;
}
