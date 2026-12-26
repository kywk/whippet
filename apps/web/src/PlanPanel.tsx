import { usePlanReview } from './InteractiveReview';
import { useCallback, useEffect, useRef, useState } from 'react';
import { ApiError, errorMessage, resolveReportUrl } from './api';
import { Notice, ReportLink, RunStatusBadge, StatusBadge, SuggestedTags } from './components';
import { batchKey, planControls, olderWorkflow, summaryMatches, batchPublishReady, editableStage, parseStageEditor, PLAN_ACTIVE_POLL_MS, PLAN_IDLE_POLL_MS } from './plan';
import { isActiveRun } from './types';
import type { Draft, EditingSession, Plan, PlanSummary, Run, Version, WhippetApi } from './types';
import './platform-preview.css';
import { PlanRecovery, type Recovery } from './PlanRecovery';
import { StageSplitForm } from './StageSplitForm';
import { VersionMarkdown } from './VersionMarkdown';

const planLabels = { draft: '待確認', confirmed: '已暫停，等待繼續確認', running: '逐階段執行中', composed: '已組合，等待驗證／摘要', done: '整批已發佈', stopped: '已停止' };
const stageLabels = { pending: '等待前一階段', authoring: '作者任務中', waiting_approval: '待核准驗證', validating: '驗證中', ready: '就緒', failed: '失敗' };
const actionLabels = { reuse: '複用', modify: '修改', create: '新建' };
function hasPlanActivity(plan: Plan | null | undefined, summary?: PlanSummary | null, validation?: Run) {
  return (plan?.workflow && ['preparing', 'running', 'reconciling'].includes(plan.workflow.phase)) || plan?.status === 'running' || [summary, validation].some((run) => run && isActiveRun(run));
}

interface Props {
  api: WhippetApi; apiBase: string; testId: string; session: EditingSession; draft: Draft; runs: Run[]; blocked: boolean; visible: boolean;
  onGuardChange: (guarded: boolean) => void; onRun: (run: Run) => void;
  onPublished: (version: Version) => void; onRefresh: () => void;
}
export function PlanPanel({ api, apiBase, testId, session, draft, runs, blocked, visible, onGuardChange, onRun, onPublished, onRefresh }: Props) {
  const [plan, setPlan] = useState<Plan | null>();
  const [summary, setSummary] = useState<PlanSummary | null>();
  const [validation, setValidation] = useState<Run>();
  const lastPlan = useRef<Plan | undefined>(undefined);
  const [fresh, setFresh] = useState(false);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string>();
  const [readError, setReadError] = useState<string>();
  const [summaryError, setSummaryError] = useState<string>();
  const [note, setNote] = useState<string>();
  const [pending, setPending] = useState(false);
  const [conflict, setConflict] = useState(false);
  const [editor, setEditor] = useState<{ text: string; planId?: string; contextRevision?: number; planRevision: number; draftRevision: number }>();
  const [splitEditor, setSplitEditor] = useState<{ plan: Plan; index: number }>();
  const [confirmation, setConfirmation] = useState('');
  const lock = useRef(false);
  const sequence = useRef(0);
  const refreshNow = useRef<((explicit?: boolean) => void) | undefined>(undefined);
  const denied = useRef(false);
  const needsRetry = useRef(false);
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
      if (olderWorkflow(lastPlan.current, next)) throw new Error('收到較舊的進度，請重新查詢。');
      const problems: string[] = [];
      if (next) {
        const results = await Promise.allSettled([
          api.getPlanSummary(next.id, signal),
          next.validationRunId ? api.getRun(next.validationRunId, signal) : Promise.resolve(undefined),
        ]);
        if (!current()) return;
        for (const response of results) {
          if (response.status === 'rejected' && response.reason instanceof ApiError && [401, 403].includes(response.reason.status)) throw response.reason;
        }
        const [summaryResult, validationResult] = results;
        if (summaryResult.status === 'fulfilled') nextSummary = summaryResult.value;
        else { nextSummary = undefined; problems.push(`批次摘要不可用：${errorMessage(summaryResult.reason)}`); }
        if (validationResult.status === 'fulfilled' && (!validationResult.value || (validationResult.value.kind === 'validation' && validationResult.value.workspaceId === session.workspaceId && validationResult.value.draftRevision === next.baseRevision && validationResult.value.id === next.validationRunId && validationResult.value.testId === testId && validationResult.value.editingSessionId === session.id))) {
          nextValidation = validationResult.value;
        } else problems.push('Use Case 驗證結果尚未確認。');
      }
      needsRetry.current = problems.length > 0;
      lastReadActive.current = hasPlanActivity(next, nextSummary, nextValidation);
      denied.current = false;
      setPlan(next); setSummary(nextSummary); setValidation(nextValidation); lastPlan.current = next ?? undefined;
      setSummaryError(problems.length ? problems.join(' ') : undefined);
      setFresh(true); setReadError(undefined);
      if (explicit) {
        setConflict(false); setConfirmation(''); setError(undefined);
        setNote('已重新讀取 Server 狀態，請重新檢視後操作。');
      }
    } catch (cause) {
      if (!current()) return;
      setFresh(false); setConfirmation(''); lastReadActive.current = true; needsRetry.current = true;
      if (cause instanceof ApiError && [401, 403].includes(cause.status)) {
        denied.current = true;
        setPlan(undefined); setValidation(undefined); setSummary(undefined); setEditor(undefined); setSplitEditor(undefined);
        setReadError('無權讀取計畫，請聯絡工作區管理員。');
      } else setReadError('進度無法確認，已停用操作。重新連線中，請重新載入。');
    }
    finally { if (current()) setLoading(false); }
  }, [api, testId, session.id, session.workspaceId]);

  useEffect(() => {
    if (!visible || pending) { setFresh(false); return; }
    let request: AbortController | undefined;
    let timer: ReturnType<typeof setTimeout> | undefined;
    async function poll(controller: AbortController, explicit: boolean) {
      await reload(controller.signal, explicit);
      if (!controller.signal.aborted && !denied.current && (session.workflowSequence == null || needsRetry.current)) {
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
    function reconnect() { start(); }
    function offline() { stop(); setFresh(false); setConfirmation(''); setReadError('重新連線中，已保留上次進度。'); }
    window.addEventListener('online', reconnect);
    window.addEventListener('offline', offline);
    refreshNow.current = start;
    start();
    return () => {
      window.removeEventListener('online', reconnect);
      window.removeEventListener('offline', offline);
      refreshNow.current = undefined; stop(); };
  }, [visible, pending, activeRuns, draft.revision, session.contextRevision, session.workflowSequence, reload]);

  const controls = plan && planControls(plan, draft.revision, session.contextRevision);
  const editable = (plan === null && !activeRuns && !session.pendingRunIds.length) || controls?.edit && plan?.status === 'draft';
  const locked = !visible || blocked || pending || loading || !fresh || conflict || !navigator.onLine ||
    session.status !== 'active' || (plan !== null && !controls?.current) || !!summaryError;
  const editing = !!(editor || splitEditor);
  const external = usePlanReview(api, session, plan, visible, locked || editing || session.reclaimPending,
    () => { refreshNow.current?.(true); onRefresh(); });
  const disabled = external.blocked || locked || session.reclaimPending;
  const saveDisabled = locked || session.reclaimPending || (external.blocked && !external.canSave);
  const editorStale = Boolean(editor && (editor.planId !== plan?.id || editor.contextRevision !== session.contextRevision || editor.planRevision !== (plan?.revision ?? 0) || editor.draftRevision !== draft.revision));
  const splitStale = Boolean(splitEditor && (splitEditor.plan.revision !== plan?.revision || splitEditor.plan.id !== plan?.id || !controls?.edit));
  const report = validation?.status === 'succeeded' && validation.id === plan?.validationRunId &&
    draft.validationRunId === validation.id && draft.validationStatus === 'succeeded' && resolveReportUrl(validation.reportUrl, apiBase, location.href);
  const related = plan && summaryMatches(plan, summary);
  const publishReady = controls?.publish && related && report && batchPublishReady(plan, summary);
  const confirmationKey = publishReady && plan && summary && report ? batchKey(plan, summary, report, draft.updatedAt) : '';
  const mayPublish = !disabled && !editing && publishReady;
  const maySummarize = controls?.retrySummary && related && report && (summary?.status === 'failed' || summary?.status === 'timed_out');
  useEffect(() => {
    if (!publishReady || !visible || blocked || session.reclaimPending || !fresh || summaryError) setConfirmation('');
    else setConfirmation(previous => previous === confirmationKey ? previous : '');
  }, [confirmationKey, publishReady, visible, blocked, session.reclaimPending, fresh, summaryError]);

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

  async function recover(request: Recovery) {
    if (lock.current || disabled || editing || !plan) return;
    const controller = beginMutation();
    try {
      const note = await request(controller.signal);
      if (controller.signal.aborted) return;
      setNote(note); onRefresh();
    } catch (cause) {
      if (controller.signal.aborted) return;
      setConflict(true);
      setError(cause instanceof ApiError && [401, 403].includes(cause.status) ? '操作權限不足，請聯絡工作區管理員。'
        : `${errorMessage(cause)} 請重新載入並檢視原紀錄，不會自動重送。`);
    } finally { finishMutation(controller); }
  }

  async function splitStage(stageId: string, input: Parameters<WhippetApi['splitPlanStage']>[2]) {
    if (lock.current || disabled || editor || !splitEditor || splitStale || !plan || !controls?.edit) throw new Error('目前無法拆分，請重新確認。');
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
    if (lock.current || locked || splitEditor || (action !== 'cancel' && (action === 'save' ? saveDisabled : disabled))) return;
    const currentPlan = plan;
    if (action === 'save' && (!editor || editorStale || !editable)) return;
    if (action !== 'save' && !currentPlan) return;
    if (action === 'confirm' && (!controls?.confirm || editor || !currentPlan || !['draft', 'confirmed'].includes(currentPlan.status) || currentPlan.baseRevision !== draft.revision)) return;
    if (action === 'cancel' && !controls?.cancel) return;
    if (action === 'summary' && (!maySummarize || editing)) return;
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
        if (result.usecaseVersion.validationRunId !== currentPlan!.validationRunId || result.usecaseVersion.summaryRunId !== summary!.runId || result.usecaseVersion.testId !== testId || result.usecaseVersion.editingSessionId !== session.id || result.moduleVersions.length !== expected.size || new Set(result.moduleVersions.map((item) => item.id)).size !== expected.size || result.moduleVersions.some((item) => !expected.has(item.id))) throw new Error('發佈回應與確認的批次不符，請重新載入確認結果。');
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
    <header className="platform-heading"><div><h3>測試計畫</h3></div><button className="button secondary compact" disabled={pending || !visible} onClick={() => { refreshNow.current?.(true); onRefresh(); }}>重新載入</button></header>
    {error ? <Notice message={error} /> : null}{readError ? <Notice message={readError} /> : null}{note ? <p role="status">{note}</p> : null}
    {session.reclaimPending && !controls?.active && <p>正在等待回收，請稍後重新載入。</p>}
    {activeRuns || hasPlanActivity(plan, summary, validation) ? <p className="inline-hint">任務會在背景繼續，返回時會同步目前進度。</p> : null}
    {loading && plan === undefined ? <p role="status">正在讀取 Plan…</p> : null}
    {external.content}
    {plan === null && fresh && !external.content ? <p>在對話中描述測試流程，AI 擬定的步驟會顯示在這裡。</p> : null}
    {plan && controls ? <><p className="identifier">{planLabels[plan.status]} · Plan r{plan.revision} · 草稿基底 r{plan.baseRevision}</p>
      <p>{plan.stages.filter(stage => stage.status === 'ready').length} / {plan.stages.length} 階段就緒</p>
      {visible && <PlanRecovery plan={plan} controls={controls} disabled={disabled || editing} validation={validation}
        api={api} apiBase={apiBase} workspace={session.workspaceId} submit={recover} />}
      <ol className="platform-stages">{plan.stages.map((stage, index) => <li key={stage.id}><div className="platform-heading"><h4>{index + 1}. {stage.title} · {actionLabels[stage.action]}</h4><strong>{controls.resume && stage.status === 'authoring' ? '等待人工續接' : stageLabels[stage.status]}</strong></div>
        <p className="identifier">{stage.module?.slug ?? stage.moduleTestId ?? '待建立 Module'} · 固定來源版本 {stage.moduleVersionId ?? '新建'}</p>
        {stage.candidateVersionId ? <p className="identifier">候選版本 {stage.candidateVersionId}（尚未發佈）</p> : null}
        <details><summary>參數與回傳綁定</summary><pre className="plan-json">{JSON.stringify(stage.args, null, 2)}</pre><p>綁定別名：{stage.bind || '未設定'}</p></details>
        {stage.authorRunId ? <p className="identifier">Author Run {stage.authorRunId}</p> : null}{stage.validationRunId ? <p className="identifier">Validation Run {stage.validationRunId}</p> : null}
        {stage.error ? <Notice message={stage.error} /> : null}
        {stage.decomposition ? <p>由 {stage.decomposition.sourceStageId} 拆分 · 第 {stage.decomposition.ordinal}／{stage.decomposition.count} 段 · 上限 {stage.decomposition.budget.maxModelRequests} 次模型請求、{stage.decomposition.budget.maxToolCalls} 次工具、{stage.decomposition.budget.maxDurationMs / 1000} 秒。</p> : null}
        {controls.edit && stage.status === 'pending' && stage.action === 'create' && !stage.decomposition ? <button className="button secondary" disabled={disabled || Boolean(editor) || Boolean(splitEditor)} onClick={() => setSplitEditor({ plan, index })}>拆分此 Stage 並保留進度</button> : null}
      </li>)}</ol>
      <div className="action-row">{controls.confirm && <>
        <button className="button primary" disabled={disabled || editing} onClick={() => void mutate('confirm')}>{plan.status === 'confirmed' ? '確認並繼續剩餘 Stage' : '確認 Plan 並開始'}</button>
        <button className="button secondary" disabled={disabled || editing || !plan.stages.some(stage => stage.status === 'pending')} onClick={() => void mutate('confirm', plan.stages.find(stage => stage.status === 'pending')?.id)}>確認並只執行下一個 Stage</button>
      </>}
      {controls.cancel && <button className="button secondary" disabled={locked || editing} onClick={() => void mutate('cancel')}>停止 Plan</button>}</div>
      {plan.status === 'draft' && plan.baseRevision !== draft.revision ? <p className="blocked-hint">Plan 基底與目前草稿不同，請重新載入草稿並修訂計畫。</p> : null}
    </> : null}
    {splitEditor ? <StageSplitForm plan={splitEditor.plan} index={splitEditor.index} disabled={disabled || splitStale} onSubmit={splitStage} onClose={() => setSplitEditor(undefined)} /> : null}
    {splitStale ? <p className="blocked-hint">Server 的 Plan 已更新。請保留需要的內容，再以目前 Plan 開啟拆分。</p> : null}
    {plan?.stages.some(stage => stage.decomposition) ? <p className="inline-hint">此 Plan 已固定拆分額度，保留各段進度；整份重寫與子段重試不會重新分配額度。可繼續確認未執行且尚未拆分的工作，或停止 Plan。</p> : null}
    {editor || (editable && fresh && !plan?.stages.some(stage => stage.decomposition)) ? <div className="plan-editor">{!editor ? <button className="button secondary" disabled={saveDisabled || Boolean(splitEditor)} onClick={() => setEditor({ planId: plan?.id, contextRevision: session.contextRevision, text: JSON.stringify(plan?.stages.map(editableStage) ?? [], null, 2), planRevision: plan?.revision ?? 0, draftRevision: draft.revision })}>{plan ? '修訂 Stage' : '建立 Plan'}</button> : <>
      <label className="platform-field">Stage JSON（未儲存）<textarea rows={14} value={editor.text} disabled={pending} onChange={(event) => setEditor({ ...editor, text: event.target.value })} /></label>
      <p className="inline-hint">1–32 個線性 Stage；欄位 id、title、action（reuse/modify/create）、args、bind。複用／修改指定 moduleVersionId；新建指定 module（slug/moduleKind/description）。儲存不會開始執行。</p>
      <p className="muted">編輯基底：Plan r{editor.planRevision} / 草稿 r{editor.draftRevision}；重新載入不會替換這份編輯的 CAS 值。</p>
      {editorStale || !editable ? <p className="blocked-hint">Server 的 Plan 或草稿已更新。本機輸入仍保留，請核對目前版本再編輯。</p> : null}
      <div className="action-row"><button className="button primary" disabled={saveDisabled || editorStale || !editable || Boolean(splitEditor)} onClick={() => { void mutate('save'); }}>儲存 Plan</button><button className="button quiet" disabled={pending} onClick={() => setEditor(undefined)}>放棄本機 Plan 編輯</button></div>
    </>}</div> : null}
    {plan ? <section className="platform-card"><h3>整批驗證與摘要</h3>
      {validation ? <RunStatusBadge run={validation} /> : <p>尚未取得 Use Case 真實驗證結果。</p>}
      {summaryError ? <Notice message={summaryError} /> : null}
      {validation && <ReportLink apiBase={apiBase} reportUrl={validation.reportUrl} />}
      {controls?.active && plan.workflow?.phase !== 'reconciling' && report && <p role="status">正在整理摘要</p>}
      {maySummarize && <button className="button secondary" disabled={disabled || editing} onClick={() => void mutate('summary')}>重新產生摘要</button>}
      {summary ? <><StatusBadge status={summary.status} /><p className="identifier">摘要 Run {summary.runId} · Plan r{summary.planRevision}</p>
        {!related ? <p className="blocked-hint">此摘要已過期或不屬於目前 Plan，不可發佈。</p> : null}
        <h4>本批次候選 Module（{summary.candidates.length}）</h4>
        {summary.candidates.length ? <ul>{summary.candidates.map((item) => <li className="identifier" key={item.versionId}>{item.name} · @lib/{item.slug} · {item.moduleKind} · r{item.revision}<br />候選 {item.versionId}<details><summary>批次綁定</summary>Test {item.testId}<br />Bundle {item.bundleHash}</details></li>)}</ul> : <p>此批次沒有新建／修改候選；複用版本不重新發佈。</p>}
        <h4>整批摘要</h4><VersionMarkdown text={summary.description ?? '摘要尚未完成。'} /><p className="summary-content">{summary.backgroundSummary ?? '尚無背景摘要。'}</p>{summary.message ? <p className="summary-content">{summary.message}</p> : null}
        {!summary.stale && summary.status === 'succeeded' ? <SuggestedTags tags={summary.suggestedTags} /> : null}
        <details><summary>批次識別</summary><code className="identifier">{summary.batchHash}</code></details>
      </> : <p>尚無可讀取的整批摘要；不使用單一 Test 摘要替代。</p>}
      {!publishReady ? <p className="blocked-hint">整批候選／摘要／發佈資格尚未確認，不可發佈。</p> : null}
      {publishReady ? <p className="inline-hint">本批次以 AI 產生的版本會各自保留對話，供 Workspace 內使用者從版本詳情查看。</p> : null}
      {publishReady && <><label className="checkbox-label"><input type="checkbox" checked={Boolean(confirmationKey) && confirmation === confirmationKey} disabled={!mayPublish} onChange={(event) => setConfirmation(event.target.checked ? confirmationKey : '')} />我已檢視全部候選清單與整批摘要，確認一起發佈 Use Case 與候選 Module。</label>
      <button className="button primary" disabled={!mayPublish || confirmation !== confirmationKey} onClick={() => { void mutate('publish'); }}>確認整批發佈</button></>}
    </section> : null}
  </section>;
}
