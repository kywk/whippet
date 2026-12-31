import { t } from './i18n';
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

const planLabels = { get draft() { return t('common.toBeConfirmed'); }, get confirmed() { return t('plan.pausedWaitingForConfirmationToContinue'); }, get running() { return t('plan.runningStageByStage'); }, get composed() { return t('plan.composedWaitingForValidationAndSummary'); }, get done() { return t('plan.wholeBatchPublished'); }, get stopped() { return t('plan.stopped'); } };
const stageLabels = { get pending() { return t('plan.waiting'); }, get authoring() { return t('plan.authoringInProgress'); }, get validating() { return t('plan.validating'); }, get ready() { return t('plan.ready'); }, get failed() { return t('common.failed2'); } };
const actionLabels = { get reuse() { return t('plan.reuse'); }, get modify() { return t('plan.changed'); }, get create() { return t('plan.create'); } };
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
      if (olderWorkflow(lastPlan.current, next)) throw new Error(t('plan.receivedOlderProgressCheckAgain2'));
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
        else { nextSummary = undefined; problems.push(t('plan.batchSummaryUnavailable', { errorMessage: errorMessage(summaryResult.reason) })); }
        if (validationResult.status === 'fulfilled' && (!validationResult.value || (validationResult.value.kind === 'validation' && validationResult.value.workspaceId === session.workspaceId && validationResult.value.draftRevision === next.baseRevision && validationResult.value.id === next.validationRunId && validationResult.value.testId === testId && validationResult.value.editingSessionId === session.id))) {
          nextValidation = validationResult.value;
        } else problems.push(t('plan.theUseCaseValidationResultIs'));
      }
      needsRetry.current = problems.length > 0;
      lastReadActive.current = hasPlanActivity(next, nextSummary, nextValidation);
      denied.current = false;
      setPlan(next); setSummary(nextSummary); setValidation(nextValidation); lastPlan.current = next ?? undefined;
      setSummaryError(problems.length ? problems.join(' ') : undefined);
      setFresh(true); setReadError(undefined);
      if (explicit) {
        setConflict(false); setConfirmation(''); setError(undefined);
        setNote(t('plan.theServerStatusWasReloadedReview'));
      }
    } catch (cause) {
      if (!current()) return;
      setFresh(false); setConfirmation(''); lastReadActive.current = true; needsRetry.current = true;
      if (cause instanceof ApiError && [401, 403].includes(cause.status)) {
        denied.current = true;
        setPlan(undefined); setValidation(undefined); setSummary(undefined); setEditor(undefined); setSplitEditor(undefined);
        setReadError(t('plan.youDoNotHaveAccessTo'));
      } else setReadError(t('plan.progressCannotBeConfirmedSoActions'));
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
    function offline() { stop(); setFresh(false); setConfirmation(''); setReadError(t('plan.reconnectingTheLastKnownProgressIs')); }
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
      setError(cause instanceof ApiError && [401, 403].includes(cause.status) ? t('plan.youDoNotHavePermissionFor')
        : t('plan.reloadAndReviewTheOriginalRecord', { errorMessage: errorMessage(cause) }));
    } finally { finishMutation(controller); }
  }

  async function splitStage(stageId: string, input: Parameters<WhippetApi['splitPlanStage']>[2]) {
    if (lock.current || disabled || editor || !splitEditor || splitStale || !plan || !controls?.edit) throw new Error(t('plan.cannotSplitRightNowCheckAgain'));
    const controller = beginMutation();
    try {
      const receipt = await api.splitPlanStage(plan.id, stageId, input, controller.signal);
      if (receipt.testId !== testId || receipt.editingSessionId !== session.id) throw new Error(t('plan.theSplitResponseBelongsToA'));
      if (controller.signal.aborted) return;
      setSplitEditor(undefined);
      setNote(t('plan.splitSavedAndEarlierResultsAre')); onRefresh();
    } catch (cause) {
      if (!controller.signal.aborted) { setConflict(true); setFresh(false); setError(t('plan.checkTheSplitResultAgainYour', { errorMessage: errorMessage(cause) })); }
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
      catch (cause) { setError(t('plan.theStageFormatDidNotPass', { errorMessage: errorMessage(cause) })); return; }
    }
    const controller = beginMutation();
    try {
      if (action === 'publish') {
        const result = await api.publishPlan(currentPlan!.id, currentPlan!.revision, summary!.runId, controller.signal);
        if (controller.signal.aborted) return;
        const expected = new Set(summary!.candidates.map((item) => item.versionId));
        if (result.usecaseVersion.validationRunId !== currentPlan!.validationRunId || result.usecaseVersion.summaryRunId !== summary!.runId || result.usecaseVersion.testId !== testId || result.usecaseVersion.editingSessionId !== session.id || result.moduleVersions.length !== expected.size || new Set(result.moduleVersions.map((item) => item.id)).size !== expected.size || result.moduleVersions.some((item) => !expected.has(item.id))) throw new Error(t('plan.thePublishResponseDoesNotMatch2'));
        onPublished(result.usecaseVersion);
        return;
      }
      if (action === 'summary') {
        const run = await api.requestPlanSummary(currentPlan!.id, currentPlan!.revision, currentPlan!.validationRunId!, controller.signal);
        if (controller.signal.aborted) return;
        if (run.testId !== testId || run.editingSessionId !== session.id || run.authorMode !== 'summary') throw new Error(t('plan.theBatchSummaryRunBelongsTo'));
        onRun(run); setNote(t('plan.theServerReturnedASummaryTask'));
      } else {
        const next = action === 'save'
          ? await api.savePlan(testId, { editingSessionId: session.id, revision: editor!.draftRevision, planRevision: editor!.planRevision, stages: stageInputs! }, controller.signal)
          : action === 'confirm' ? await api.confirmPlan(currentPlan!.id, currentPlan!.revision, controller.signal, throughStageId)
          : await api.cancelPlan(currentPlan!.id, currentPlan!.revision, controller.signal);
        if (controller.signal.aborted) return;
        if (next.testId !== testId || next.editingSessionId !== session.id) throw new Error(t('plan.thePlanResponseBelongsToA'));
        setEditor(undefined);
        setNote(t('plan.theServerReturnedPlanR', { revision: next.revision, value: planLabels[next.status], value2: action === 'cancel' ? t('plan.afterCancelingTheWorkerStillHas') : '' }));
      }
      onRefresh();
    } catch (cause) {
      if (controller.signal.aborted) return;
      setConflict(true); setFresh(false);
      setError(t('plan.reloadAndReviewBeforeDecidingNothing', { errorMessage: errorMessage(cause), value: cause instanceof ApiError && cause.status === 409 ? t('plan.statusOrVersionConflict') : t('plan.theActionWasNotConfirmed') }));
    } finally { finishMutation(controller); }
  }

  return <section className="plan-panel" aria-label={t('plan.useCasePlanAndBatchPublishing')}>
    <header className="platform-heading"><div><h3>{t('plan.testPlan2')}</h3></div><button className="button secondary compact" disabled={pending || !visible} onClick={() => { refreshNow.current?.(true); onRefresh(); }}>{t('common.reload')}</button></header>
    {error ? <Notice message={error} /> : null}{readError ? <Notice message={readError} /> : null}{note ? <p role="status">{note}</p> : null}
    {session.reclaimPending && !controls?.active && <p>{t('plan.waitingForResourcesToBeReleased2')}</p>}
    {activeRuns || hasPlanActivity(plan, summary, validation) ? <p className="inline-hint">{t('plan.theTaskContinuesInTheBackground')}</p> : null}
    {loading && plan === undefined ? <p role="status">{t('plan.loadingPlan')}</p> : null}
    {external.content}
    {plan === null && fresh && !external.content ? <p>{t('plan.describeTheFlowToTestIn')}</p> : null}
    {plan && controls ? <><p>{t('plan.planRDraftBaseR', { value: planLabels[plan.status], revision: plan.revision, baseRevision: plan.baseRevision })}</p>
      <p>{t('plan.ofStagesReady', { count: plan.stages.filter(stage => stage.status === 'ready').length, count2: plan.stages.length })}</p>
      {visible && <PlanRecovery plan={plan} controls={controls} disabled={disabled || editing} validation={validation}
        api={api} apiBase={apiBase} workspace={session.workspaceId} submit={recover} />}
      <ol className="platform-stages">{plan.stages.map((stage, index) => <li key={stage.id}><div className="platform-heading"><h4>{index + 1}. {stage.title} · {actionLabels[stage.action]}</h4><strong>{controls.resume && stage.status === 'authoring' ? t('plan.waitingForSomeoneToContinue') : stageLabels[stage.status]}</strong></div>
        <p className="identifier">{t('plan.pinnedSourceVersion', { value: stage.module?.slug ?? stage.moduleTestId ?? t('plan.moduleToBeCreated'), value2: stage.moduleVersionId ?? t('plan.create') })}</p>
        {stage.candidateVersionId ? <p className="identifier">{t('plan.candidateVersionNotPublished', { candidateVersionId: stage.candidateVersionId })}</p> : null}
        <details><summary>{t('plan.argumentsAndReturnBindings')}</summary><pre className="plan-json">{JSON.stringify(stage.args, null, 2)}</pre><p>{t('plan.bindingAlias', { value: stage.bind || t('common.notSet') })}</p></details>
        {stage.authorRunId ? <p className="identifier">Author Run {stage.authorRunId}</p> : null}{stage.validationRunId ? <p className="identifier">Validation Run {stage.validationRunId}</p> : null}
        {stage.error ? <Notice message={stage.error} /> : null}
        {stage.decomposition ? <p>{t('plan.splitFromPartOfLimitsModel', { sourceStageId: stage.decomposition.sourceStageId, ordinal: stage.decomposition.ordinal, count: stage.decomposition.count, requests: t('plan.modelRequests', { count: stage.decomposition.budget.maxModelRequests }), calls: t('plan.toolCalls', { count: stage.decomposition.budget.maxToolCalls }), value: stage.decomposition.budget.maxDurationMs / 1000 })}</p> : null}
        {controls.edit && stage.status === 'pending' && stage.action === 'create' && !stage.decomposition ? <button className="button secondary" disabled={disabled || Boolean(editor) || Boolean(splitEditor)} onClick={() => setSplitEditor({ plan, index })}>{t('plan.splitThisStageAndKeepProgress')}</button> : null}
      </li>)}</ol>
      <div className="action-row">{controls.confirm && <>
        <button className="button primary" disabled={disabled || editing} onClick={() => void mutate('confirm')}>{plan.status === 'confirmed' ? t('plan.confirmAndContinueRemainingStages') : t('plan.confirmPlanAndStart')}</button>
        <button className="button secondary" disabled={disabled || editing || !plan.stages.some(stage => stage.status === 'pending')} onClick={() => void mutate('confirm', plan.stages.find(stage => stage.status === 'pending')?.id)}>{t('plan.confirmAndRunOnlyTheNext')}</button>
      </>}
      {controls.cancel && <button className="button secondary" disabled={locked || editing} onClick={() => void mutate('cancel')}>{t('plan.stopPlan')}</button>}</div>
      {plan.status === 'draft' && plan.baseRevision !== draft.revision ? <p className="blocked-hint">{t('plan.thePlansBaseDiffersFromThe')}</p> : null}
    </> : null}
    {splitEditor ? <StageSplitForm plan={splitEditor.plan} index={splitEditor.index} disabled={disabled || splitStale} onSubmit={splitStage} onClose={() => setSplitEditor(undefined)} /> : null}
    {splitStale ? <p className="blocked-hint">{t('plan.thePlanOnTheServerWas')}</p> : null}
    {plan?.stages.some(stage => stage.decomposition) ? <p className="inline-hint">{t('plan.thisPlanHasFixedSplitBudgets')}</p> : null}
    {editor || (editable && fresh && !plan?.stages.some(stage => stage.decomposition)) ? <div className="plan-editor">{!editor ? <button className="button secondary" disabled={saveDisabled || Boolean(splitEditor)} onClick={() => setEditor({ planId: plan?.id, contextRevision: session.contextRevision, text: JSON.stringify(plan?.stages.map(editableStage) ?? [], null, 2), planRevision: plan?.revision ?? 0, draftRevision: draft.revision })}>{plan ? t('plan.reviseStages') : t('plan.createPlan')}</button> : <>
      <label className="platform-field">{t('plan.stageJsonNotSaved')}<textarea rows={14} value={editor.text} disabled={pending} onChange={(event) => setEditor({ ...editor, text: event.target.value })} /></label>
      <p className="inline-hint">{t('plan.n132LinearStagesWithThe')}</p>
      <p className="muted">{t('plan.editingBasePlanRDraftR', { planRevision: editor.planRevision, draftRevision: editor.draftRevision })}</p>
      {editorStale || !editable ? <p className="blocked-hint">{t('plan.thePlanOrDraftOnThe')}</p> : null}
      <div className="action-row"><button className="button primary" disabled={saveDisabled || editorStale || !editable || Boolean(splitEditor)} onClick={() => { void mutate('save'); }}>{t('plan.savePlan')}</button><button className="button quiet" disabled={pending} onClick={() => setEditor(undefined)}>{t('plan.discardLocalPlanEdits')}</button></div>
    </>}</div> : null}
    {plan ? <section className="platform-card"><h3>{t('plan.batchValidationAndSummary')}</h3>
      {validation ? <RunStatusBadge run={validation} /> : <p>{t('plan.noRealValidationResultForThe')}</p>}
      {summaryError ? <Notice message={summaryError} /> : null}
      {validation && <ReportLink apiBase={apiBase} reportUrl={validation.reportUrl} />}
      {controls?.active && plan.workflow?.phase !== 'reconciling' && report && <p role="status">{t('plan.preparingTheSummary')}</p>}
      {maySummarize && <button className="button secondary" disabled={disabled || editing} onClick={() => void mutate('summary')}>{t('plan.generateSummaryAgain')}</button>}
      {summary ? <><StatusBadge status={summary.status} /><p className="identifier">{t('plan.summaryRunPlanR', { runId: summary.runId, planRevision: summary.planRevision })}</p>
        {!related ? <p className="blocked-hint">{t('plan.thisSummaryIsOutOfDate')}</p> : null}
        <h4>{t('plan.candidateModulesInThisBatch', { count: summary.candidates.length })}</h4>
        {summary.candidates.length ? <ul>{summary.candidates.map((item) => <li className="identifier" key={item.versionId}>{item.name} · @lib/{item.slug} · {item.moduleKind} · r{item.revision}<br />{t('plan.candidate', { versionId: item.versionId })}<details><summary>{t('plan.batchBindings')}</summary>Test {item.testId}<br />Bundle {item.bundleHash}</details></li>)}</ul> : <p>{t('plan.thisBatchHasNoNewOr')}</p>}
        <h4>{t('plan.batchSummary')}</h4><VersionMarkdown text={summary.description ?? t('plan.theSummaryIsNotFinished')} /><p className="summary-content">{summary.backgroundSummary ?? t('plan.noBackgroundSummaryYet')}</p>{summary.message ? <p className="summary-content">{summary.message}</p> : null}
        {!summary.stale && summary.status === 'succeeded' ? <SuggestedTags tags={summary.suggestedTags} /> : null}
        <details><summary>{t('plan.batchIdentifiers')}</summary><code className="identifier">{summary.batchHash}</code></details>
      </> : <p>{t('plan.noBatchSummaryIsAvailableYet')}</p>}
      {!publishReady ? <p className="blocked-hint">{t('plan.theBatchsCandidatesSummaryAndPublishing')}</p> : null}
      {publishReady ? <p className="inline-hint">{t('plan.aiGeneratedVersionsInThisBatch')}</p> : null}
      {publishReady && <><label className="checkbox-label"><input type="checkbox" checked={Boolean(confirmationKey) && confirmation === confirmationKey} disabled={!mayPublish} onChange={(event) => setConfirmation(event.target.checked ? confirmationKey : '')} />{t('plan.iReviewedTheFullCandidateList')}</label>
      <button className="button primary" disabled={!mayPublish || confirmation !== confirmationKey} onClick={() => { void mutate('publish'); }}>{t('plan.publishBatch')}</button></>}
    </section> : null}
  </section>;
}
