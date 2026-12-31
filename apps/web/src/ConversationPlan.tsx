import { usePlanReview } from './InteractiveReview';
import { useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react';
import { AdvancedInfo, diagnostic } from './AdvancedInfo';
import { ApiError, errorMessage, resolveReportUrl } from './api';
import { EditorContext } from './ConversationState';
import { Notice, ReportLink, RunStatusBadge } from './components';
import { CheckIcon, ClockIcon, ReportIcon } from './icons';
import { collapseDiff, diffLines } from './diff';
import { useResource } from './hooks';
import { PlanRecovery, type Recovery } from './PlanRecovery';
import { batchKey, olderWorkflow, planControls, summaryMatches, batchPublishReady, PLAN_ACTIVE_POLL_MS, PLAN_IDLE_POLL_MS } from './plan';
import { RunArtifacts } from './RunArtifacts';
import { DelegatedEvidence } from './DelegatedEvidence';
import { isActiveRun } from './types';
import type { Draft, Plan, PlanSummary, Run, Version, WhippetApi } from './types';
import './conversation-plan.css';

interface Snapshot {
  plan: Plan;
  summary?: PlanSummary | null;
  validation?: Run;
  problem?: string;
}

async function readPlan(api: WhippetApi, test: string, session: string, workspace: string, signal: AbortSignal): Promise<Snapshot | null> {
  const plan = await api.getPlan(test, session, signal);
  if (!plan) return null;
  if (plan.testId !== test || plan.editingSessionId !== session) throw new ApiError('計畫不屬於目前草稿。', 'INVALID_RESPONSE');
  const snapshot: Snapshot = { plan };
  if (!plan.validationRunId) return snapshot;
  const [run, summary] = await Promise.allSettled([
    api.getRun(plan.validationRunId, signal),
    plan.status === 'composed' ? api.getPlanSummary(plan.id, signal) : null,
  ]);
  for (const response of [run, summary]) {
    if (response.status === 'rejected' && response.reason instanceof ApiError && [401, 403].includes(response.reason.status)) throw response.reason;
  }
  if (run.status === 'fulfilled' && run.value.kind === 'validation' && run.value.id === plan.validationRunId &&
    run.value.workspaceId === workspace && run.value.testId === test && run.value.editingSessionId === session && run.value.draftRevision === plan.baseRevision) {
    snapshot.validation = run.value;
  } else snapshot.problem = '尚未核對這次草稿的驗證紀錄。';
  if (summary.status === 'fulfilled') snapshot.summary = summary.value;
  else snapshot.problem = '整批摘要暫時無法讀取，請重新整理。';
  return snapshot;
}

type Action = 'recovery' | 'start' | 'step' | 'cancel' | 'publish' | 'summary';
interface Props {
  workflowSequence?: number;
  api: WhippetApi; apiBase: string; draft: Draft; name?: string; visible: boolean; blocked: boolean; editing: boolean;
  refreshKey: string; onRefresh: () => void; onEdit: () => void;
  onBusy: (value: boolean) => void; onRunning: (value: boolean) => void;
}

export function ConversationPlan({ workflowSequence, api, apiBase, draft, name, visible, blocked, editing, refreshKey, onRefresh, onEdit, onBusy, onRunning }: Props) {
  const { session, release, published } = useContext(EditorContext)!;
  const { id, testId, workspaceId, contextRevision } = session;
  const [query, setQuery] = useState(0);
  const [offline, setOffline] = useState(!navigator.onLine);
  const [snapshot, setSnapshot] = useState<Snapshot | null>();
  const [decisions, setDecisions] = useState<string[]>([]);
  const [previous, setPrevious] = useState<Snapshot[]>([]);
  const [fresh, setFresh] = useState(false);
  const [problem, setProblem] = useState<string>();
  const [failure, setFailure] = useState<string>();
  const [pending, setPending] = useState<Action>();
  const [checked, setChecked] = useState('');
  const mutation = useRef<AbortController | null>(null);
  const last = useRef<Snapshot | null>(null);
  const refresh = useRef(onRefresh);
  refresh.current = onRefresh;
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => () => mutation.current?.abort(), []);

  useEffect(() => {
    function sync() { setOffline(!navigator.onLine); setFresh(false); setQuery(n => n + 1); }
    window.addEventListener('offline', sync);
    window.addEventListener('online', sync);
    return () => { window.removeEventListener('offline', sync); window.removeEventListener('online', sync); };
  }, []);
  useEffect(() => {
    setFresh(false);
    setChecked('');
    if (!visible || pending || offline) return;
    const controller = new AbortController();
    const { signal } = controller;
    let timer: ReturnType<typeof setTimeout>;
    async function poll() {
      let active = true;
      try {
        const next = await readPlan(api, testId, id, workspaceId, signal);
        if (signal.aborted || mutation.current) return;
        const old = last.current;
        if (olderWorkflow(old?.plan, next?.plan ?? null)) throw new Error('收到較舊進度，請重新查詢。');
        if (old && (old.plan.id !== next?.plan.id || old.plan.revision !== next.plan.revision ||
          (old.validation && old.validation.id !== next.plan.validationRunId))) {
          setPrevious(items => [...items.filter(item => item.plan.id !== old.plan.id ||
            item.plan.revision !== old.plan.revision || item.validation?.id !== old.validation?.id), old]);
        }
        if (old?.summary?.batchHash !== next?.summary?.batchHash || !next?.summary?.publishReady || next.problem) setChecked('');
        last.current = next;
        setSnapshot(next);
        setFresh(true);
        setProblem(undefined);
        active = !!(next && planControls(next.plan, draft.revision, contextRevision).active) || next?.plan.status === 'running' || (next?.plan.status === 'composed' &&
          (!next.summary || isActiveRun(next.summary) || !next.validation || isActiveRun(next.validation)));
        if (next && (next.plan.workflow?.phase !== old?.plan.workflow?.phase || next.plan.status === 'done' || next.plan.baseRevision > draft.revision || next.plan.contextRevision > (contextRevision ?? 0) ||
          next.plan.validationRunId !== old?.plan.validationRunId || next.validation?.status !== old?.validation?.status)) refresh.current();
        if (workflowSequence != null && !next?.problem) return;
      } catch (cause) {
        if (signal.aborted || mutation.current) return;
        if (cause instanceof ApiError && [401, 403].includes(cause.status)) {
          clearRestricted();
          return;
        }
        setProblem(cause instanceof ApiError && cause.code === 'INVALID_RESPONSE'
          ? '無法辨識進度，已停用操作。請重新載入。' : '重新連線中，已保留上次進度。');
        setFresh(false);
        setChecked('');
      }
      timer = setTimeout(poll, active ? PLAN_ACTIVE_POLL_MS : PLAN_IDLE_POLL_MS);
    }
    void poll();
    return () => { controller.abort(); clearTimeout(timer); };
  }, [api, testId, id, workspaceId, draft.revision, contextRevision, refreshKey, visible, pending, query, offline, workflowSequence]);

  function clearRestricted() {
    setSnapshot(undefined);
    last.current = null;
    setPrevious([]);
    setDecisions([]);
    setFailure(undefined);
    setChecked('');
    setFresh(false);
    setProblem('無權讀取計畫，請聯絡工作區管理員。');
  }

  const plan = snapshot?.plan;
  const summary = snapshot?.summary;
  const validation = snapshot?.validation;
  const controls = plan && planControls(plan, draft.revision, contextRevision);
  const running = controls?.active || plan?.status === 'running' || !!(validation && isActiveRun(validation)) || !!(summary && isActiveRun(summary));
  const hold = running || !fresh || !!failure || !!snapshot?.problem || session.reclaimPending ||
    (!!plan && (!controls?.current || (!controls.edit && !controls.publish && !plan.workflow?.actions.includes('reply'))));
  useEffect(() => { onRunning(visible && hold); return () => onRunning(false); }, [visible, hold, onRunning]);
  const matching = plan && plan.baseRevision === draft.revision && plan.contextRevision === contextRevision;
  const locked = !!failure || !controls?.current || !fresh || offline || blocked || !!pending || !visible || session.status !== 'active' || !!snapshot?.problem;
  const external = usePlanReview(api, session, snapshot === null ? null : plan, visible,
    locked || editing || session.reclaimPending, () => { setFresh(false); setQuery(n => n + 1); onRefresh(); });
  const disabled = external.blocked || locked || editing || session.reclaimPending;
  const review = controls?.confirm;
  const verified = matching && validation && validation.status === 'succeeded' && draft.validationRunId === validation.id &&
    draft.validationStatus === 'succeeded' && resolveReportUrl(validation.reportUrl, apiBase, location.href);
  const related = plan && summaryMatches(plan, summary);
  const maySummarize = controls?.retrySummary && verified && related && (summary?.status === 'failed' || summary?.status === 'timed_out');
  const ready = controls?.publish && related && verified && !snapshot?.problem && batchPublishReady(plan, summary);
  const confirmation = ready && summary ? batchKey(plan, summary, verified, draft.updatedAt) : '';
  const confirmed = !!confirmation && checked === confirmation;
  useEffect(() => { if (disabled || !confirmation) setChecked(''); else setChecked(previous => previous === confirmation ? previous : ''); }, [disabled, confirmation]);

  async function act(action: Action, recover?: Recovery) {
    if (locked || (disabled && action !== 'cancel') || mutation.current || !plan) return;
    if ((action === 'start' || action === 'step') && !review || action === 'cancel' && !controls?.cancel ||
        action === 'summary' && !maySummarize || action === 'publish' && !confirmed) return;
    const controller = new AbortController();
    mutation.current = controller;
    const { signal } = controller;
    setFresh(false); setPending(action); onBusy(true); setChecked(''); setFailure(undefined);
    heading.current?.focus();
    try {
      if (recover) {
        const note = await recover(signal);
        if (!signal.aborted) setDecisions(items => [...items, note]);
        return;
      }
      if (action === 'publish' && confirmed && summary) {
        const result = await api.publishPlan(plan.id, plan.revision, summary.runId, signal);
        if (signal.aborted) return;
        const version = result.usecaseVersion;
        const modules = new Map(result.moduleVersions.map(item => [item.id, item.testId]));
        if (version.testId !== testId || version.editingSessionId !== id || version.validationRunId !== plan.validationRunId ||
          version.summaryRunId !== summary.runId || modules.size !== summary.candidates.length || modules.size !== result.moduleVersions.length ||
          summary.candidates.some(item => modules.get(item.versionId) !== item.testId)) throw new Error('發佈回應與確認的批次不符。');
        published(version);
        return;
      }
      if (action === 'summary' && verified && plan.validationRunId) {
        const run = await api.requestPlanSummary(plan.id, plan.revision, plan.validationRunId, signal);
        if (run.testId !== testId || run.editingSessionId !== id || run.authorMode !== 'summary') throw new Error('摘要所屬週期不符。');
      } else if (action === 'cancel' || action === 'start' || action === 'step') {
        const stage = plan.stages.find(item => item.status === 'pending');
        if (action === 'step' && !stage) return;
        const next = action === 'cancel' ? await api.cancelPlan(plan.id, plan.revision, signal)
          : await api.confirmPlan(plan.id, plan.revision, signal, action === 'step' ? stage?.id : undefined);
        if (signal.aborted) return;
        if (next.testId !== testId || next.editingSessionId !== id) throw new Error('計畫所屬週期不符。');
        const decision = action === 'cancel' ? '取消計畫' : action === 'step' ? `只執行下一步「${stage?.title}」` : '開始製作測試';
        setDecisions(items => [...items, `測試計畫 ${plan.revision} · ${decision}`]);
      }
    } catch (cause) {
      if (signal.aborted) return;
      if (cause instanceof ApiError && [401, 403].includes(cause.status)) clearRestricted();
      else setFailure(`${errorMessage(cause)} 正在查詢目前狀態，請重新核對。不會自動重送。`);
    } finally {
      if (!signal.aborted) {
        mutation.current = null;
        setPending(undefined); onBusy(false); onRefresh();
      }
    }
  }

  if (!visible) return null;
  const queryButton = <button className="button secondary" disabled={!!pending || offline}
    onClick={() => { setFailure(undefined); setFresh(false); setQuery(n => n + 1); onRefresh(); }}>查詢進度</button>;
  if (!plan || !controls) return problem ? <div><Notice message={problem} />{queryButton}</div>
    : external.content && <div>{external.content}{queryButton}</div>;
  const completed = plan.stages.filter(stage => stage.status === 'ready').length;
  const title = pending === 'publish' ? '發佈中' : pending === 'cancel' ? '取消中' : pending ? '正在確認進度'
    : !controls.known || problem || offline ? '等待確認進度'
    : plan.workflow?.phase === 'reconciling' ? plan.workflow.reasonCode === 'user_cancelled' ? '取消中' : '正在取得結果'
    : external.waitingLabel ? external.waitingLabel
    : plan.workflow?.phase === 'preparing' && plan.status !== 'composed' ? '正在準備測試'
    : controls.active && plan.status === 'composed' && verified ? '正在整理摘要'
    : controls.active && controls.stage?.status === 'validating' ? '驗證中'
    : controls.resume ? '已停止，可接續' : controls.retrySummary ? '摘要尚未完成'
    : review ? plan.status === 'confirmed' ? '請確認剩餘步驟' : '請確認測試內容'
    : plan.workflow?.phase === 'blocked' ? '已停止'
    : plan.status === 'running' ? '正在製作測試' : plan.status === 'done' ? '已發佈'
    : plan.status === 'stopped' ? '已停止' : ready ? '驗證通過，請確認發佈'
    : summary && !isActiveRun(summary) && verified ? '請核對摘要與發佈資格'
    : validation?.status === 'failed' ? '驗證未通過' : validation && isActiveRun(validation) ? '驗證中'
    : summary && isActiveRun(summary) ? '正在整理摘要' : '正在核對驗證結果';
  return <section className="conversation-plan" aria-label="測試計畫">
    <header><span className="plan-progress">{ready ? <CheckIcon /> : running ? <ClockIcon /> : <ReportIcon />}測試計畫 {plan.revision} · 已完成 {completed} / {plan.stages.length} 步</span>
      <h2 tabIndex={-1} ref={heading} aria-live="polite">{title}</h2>
    </header>
    {offline && <p>重新連線中，已保留上次進度。</p>}
    {problem && <Notice message={problem} />}
    {failure && <Notice message={failure} />}
    {session.reclaimPending && !running && <p>正在等待回收，請稍後查詢進度。</p>}
    {snapshot?.problem && <Notice message={snapshot.problem} />}
    <p>{draft.workspaceSettings?.defaultTestUrl || name || '目前測試案例'} · 目前草稿版本 {draft.revision}</p>

    {external.content}
    <details key={String(review)} open>
      <summary>測試步驟與資料</summary>
      <Steps plan={plan} />
      <p className="inline-hint">請核對使用身分、寫入資料與每步預期。若有遺漏，請在對話補充。</p>
    </details>
    {plan.throughStageId && <p>分步模式 · 本次只做到「{plan.stages.find(stage => stage.id === plan.throughStageId)?.title}」</p>}
    <PlanRecovery api={api} apiBase={apiBase} plan={plan} controls={controls} disabled={disabled}
      workspace={workspaceId} validation={validation} submit={request => act('recovery', request)} />
    {!matching && <p className="blocked-hint">草稿或需求已變更，請重新核對最新計畫。</p>}
    {editing && !running && <p className="inline-hint">有尚未送出的修改，請先送出或清空輸入。</p>}
    {review && <div className="action-row">
      <button className="button primary" disabled={disabled || !matching} onClick={() => act('start')}>{plan.status === 'confirmed' ? '繼續製作測試' : '開始製作測試'}</button>
      <button className="button secondary" disabled={disabled || !matching || !plan.stages.some(stage => stage.status === 'pending')} onClick={() => act('step')}>只執行下一步</button>
    </div>}
    {validation && <div className="plan-result">
      <RunStatusBadge run={validation} />
      {!isActiveRun(validation) && <p>未提供逐項結果</p>}
      {validation.error && <p className="blocked-hint">{diagnostic(validation.error)}</p>}
      <RunArtifacts key={validation.id} api={api} apiBase={apiBase} run={validation} />
      <DelegatedEvidence key={`ev-${validation.id}`} api={api} runId={validation.id} />
    </div>}
    {summary && validation?.status === 'succeeded' && (!related ? <p>摘要已過期。</p> : <>
      <h3>一起發佈的案例與共用步驟</h3>
      <p>{summary.name || name || '目前測試案例'} · 草稿版本 {plan.baseRevision}</p>
      {summary.candidates.map(item => <p key={item.versionId}>{item.name} · 草稿版本 {item.revision}</p>)}
      {!summary.candidates.length && <p>沒有需要一起發佈的共用步驟。</p>}
      <p className="summary-content">{summary.description}</p>
      {summary.message && <p>{summary.message}</p>}
      <details><summary>背景與涵蓋範圍</summary>{summary.backgroundSummary || '未提供背景摘要。'}<p>未另列未涵蓋項目。</p></details>
    </>)}
    {summary && !ready && !isActiveRun(summary) && <p className="blocked-hint">尚未取得這一批的發佈資格。</p>}
    {ready && <>
      <label><input type="checkbox" disabled={disabled} checked={confirmed} onChange={event => setChecked(event.target.checked ? confirmation : '')} /> 我已核對版本、報告與整批變更</label>
      <button className="button primary" disabled={disabled || !confirmed} onClick={() => act('publish')}>確認發佈</button>
    </>}
    {validation && !isActiveRun(validation) && <Report key={validation.id} apiBase={apiBase} run={validation} />}
    {maySummarize && <>
      <p>已保留驗證結果，只重新整理摘要，不會重跑測試。</p>
      <button className="button primary" disabled={disabled} onClick={() => act('summary')}>重新產生摘要</button>
    </>}
    <div className="action-row">
      {queryButton}
      {controls.edit && <button className="button quiet" disabled={disabled} onClick={onEdit}>修改需求</button>}
      {controls.cancel && <button className="button quiet" disabled={locked} onClick={() => act('cancel')}>取消計畫</button>}
    </div>
    <AdvancedInfo key={`${plan.id}:${plan.revision}:${validation?.id}`} plan={plan} run={validation}>
      {release && <VersionComparison api={api} apiBase={apiBase} version={release} draft={draft} workspace={workspaceId} />}
    </AdvancedInfo>
    {decisions.length > 0 && <details>
      <summary>本次操作紀錄</summary>
      {decisions.map((decision, index) => <p key={index}>{decision}</p>)}
    </details>}
    {previous.map(({ plan: old, validation: result }) => <details key={`${old.id}:${old.revision}:${result?.id}`}>
      <summary>歷史計畫 {old.revision} · 草稿版本 {old.baseRevision}</summary>
      <Steps plan={old} />
      {result?.error && <p>{diagnostic(result.error)}</p>}
      {result && <><RunStatusBadge run={result} /><ReportLink apiBase={apiBase} reportUrl={result.reportUrl} /></>}
    </details>)}
  </section>;
}

const actions = { reuse: '沿用', create: '新增', modify: '修改' };
const states = { pending: '等待中', authoring: '製作中', validating: '驗證中', ready: '完成', failed: '失敗' };
function Steps({ plan }: { plan: Plan }) {
  return <ol>{plan.stages.map(stage => <li key={stage.id}>
    <strong>{stage.title}</strong>
    <p>{actions[stage.action]}共用步驟 · {states[stage.status]}</p>
    {stage.module?.description && <p>{stage.module.description}</p>}
    {Object.entries(stage.args).map(([field, value]) => <p key={field}>{field}　{value.kind === 'literal'
      ? JSON.stringify(value.value) : [`步驟「${plan.stages.find(source => source.id === value.stageId)?.title ?? '未提供'}」`, ...value.path].join(' → ')}</p>)}
    {stage.error && <p className="blocked-hint">{diagnostic(stage.error)}</p>}
  </li>)}</ol>;
}

function Report({ apiBase, run }: { apiBase: string; run: Run }) {
  const dialog = useRef<HTMLDialogElement>(null);
  if (!run.reportUrl) return <p>尚未取得報告，無法發佈。</p>;
  return <>
    <button className="button secondary" onClick={() => dialog.current?.showModal()}>查看驗證報告</button>
    <dialog ref={dialog} aria-label="驗證報告">
      <h2>草稿版本 {run.draftRevision} · 驗證報告</h2>
      <RunStatusBadge run={run} />
      <p>未提供逐項結果</p>
      <p>{diagnostic(run.error)}</p>
      <ReportLink apiBase={apiBase} reportUrl={run.reportUrl} label="開啟完整報告" />
      <form method="dialog"><button className="button secondary">關閉</button></form>
    </dialog>
  </>;
}

function VersionComparison({ api, apiBase, version, draft, workspace }: { workspace: string; api: WhippetApi; apiBase: string; version: Version; draft: Draft }) {
  const load = useCallback((signal: AbortSignal) => api.getRun(version.validationRunId, signal), [api, version.validationRunId]);
  const { data, error } = useResource(load);
  const run = data?.workspaceId === workspace && data.id === version.validationRunId && data.kind === 'validation' && data.testId === version.testId &&
    data.editingSessionId === version.editingSessionId ? data : undefined;
  const lines = useMemo(() => diffLines(version.script, draft.script), [version.script, draft.script]);
  return <details>
    <summary>正式版本 {version.revision} 與目前草稿版本 {draft.revision} 的差異</summary>
    <p>{version.description}</p>
    {error ? <Notice message={error} /> : <ReportLink apiBase={apiBase} reportUrl={run?.reportUrl} label="正式版本驗證報告" />}
    {version.script === draft.script ? <p>腳本沒有變更。</p> : lines ? <pre className="diff" tabIndex={0}>{collapseDiff(lines).map((line, index) =>
      line.kind === 'skip' ? `… 略過 ${line.count} 行\n` : <span key={index} className={`diff-line ${line.kind}`}>{line.kind === 'add' ? '+' : line.kind === 'del' ? '−' : ' '}{line.text}{'\n'}</span>)}</pre>
      : <><h4>正式版本</h4><pre>{version.script}</pre><h4>目前草稿</h4><pre>{draft.script}</pre></>}
  </details>;
}
