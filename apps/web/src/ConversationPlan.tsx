import { t } from './i18n';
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
  if (plan.testId !== test || plan.editingSessionId !== session) throw new ApiError(t('plan.thePlanDoesNotBelongTo'), 'INVALID_RESPONSE');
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
  } else snapshot.problem = t('plan.theValidationRecordForThisDraft');
  if (summary.status === 'fulfilled') snapshot.summary = summary.value;
  else snapshot.problem = t('plan.theBatchSummaryCannotBeLoaded');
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
        if (olderWorkflow(old?.plan, next?.plan ?? null)) throw new Error(t('plan.receivedOlderProgressCheckAgain'));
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
          ? t('plan.unrecognizedProgressSoActionsAreDisabled') : t('plan.reconnectingTheLastKnownProgressIs'));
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
    setProblem(t('plan.youDoNotHaveAccessTo'));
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
          summary.candidates.some(item => modules.get(item.versionId) !== item.testId)) throw new Error(t('plan.thePublishResponseDoesNotMatch'));
        published(version);
        return;
      }
      if (action === 'summary' && verified && plan.validationRunId) {
        const run = await api.requestPlanSummary(plan.id, plan.revision, plan.validationRunId, signal);
        if (run.testId !== testId || run.editingSessionId !== id || run.authorMode !== 'summary') throw new Error(t('plan.theSummaryBelongsToADifferent'));
      } else if (action === 'cancel' || action === 'start' || action === 'step') {
        const stage = plan.stages.find(item => item.status === 'pending');
        if (action === 'step' && !stage) return;
        const next = action === 'cancel' ? await api.cancelPlan(plan.id, plan.revision, signal)
          : await api.confirmPlan(plan.id, plan.revision, signal, action === 'step' ? stage?.id : undefined);
        if (signal.aborted) return;
        if (next.testId !== testId || next.editingSessionId !== id) throw new Error(t('plan.thePlanBelongsToADifferent'));
        const decision = action === 'cancel' ? t('plan.cancelPlan') : action === 'step' ? t('plan.runOnlyTheNextStep', { title: stage?.title }) : t('plan.startBuildingTheTest');
        setDecisions(items => [...items, t('plan.testPlan', { revision: plan.revision, decision })]);
      }
    } catch (cause) {
      if (signal.aborted) return;
      if (cause instanceof ApiError && [401, 403].includes(cause.status)) clearRestricted();
      else setFailure(t('plan.checkingTheCurrentStatusReviewIt', { errorMessage: errorMessage(cause) }));
    } finally {
      if (!signal.aborted) {
        mutation.current = null;
        setPending(undefined); onBusy(false); onRefresh();
      }
    }
  }

  if (!visible) return null;
  const queryButton = <button className="button secondary" disabled={!!pending || offline}
    onClick={() => { setFailure(undefined); setFresh(false); setQuery(n => n + 1); onRefresh(); }}>{t('plan.checkProgress')}</button>;
  if (!plan || !controls) return problem ? <div><Notice message={problem} />{queryButton}</div>
    : external.content && <div>{external.content}{queryButton}</div>;
  const completed = plan.stages.filter(stage => stage.status === 'ready').length;
  const title = pending === 'publish' ? t('plan.publishing') : pending === 'cancel' ? t('common.canceling') : pending ? t('plan.checkingProgress')
    : !controls.known || problem || offline ? t('plan.waitingForProgress')
    : plan.workflow?.phase === 'reconciling' ? plan.workflow.reasonCode === 'user_cancelled' ? t('common.canceling') : t('plan.gettingTheResult')
    : external.waitingLabel ? external.waitingLabel
    : plan.workflow?.phase === 'preparing' && plan.status !== 'composed' ? t('plan.preparingTheTest')
    : controls.active && plan.status === 'composed' && verified ? t('plan.preparingTheSummary')
    : controls.active && controls.stage?.status === 'validating' ? t('plan.validating')
    : controls.resume ? t('plan.stoppedCanContinue') : controls.retrySummary ? t('plan.summaryNotFinished')
    : review ? plan.status === 'confirmed' ? t('plan.confirmTheRemainingSteps') : t('plan.confirmTheTestContent')
    : plan.workflow?.phase === 'blocked' ? t('plan.stopped')
    : plan.status === 'running' ? t('plan.buildingTheTest') : plan.status === 'done' ? t('common.published')
    : plan.status === 'stopped' ? t('plan.stopped') : ready ? t('plan.validationPassedConfirmThePublish')
    : summary && !isActiveRun(summary) && verified ? t('plan.reviewTheSummaryAndPublishingRequirements')
    : validation?.status === 'failed' ? t('common.validationFailed') : validation && isActiveRun(validation) ? t('plan.validating')
    : summary && isActiveRun(summary) ? t('plan.preparingTheSummary') : t('plan.checkingValidationResults');
  return <section className="conversation-plan" aria-label={t('plan.testPlan2')}>
    <header><span className="plan-progress">{ready ? <CheckIcon /> : running ? <ClockIcon /> : <ReportIcon />}{t('plan.testPlanOfDone', { revision: plan.revision, completed, count: plan.stages.length })}</span>
      <h2 tabIndex={-1} ref={heading} aria-live="polite">{title}</h2>
    </header>
    {offline && <p>{t('plan.reconnectingTheLastKnownProgressIs')}</p>}
    {problem && <Notice message={problem} />}
    {failure && <Notice message={failure} />}
    {session.reclaimPending && !running && <p>{t('plan.waitingForResourcesToBeReleased')}</p>}
    {snapshot?.problem && <Notice message={snapshot.problem} />}
    <p>{t('plan.currentDraftVersion', { value: draft.workspaceSettings?.defaultTestUrl || name || t('plan.currentTestCase'), revision: draft.revision })}</p>

    {external.content}
    <details key={String(review)} open>
      <summary>{t('plan.testStepsAndData')}</summary>
      <Steps plan={plan} />
      <p className="inline-hint">{t('plan.checkTheAccountUsedTheData')}</p>
    </details>
    {plan.throughStageId && <p>{t('plan.stepByStepModeThisRun', { title: plan.stages.find(stage => stage.id === plan.throughStageId)?.title })}</p>}
    <PlanRecovery api={api} apiBase={apiBase} plan={plan} controls={controls} disabled={disabled}
      workspace={workspaceId} validation={validation} submit={request => act('recovery', request)} />
    {!matching && <p className="blocked-hint">{t('plan.theDraftOrRequestChangedReview')}</p>}
    {editing && !running && <p className="inline-hint">{t('plan.youHaveAnUnsentChangeSend')}</p>}
    {review && <div className="action-row">
      <button className="button primary" disabled={disabled || !matching} onClick={() => act('start')}>{plan.status === 'confirmed' ? t('plan.continueBuildingTheTest') : t('plan.startBuildingTheTest')}</button>
      <button className="button secondary" disabled={disabled || !matching || !plan.stages.some(stage => stage.status === 'pending')} onClick={() => act('step')}>{t('plan.runOnlyTheNextStep2')}</button>
    </div>}
    {validation && <div className="plan-result">
      <RunStatusBadge run={validation} />
      {!isActiveRun(validation) && <p>{t('plan.noItemizedResults')}</p>}
      {validation.error && <p className="blocked-hint">{diagnostic(validation.error, validation.errorCode)}</p>}
      <RunArtifacts key={validation.id} api={api} apiBase={apiBase} run={validation} />
      <DelegatedEvidence key={`ev-${validation.id}`} api={api} runId={validation.id} />
    </div>}
    {summary && validation?.status === 'succeeded' && (!related ? <p>{t('plan.theSummaryIsOutOfDate')}</p> : <>
      <h3>{t('plan.testCaseAndSharedStepsTo')}</h3>
      <p>{t('plan.draftVersion', { value: summary.name || name || t('plan.currentTestCase'), baseRevision: plan.baseRevision })}</p>
      {summary.candidates.map(item => <p key={item.versionId}>{t('plan.draftVersion2', { name: item.name, revision: item.revision })}</p>)}
      {!summary.candidates.length && <p>{t('plan.noSharedStepsNeedToBe')}</p>}
      <p className="summary-content">{summary.description}</p>
      {summary.message && <p>{summary.message}</p>}
      <details><summary>{t('plan.backgroundAndCoverage')}</summary>{summary.backgroundSummary || t('plan.noBackgroundSummary')}<p>{t('plan.noUncoveredItemsListed')}</p></details>
    </>)}
    {summary && !ready && !isActiveRun(summary) && <p className="blocked-hint">{t('plan.publishingRequirementsForThisBatchAre')}</p>}
    {ready && <>
      <label><input type="checkbox" disabled={disabled} checked={confirmed} onChange={event => setChecked(event.target.checked ? confirmation : '')} />{t('plan.iReviewedTheVersionsReportAnd')}</label>
      <button className="button primary" disabled={disabled || !confirmed} onClick={() => act('publish')}>{t('plan.publish')}</button>
    </>}
    {validation && !isActiveRun(validation) && <Report key={validation.id} apiBase={apiBase} run={validation} />}
    {maySummarize && <>
      <p>{t('plan.validationResultsAreKeptOnlyThe')}</p>
      <button className="button primary" disabled={disabled} onClick={() => act('summary')}>{t('plan.generateSummaryAgain')}</button>
    </>}
    <div className="action-row">
      {queryButton}
      {controls.edit && <button className="button quiet" disabled={disabled} onClick={onEdit}>{t('plan.changeTheRequest')}</button>}
      {controls.cancel && <button className="button quiet" disabled={locked} onClick={() => act('cancel')}>{t('plan.cancelPlan')}</button>}
    </div>
    <AdvancedInfo key={`${plan.id}:${plan.revision}:${validation?.id}`} plan={plan} run={validation}>
      {release && <VersionComparison api={api} apiBase={apiBase} version={release} draft={draft} workspace={workspaceId} />}
    </AdvancedInfo>
    {decisions.length > 0 && <details>
      <summary>{t('plan.activityForThisRun')}</summary>
      {decisions.map((decision, index) => <p key={index}>{decision}</p>)}
    </details>}
    {previous.map(({ plan: old, validation: result }) => <details key={`${old.id}:${old.revision}:${result?.id}`}>
      <summary>{t('plan.pastPlanDraftVersion', { revision: old.revision, baseRevision: old.baseRevision })}</summary>
      <Steps plan={old} />
      {result?.error && <p>{diagnostic(result.error, result.errorCode)}</p>}
      {result && <><RunStatusBadge run={result} /><ReportLink apiBase={apiBase} reportUrl={result.reportUrl} /></>}
    </details>)}
  </section>;
}

const actions = { get reuse() { return t('plan.reused'); }, get create() { return t('plan.new'); }, get modify() { return t('plan.changed'); } };
const states = { get pending() { return t('plan.waiting'); }, get authoring() { return t('plan.inProgress'); }, get validating() { return t('plan.validating'); }, get ready() { return t('plan.done'); }, get failed() { return t('common.failed2'); } };
function Steps({ plan }: { plan: Plan }) {
  return <ol>{plan.stages.map(stage => <li key={stage.id}>
    <strong>{stage.title}</strong>
    <p>{actions[stage.action]}{t('plan.sharedStep', { value: states[stage.status] })}</p>
    {stage.module?.description && <p>{stage.module.description}</p>}
    {Object.entries(stage.args).map(([field, value]) => <p key={field}>{t('plan.fieldValueFormat', { field, value: value.kind === 'literal'
      ? JSON.stringify(value.value) : [t('plan.step', { value: plan.stages.find(source => source.id === value.stageId)?.title ?? t('plan.notProvided') }), ...value.path].join(' → ') })}</p>)}
    {stage.error && <p className="blocked-hint">{diagnostic(stage.error)}</p>}
  </li>)}</ol>;
}

function Report({ apiBase, run }: { apiBase: string; run: Run }) {
  const dialog = useRef<HTMLDialogElement>(null);
  if (!run.reportUrl) return <p>{t('plan.theReportIsNotAvailableYet')}</p>;
  return <>
    <button className="button secondary" onClick={() => dialog.current?.showModal()}>{t('plan.viewValidationReport')}</button>
    <dialog ref={dialog} aria-label={t('plan.validationReport')}>
      <h2>{t('plan.draftVersionValidationReport', { draftRevision: run.draftRevision })}</h2>
      <RunStatusBadge run={run} />
      <p>{t('plan.noItemizedResults')}</p>
      <p>{diagnostic(run.error, run.errorCode)}</p>
      <ReportLink apiBase={apiBase} reportUrl={run.reportUrl} label={t('plan.openFullReport')} />
      <form method="dialog"><button className="button secondary">{t('plan.close')}</button></form>
    </dialog>
  </>;
}

function VersionComparison({ api, apiBase, version, draft, workspace }: { workspace: string; api: WhippetApi; apiBase: string; version: Version; draft: Draft }) {
  const load = useCallback(async (signal: AbortSignal) => version.validationRunId ? api.getRun(version.validationRunId, signal) : undefined, [api, version.validationRunId]);
  const { data, error } = useResource(load);
  const run = data?.workspaceId === workspace && data.id === version.validationRunId && data.kind === 'validation' && data.testId === version.testId &&
    data.editingSessionId === version.editingSessionId ? data : undefined;
  const lines = useMemo(() => diffLines(version.script, draft.script), [version.script, draft.script]);
  return <details>
    <summary>{t('plan.changesBetweenPublishedVersionAndDraft', { revision: version.revision, revision2: draft.revision })}</summary>
    <p>{version.description}</p>
    {error ? <Notice message={error} /> : <ReportLink apiBase={apiBase} reportUrl={run?.reportUrl} label={t('plan.publishedVersionsValidationReport')} />}
    {version.script === draft.script ? <p>{t('plan.theScriptDidNotChange')}</p> : lines ? <pre className="diff" tabIndex={0}>{collapseDiff(lines).map((line, index) =>
      line.kind === 'skip' ? t('plan.skipped', { count: line.count }) : <span key={index} className={`diff-line ${line.kind}`}>{line.kind === 'add' ? '+' : line.kind === 'del' ? '−' : ' '}{line.text}{'\n'}</span>)}</pre>
      : <><h4>{t('plan.publishedVersion')}</h4><pre>{version.script}</pre><h4>{t('plan.currentDraft')}</h4><pre>{draft.script}</pre></>}
  </details>;
}
