import { t, useLocale } from './i18n';
import { noticed } from './notices';
import { diagnostic } from './AdvancedInfo';
import { ConversationPlan } from './ConversationPlan';
import { MessageReceipt, ReceiptHistory, receiptPending, useConversationInput } from './ConversationState';
import { memo, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { ReactNode } from 'react';
import { ApiError, errorMessage, type MessageProgress } from './api';
import { Loading, Notice, ReportLink, RunProblem, RunStatusBadge } from './components';
import { AssistantTurn, ChatScroll, Composer, UserTurn } from './chat';
import { CustomReportConversation } from './CustomReportConversation';
import { avatarForSession } from './assistantAvatar';
import type { AssistantAvatar } from './assistantAvatar';
import { collapseDiff, diffLines, diffStat } from './diff';
import { CancelRunButton } from './TestActions';
import { AuthorLiveStatus, trailFromRuns, TrailCard } from './trail';
import { capabilityReason } from './capabilities';
import { useResource } from './hooks';
import { useConversationPages } from './useConversationPages';
import { canWatchRun, isActiveRun } from './types';
import { PanelIcon, RefreshIcon, ScriptIcon } from './icons';
import type { ConversationPageMessage, ConversationScript, Draft, EditingSession, Run, Test, WhippetApi, WorkspaceCapability } from './types';

type SideTab = 'script' | 'publish' | 'runs' | 'background';

interface Props {
  api: WhippetApi;
  apiBase: string;
  testId: string;
  draft: Draft;
  draftDirty: boolean;
  draftBusy: boolean;
  runs: Run[];
  onRun: (run: Run) => void;
  onRefreshRuns: () => void;
  loadRelatedRuns: (ids: readonly string[], signal: AbortSignal) => Promise<void>;
  onSynchronized: (draft: Draft) => void;
  onUseCandidate: (script: string) => boolean;
  onOpenManual: () => void;
  onReplaceDraft?: (replyId: string, revision: number) => void;
  onEditSimilarTest: (test: Test, content: string) => void;
  handoffContent?: string;
  replacementBusy: boolean;
  aiExploration: WorkspaceCapability | undefined;

  testKind?: 'test' | 'module' | 'usecase';
  onGuardChange: (guarded: boolean) => void;
  editingSessionId: string;
  visible: boolean;
  onConversationChanged: () => void;
  onRefreshSession: () => Promise<EditingSession | undefined>;
  onShowTab: (tab: SideTab) => void;
  onWatch: (run: Run) => void;
  liveView?: ReactNode;
  sideOpen?: boolean;
  onToggleSide?: () => void;
  testName?: string;
  publishReady: boolean;
  workflowSequence?: number;
  planMode?: boolean;
}

const example = () => t('editor.checkThatTheQuantityAndTotal');
const starters = () => [
  t('editor.signInAndCheckThatThe'),
  t('editor.addAProductToTheCart'),
  t('editor.searchForAKeywordAndConfirm'),
];

function isAbort(cause: unknown) {
  return cause instanceof DOMException && cause.name === 'AbortError';
}

export function ConversationPanel({ workflowSequence, api, apiBase, testId, editingSessionId, visible, draft, draftDirty, draftBusy, runs, onRun, onRefreshRuns, loadRelatedRuns, onSynchronized, onUseCandidate, onOpenManual, onReplaceDraft, onEditSimilarTest, handoffContent, replacementBusy, onGuardChange, onConversationChanged, onRefreshSession, onShowTab, onWatch, liveView, sideOpen, onToggleSide, aiExploration, testKind, testName, publishReady, planMode = false }: Props) {
  const avatar = useMemo(() => avatarForSession(editingSessionId), [editingSessionId]);
  const { conversation, fetchConversation, abortLatest, loadOlder, loadingOlder, olderError, setSimilarTest } =
    useConversationPages(api, testId, editingSessionId, visible, loadRelatedRuns);
  const [content, setContent] = useConversationInput(editingSessionId);
  const [planBusy, setPlanBusy] = useState(false);
  const [planRunning, setPlanRunning] = useState(false);
  const initialized = useRef(false);
  useEffect(() => {
    if (!visible || initialized.current) return;
    initialized.current = true;
    if (planMode && sideOpen) onToggleSide?.();
    document.getElementById('author-message')?.focus();
  }, [visible, planMode, sideOpen, onToggleSide]);
  const loadedHandoff = useRef(false);
  useEffect(() => {
    if (!handoffContent || loadedHandoff.current) return;
    loadedHandoff.current = true;
    if (content !== handoffContent && !content.endsWith(`\n\n${handoffContent}`)) {
      setContent(content.trim() ? `${content}\n\n${handoffContent}` : handoffContent);
    }
  }, [handoffContent, content, setContent]);
  const [refreshing, setRefreshing] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [synchronizing, setSynchronizing] = useState(false);
  const [reportWriting, setReportWriting] = useState(false);
  const [loadError, setLoadError] = useState<string>();
  const [submitError, setSubmitError] = useState<string>();
  const [syncError, setSyncError] = useState<string>();
  const [note, setNote] = useState<string>();
  const [refreshRevision, setRefreshRevision] = useState(0);
  const [continueConflict, setContinueConflict] = useState<string>();
  const [continueChecked, setContinueChecked] = useState<string>();
  const [continuedSources, setContinuedSources] = useState<string[]>([]);
  const [sentRunId, setSentRunId] = useState<string>();
  const [dismissedRecommendationId, setDismissedRecommendationId] = useState<string>();
  const handledRuns = useRef(new Set<string>());
  const submitLock = useRef(false);
  const submitController = useRef<AbortController | null>(null);
  const [progress, setProgress] = useState<MessageProgress>();
  const refreshMessage = useRef(() => {});
  refreshMessage.current = () => { setRefreshRevision(value => value + 1); onRefreshRuns(); void onRefreshSession().catch(() => undefined); };
  useEffect(() => {
    setProgress(undefined);
    return api.watchMessage?.(editingSessionId, value => {
      setProgress(value);
      if (value?.refresh) refreshMessage.current();
    });
  }, [api, editingSessionId]);
  const composerGuarded = planBusy || (submitting && !progress?.cancel) || synchronizing || reportWriting;
  useEffect(() => { onGuardChange(composerGuarded); return () => onGuardChange(false); }, [composerGuarded, onGuardChange]);
  useEffect(() => () => submitController.current?.abort(), []);
  useEffect(() => {
    if (!visible) return;
    let stopped = false;
    setRefreshing(true);
    fetchConversation(workflowSequence != null).then(
      () => { if (!stopped) setLoadError(undefined); },
      (cause: unknown) => { if (!stopped && !isAbort(cause)) setLoadError(errorMessage(cause)); },
    ).finally(() => { if (!stopped) setRefreshing(false); });
    return () => { stopped = true; };
  }, [visible, fetchConversation, refreshRevision, workflowSequence]);

  const runById = useMemo(() => {
    const index = new Map<string, Run>();
    for (const run of runs) {
      if (!index.has(run.id)) index.set(run.id, run);
    }
    return (id?: string) => id === undefined ? undefined : index.get(id);
  }, [runs]);
  const lastAuthor = runs.find((run) => run.kind === 'author' && run.authorMode !== 'summary');
  const partialId = lastAuthor?.authorPartialReason && !lastAuthor.authorPartial ? lastAuthor.id : undefined;
  const loadPartial = useCallback(async (signal: AbortSignal) => {
    if (!partialId) return undefined;
    const run = await api.getRun(partialId, signal);
    if (run.id !== partialId || run.testId !== testId || run.editingSessionId !== editingSessionId || !run.authorPartial) {
      throw new ApiError(t('editor.thePartialCompletionDetailsDoNot'), 'INVALID_RESPONSE');
    }
    return run;
  }, [api, testId, editingSessionId, partialId]);
  const partialDetail = useResource(loadPartial);
  const conversationRun = runById(conversation?.activeRunId);
  const trackedId = (conversationRun?.authorMode === 'summary' ? undefined : conversation?.activeRunId) || lastAuthor?.id || sentRunId;
  const trackedRun = runById(trackedId);
  const authorActive = Boolean((trackedId && (!trackedRun || isActiveRun(trackedRun))) || runs.some((run) => run.kind === 'author' && isActiveRun(run)));

  useEffect(() => {
    if (workflowSequence != null || !visible || !authorActive) return;
    let stopped = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    async function poll() {
      if (document.hidden) return;
      try {
        await fetchConversation();
        if (!stopped) setLoadError(undefined);
      } catch (cause) {
        if (!stopped && !isAbort(cause)) setLoadError(t('editor.couldNotUpdateTheConversationRetrying', { errorMessage: errorMessage(cause) }));
      }
      if (!stopped) timer = setTimeout(poll, 2_000);
    }
    timer = setTimeout(poll, 2_000);
    return () => { stopped = true; clearTimeout(timer); };
  }, [visible, authorActive, fetchConversation, workflowSequence]);

  const completedKey = trackedRun && !isActiveRun(trackedRun) ? `${trackedRun.id}:${trackedRun.status}` : '';
  useEffect(() => {
    if (!visible || !completedKey || handledRuns.current.has(completedKey)) { setSynchronizing(false); return; }
    const controller = new AbortController();
    setSynchronizing(true);
    Promise.all([fetchConversation(), api.getDraft(testId, editingSessionId, controller.signal)]).then(
      ([, nextDraft]) => {
        if (controller.signal.aborted) return;
        handledRuns.current.add(completedKey);
        onSynchronized(nextDraft);
        onRefreshRuns();
        void onRefreshSession().catch(() => undefined);
        setSyncError(undefined); setLoadError(undefined);
      },
      (cause: unknown) => {
        if (controller.signal.aborted || isAbort(cause)) return;
        setSyncError(t('editor.theAiTaskFinishedButThe', { errorMessage: errorMessage(cause) }));
      },
    ).finally(() => { if (!controller.signal.aborted) setSynchronizing(false); });
    return () => controller.abort();
  }, [api, testId, editingSessionId, visible, completedKey, refreshRevision, fetchConversation, onSynchronized, onRefreshRuns, onRefreshSession]);

  const loading = !conversation && !loadError;
  const similarTest = conversation?.similarTest;
  const chatBlocked = submitting || receiptPending(progress) || loading || refreshing || composerGuarded || authorActive || draftDirty || draftBusy || !conversation || Boolean(loadError || syncError);
  const planHeld = planMode && (planRunning || (sideOpen && !similarTest));
  const blocked = chatBlocked || planHeld;
  const reason = planHeld ? (sideOpen ? t('editor.collapseThePanelAndReviewThe') : t('editor.reviewThePlansProgressFirstYou')) : authorActive ? t('editor.aiIsWorkingOnThisTurn')
    : draftDirty ? t('editor.youHaveUnsavedScriptChangesSave')
      : draftBusy ? t('editor.aDraftActionSyncOrVersion')
        : loadError || syncError ? t('editor.theConversationIsNotSyncedYet')
          : similarTest ? t('editor.chooseWhetherToEditTheExisting') : undefined;

  function trackSentRun(run: Run, revision: number) {
    abortLatest();
    onRun(run);
    setSentRunId(run.id);
    onConversationChanged();
    setNote(planMode ? undefined : run.authorEngine === 'external'
      ? t('editor.messageSentUsingSavedDraftVersion', { revision, value: testKind === 'module' ? t('editor.sharedStep') : t('editor.script') })
      : t('editor.messageSentUsingSavedDraftVersion2', { revision }));
    setRefreshRevision((value) => value + 1);
  }

  async function send(overrideText?: string) {
    const outgoing = overrideText ?? content;
    const outgoingCount = Array.from(outgoing).length;
    if (submitLock.current || blocked || similarTest || !outgoing.trim() || outgoingCount > 16_000) return;
    submitLock.current = true; setProgress(undefined); setSubmitting(true); setSubmitError(undefined); setNote(undefined);
    const controller = new AbortController(); submitController.current = controller;
    const revision = draft.revision;
    try {
      const result = await api.sendMessage(testId, editingSessionId, outgoing, revision, controller.signal);
      if (controller.signal.aborted) return;
      if (result.conversationId !== conversation?.id) throw new ApiError(t('editor.theResponseBelongsToADifferent'), 'SESSION_CONFLICT');
      if (overrideText === undefined) setContent('');
      if (result.similarTest) {
        setSimilarTest(result.conversationId, result.similarTest);
        return;
      }
      trackSentRun(result.run, revision);
    } catch (cause) {
      if (controller.signal.aborted) return;
      if (cause instanceof ApiError && ['author_clarification_required', 'needs_input', 'cancelled'].includes(cause.code)) {
        setProgress({ text: cause.message });
        setRefreshRevision(value => value + 1);
        return;
      }
      const conflict = cause instanceof ApiError && cause.status === 409;
      setSubmitError(`${errorMessage(cause)} ${conflict ? t('editor.checkTheSavedDraftVersionOr') : t('editor.ifYouAreNotSureThe')}`);
      setRefreshRevision((value) => value + 1); onRefreshRuns();
    } finally { if (!controller.signal.aborted) setSubmitting(false); submitLock.current = false; }
  }

  async function decideSimilarity(selection: 'continue' | 'edit') {
    if (submitLock.current || blocked || !similarTest) return;
    submitLock.current = true;
    setSubmitting(true);
    setSubmitError(undefined);
    const controller = new AbortController();
    submitController.current = controller;
    const revision = draft.revision;
    try {
      const result = await api.decideSimilarTest(testId, editingSessionId, similarTest.id, revision, selection, controller.signal);
      if (controller.signal.aborted) return;
      if (result.test) {
        if (result.test.id !== similarTest.testId) throw new ApiError(t('editor.theOpenedTestIsNotThe'), 'INVALID_RESPONSE');
        onEditSimilarTest(result.test, similarTest.content);
        return;
      }
      if (conversation) setSimilarTest(conversation.id, undefined);
      if (content.trim() === similarTest.content) setContent('');
      trackSentRun(result.run, revision);
    } catch (cause) {
      if (!controller.signal.aborted) {
        setSubmitError(errorMessage(cause));
        setRefreshRevision((value) => value + 1);
        onRefreshRuns();
      }
    } finally {
      if (!controller.signal.aborted) setSubmitting(false);
      submitLock.current = false;
    }
  }

  const authorPartial = lastAuthor?.authorPartial ?? (partialDetail.data?.id === partialId ? partialDetail.data?.authorPartial : undefined);
  const partialRun = lastAuthor && authorPartial ? { ...lastAuthor, authorPartial } : undefined;
  // Both fields belong to the immutable source Run, never the current Draft.
  const expectedRevision = partialRun?.authorPartial?.appliedRevision ?? partialRun?.draftRevision;
  const partialMatches = Boolean(partialRun && partialRun.status === 'succeeded' &&
    (partialRun.authorMode === 'edit' || partialRun.authorMode === undefined) &&
    partialRun.testId === testId && partialRun.editingSessionId === editingSessionId &&
    expectedRevision !== undefined && expectedRevision === draft.revision);
  const canContinue = partialMatches && !blocked && !similarTest &&
    !runs.some(isActiveRun) && !continuedSources.includes(partialRun!.id) && continueConflict !== partialRun!.id;

  async function continuePartial() {
    if (submitLock.current || !canContinue || !partialRun || expectedRevision === undefined) return;
    submitLock.current = true; setProgress(undefined); setSubmitting(true); setSubmitError(undefined); setNote(undefined);
    const controller = new AbortController(); submitController.current = controller;
    try {
      const result = await api.continueAuthor(partialRun.id, editingSessionId, expectedRevision, controller.signal);
      if (controller.signal.aborted) return;
      if (result.run.testId !== testId || result.run.editingSessionId !== editingSessionId || result.conversationId !== conversation?.id) {
        throw new ApiError(t('editor.theResponseBelongsToADifferent2'), 'INVALID_RESPONSE');
      }
      setContinuedSources((current) => [...current, partialRun.id]);
      abortLatest();
      onRun(result.run); setSentRunId(result.run.id); onConversationChanged();
      setNote(t('editor.requestToContinueReceivedValidationAnd'));
      setRefreshRevision((value) => value + 1);
    } catch (cause) {
      if (controller.signal.aborted) return;
      // Lock all uncertain outcomes until an explicit read/confirmation. No POST retries.
      setContinueConflict(partialRun.id); setContinueChecked(undefined);
      setSubmitError(cause instanceof ApiError && cause.code === 'continuation_budget_exhausted'
        ? t('editor.theContinuationLimitWasReachedOr')
        : cause instanceof ApiError && cause.status === 409
        ? t('editor.theConditionsForContinuingChangedOr')
        : t('editor.couldNotConfirmThatWorkContinued', { errorMessage: errorMessage(cause) }));
      onRefreshRuns();
    } finally { if (!controller.signal.aborted) setSubmitting(false); submitLock.current = false; }
  }

  async function reloadPartial() {
    if (submitLock.current || !partialRun) return;
    submitLock.current = true; setSubmitting(true); setContinueChecked(undefined);
    const controller = new AbortController(); submitController.current = controller;
    try {
      const [nextDraft] = await Promise.all([
        api.getDraft(testId, editingSessionId, controller.signal), fetchConversation(), onRefreshSession(),
      ]);
      if (controller.signal.aborted) return;
      onSynchronized(nextDraft); onRefreshRuns();
      if (nextDraft.revision === expectedRevision) {
        setContinueChecked(partialRun.id);
        setSubmitError(t('editor.draftReloadedReviewItThenConfirm'));
      } else {
        setSubmitError(t('editor.theCurrentDraftVersionDoesNot', { revision: nextDraft.revision, value: expectedRevision ?? t('common.unknown') }));
      }
    } catch (cause) { if (!controller.signal.aborted && !isAbort(cause)) setSubmitError(errorMessage(cause)); }
    finally { if (!controller.signal.aborted) setSubmitting(false); submitLock.current = false; }
  }

  const messages = conversation?.messages ?? [];
  const lastMessage = messages[messages.length - 1];
  const pendingTurn = authorActive && (!lastMessage || lastMessage.role === 'user');
  const lastAssistantIndex = messages.reduce((found, message, index) => message.role === 'assistant' ? index : found, -1);
  const lastAssistantMessage = lastAssistantIndex >= 0 ? messages[lastAssistantIndex] : undefined;
  const recommendationActions = onReplaceDraft && lastMessage?.role === 'assistant' && lastMessage.newTestNeeded &&
    lastMessage.baseRevision === draft.revision && lastMessage.id !== dismissedRecommendationId ? (
      <div className="action-row new-test-actions">
        <button type="button" className="button danger-outline" disabled={blocked || replacementBusy} onClick={() => onReplaceDraft(lastMessage.id, draft.revision)}>{t('editor.discardTheDraftAndAddA')}</button>
        <button type="button" className="button secondary" disabled={submitting || replacementBusy} onClick={() => {
          setDismissedRecommendationId(lastMessage.id);
          document.getElementById('author-message')?.focus();
        }}>{t('editor.continueEditing')}</button>
      </div>
    ) : null;
  const lastTurnChangedDraft = lastAssistantMessage
    ? (lastAssistantMessage.hasProposedScript || lastAssistantMessage.appliedRevision !== undefined)
    : undefined;
  const lastTurnTouchedPipeline = Boolean(lastTurnChangedDraft || lastAssistantMessage?.validationRunId);
  const language = useLocale();
  const trail = useMemo(
    () => trailFromRuns(runs, { id: editingSessionId, draftRevision: draft.revision, latestTurnChangedDraft: lastTurnChangedDraft }),
    [runs, editingSessionId, draft.revision, lastTurnChangedDraft, language],
  );
  // 僅在任務失敗、本輪有腳本/驗證進展、或尚未有對話但已有執行紀錄時顯示四站進度卡；AI 執行中已由對話氣泡即時顯示步驟，純對話與環境問題回報保持自然對話呈現。
  const showTrail = !planMode && !partialRun && ((trail.running && !pendingTurn) || (!authorActive && (trail.failed || lastTurnTouchedPipeline)) || (messages.length === 0 && runs.length > 0 && !pendingTurn));
  const failedStage = trail.failed ? trail.stages[trail.step - 1] : undefined;
  const failedRun = runById(failedStage?.runId);
  const canRepairValidation = failedStage?.key === 'validate' && failedRun?.status === 'failed';
  const activeRun = runs.find(isActiveRun);
  const watchRun = runs.find((run) => run.kind === 'validation' && canWatchRun(run))
    ?? (aiExploration?.available && trackedRun && canWatchRun(trackedRun) ? trackedRun : undefined);
  const watchAction = watchRun ? <button className="button secondary compact" onClick={() => onWatch(watchRun)}>{t('common.watchLive')}</button> : null;
  const scrollWatch = `${lastMessage?.sequence ?? ''}:${similarTest?.id ?? ''}:${pendingTurn}:${trackedRun?.progressEvents?.length ?? 0}:${trail.step}:${trail.running}:${failedRun?.id ?? ''}:${loading}`;
  // 隨介面語言送出。Server 與 Worker 以關鍵字分類意圖，兩種句子都有分類測試（stage.test.ts、notice_test.go）。
  const repairPrompt = planMode ? t('editor.suggestPlanChangesPrompt') : t('editor.investigateValidationFailurePrompt');

  const trailFooter = <>
    <span className="foot-note">{trail.running ? t('editor.youCanLeaveTheTaskContinues') : trail.awaitingPublish ? t('editor.theSummaryIsDoneCheckWhether') : null}</span>
    <span className="foot-actions">
      {activeRun ? <CancelRunButton api={api} run={activeRun} onUpdated={onRun} /> : null}
      {canRepairValidation && !trail.running ? <button className="button primary compact" disabled={blocked} onClick={() => { void send(repairPrompt); }}>{t('editor.askAiToInvestigateAndFix')}</button> : null}
      {trail.running ? <>{watchAction}<button className="button quiet compact" onClick={() => onShowTab('runs')}>{t('editor.viewRuns')}</button></>
        : trail.awaitingPublish ? <button className="button primary compact" onClick={() => onShowTab('publish')}>{t('editor.goToPublish')}</button>
          : <button className="button secondary compact" onClick={() => onShowTab('publish')}>{failedStage?.key === 'summary' ? t('editor.goToRetrySummary') : t('editor.goToValidateAndPublish')}</button>}
    </span>
  </>;

  const refreshConversation = useCallback(() => {
    setRefreshRevision((value) => value + 1);
    onRefreshRuns();
  }, [onRefreshRuns]);

  const conversationId = conversation?.id;
  const reportApi = testKind === 'test' && draft.validationStatus === 'succeeded' && draft.validationRunId && !draftDirty ? api.draftCustomReport : undefined;
  const loadScript = useCallback((messageId: string, signal: AbortSignal) => {
    if (!conversationId) throw new ApiError(t('editor.theConversationHasNotLoadedYet'), 'INVALID_RESPONSE');
    return api.getConversationScript(testId, editingSessionId, conversationId, messageId, signal);
  }, [api, testId, editingSessionId, conversationId]);

  return <div className={planMode ? 'chat qa-chat' : 'chat'}>
    <div className="chat-bar">
      <span className="ds-status" data-tone={aiExploration?.available === true ? 'success' : undefined} title={capabilityReason(aiExploration)}>{t('editor.aiExploration', { value: aiExploration ? aiExploration.available ? t('common.available') : t('editor.notReady') : t('common.unknown') })}</span>
      <span className="chat-bar-spacer" />
      {!planMode ? <button className="button quiet compact" disabled={draftBusy || submitting || synchronizing} onClick={onOpenManual}><ScriptIcon />{t('editor.editScriptManually')}</button> : null}
      <button className="rail-icon-button light small" aria-label={t('editor.refreshConversation')} title={t('editor.refreshConversation')} disabled={refreshing || composerGuarded} onClick={refreshConversation}><RefreshIcon /></button>
      {onToggleSide ? <button className={`button ${sideOpen ? 'quiet' : 'secondary'} compact side-toggle${!sideOpen ? ' is-closed' : ''}`} disabled={planBusy} aria-expanded={Boolean(sideOpen)} title={sideOpen ? t('editor.collapseRightPanel') : t('editor.expandRightPanel')} onClick={onToggleSide}><PanelIcon />{sideOpen ? t('editor.collapsePanel') : t('common.moreDetails')}{publishReady ? <span className="tab-dot ok" aria-hidden="true" /> : null}</button> : null}
    </div>
    <div className={planMode ? 'qa-body' : 'qa-body-default'}>
    <ChatScroll watch={scrollWatch} label={t('editor.conversationMessages')}>
      {loading ? <Loading text={t('editor.loadingConversation')} /> : null}
      {loadError ? <Notice message={loadError} /> : null}
      {syncError ? <Notice message={syncError} /> : null}
      {conversation && messages.length === 0 && !pendingTurn && !similarTest ? <div className="chat-empty">
        <h2>{t('editor.whatFlowDoYouWantTo')}</h2>
        <p>{planMode ? t('editor.describeWhatToTestWhoIs') : t('editor.describeTheStepsAndExpectedResults')}</p>
        {aiExploration?.available !== true ? <p className="inline-hint">{t('editor.aiExplorationIsNotConfirmedAs')}</p> : null}
        {planMode ? <p>{example()}</p> : <ul className="starters" aria-label={t('editor.suggestedOpenings')}>{starters().map((text) => <li key={text}><button className="starter" onClick={() => setContent(text)}>{text}</button></li>)}</ul>}
      </div> : null}
      {conversation?.before ? <div className="action-row">
        <button className="button secondary compact" disabled={loadingOlder} onClick={() => { void loadOlder(); }}>{loadingOlder ? t('editor.loadingEarlierMessages') : t('editor.loadEarlierMessages')}</button>
        {olderError ? <Notice message={olderError} /> : null}
      </div> : null}
      <ol className="turns" aria-label={t('editor.savedConversationMessages')}>
        {messages.map((message, index) => message.role === 'user'
          ? <UserTurn key={message.id} message={message} />
          : <ConversationMessage key={message.id} avatar={avatar} message={message} latest={index === lastAssistantIndex} loadScript={loadScript}
            run={runById(message.runId)} validation={runById(message.validationRunId)} apiBase={apiBase} onRefreshRuns={refreshConversation} onUseCandidate={onUseCandidate} onRequestRepair={index === lastAssistantIndex ? () => { void send(repairPrompt); } : undefined}
            candidateDisabled={blocked || planMode || message !== lastMessage || message.baseRevision !== draft.revision} actions={message === lastMessage ? recommendationActions : null} />)}
        {similarTest ? <UserTurn message={{ id: similarTest.id, role: 'user', content: similarTest.content, createdAt: similarTest.createdAt }} /> : null}
        {similarTest ? <AssistantTurn avatar={avatar}>
          <section className="artifact" aria-label={t('editor.similarTestFound')}>
            <div className="artifact-body">
              <p role="status">{t('editor.aSimilarTestAlreadyExistsEdit', { name: similarTest.name })}</p>
              <div className="action-row">
                <button type="button" className="button primary" disabled={blocked} onClick={() => { void decideSimilarity('edit'); }}>{t('editor.editExistingScript')}</button>
                <button type="button" className="button secondary" disabled={blocked} onClick={() => { void decideSimilarity('continue'); }}>{t('editor.continueWithNew')}</button>
              </div>
            </div>
          </section>
        </AssistantTurn> : null}
        {pendingTurn ? <AssistantTurn avatar={avatar} pending>
          <AuthorLiveStatus run={trackedRun ?? activeRun} mode="edit" />
          <div className="pending-actions">
            {activeRun ? <CancelRunButton api={api} run={activeRun} onUpdated={onRun} /> : null}
            {watchAction}
            <button className="button quiet compact" onClick={() => onShowTab('runs')}>{t('editor.viewRuns')}</button>
          </div>
        </AssistantTurn> : null}
      </ol>
      <ReceiptHistory progress={progress} />
      {partialId && partialDetail.loading ? <Loading text={t('editor.loadingPartialCompletionDetails')} /> : null}
      {partialId && partialDetail.error ? <Notice message={partialDetail.error} retry={partialDetail.retry} retryLabel={t('editor.reloadPartialCompletionDetails')} /> : null}
      {partialRun ? <section className="artifact partial-card" aria-label={t('editor.partialCompletionAndContinuing')}>
        <h3>{t('editor.partiallyComplete', { value: partialRun.authorPartial!.reason === 'checkpoint_saved' ? t('editor.candidateSaved') : t('editor.budgetUsedUp') })}</h3>
        <details className="advanced-info"><summary>{t('common.moreDetails')}</summary>{t('editor.taskId', { id: partialRun.id })}</details>
        <p>{t('editor.expectedDraftVersion', { value: expectedRevision ?? t('common.unknown') })}</p>
        <p className="summary-content">{t('editor.nextStep', { nextStep: noticed(partialRun.authorPartial!.nextStep, partialRun.authorPartial!.notices) })}</p>
        <p>{partialRun.authorPartial!.checkpoint?.moduleHash ? t('editor.theSharedStepsAndRelatedSettings') : partialRun.authorPartial!.checkpoint ? t('editor.theLastCandidateThatPassedA') : t('editor.noTrialRunPassedSoNo')}</p>
        <p className="inline-hint">{t('editor.theDraftBackgroundAndRunResources')}</p>
        {!partialMatches ? <p className="blocked-hint">{t('editor.cannotContinueTheOriginalTaskDoes')}</p> : null}
        {partialMatches ? <button className="button primary" disabled={!canContinue} onClick={() => { void continuePartial(); }}>{submitting ? t('common.working') : t('editor.continue')}</button> : null}
        {continueConflict === partialRun.id ? <div className="action-row">
          <button className="button secondary" disabled={submitting || draftDirty || draftBusy} onClick={() => { void reloadPartial(); }}>{t('editor.reloadDraftAndConversation')}</button>
          {continueChecked === partialRun.id && partialMatches ? <button className="button secondary" disabled={blocked} onClick={() => { setContinueConflict(undefined); setContinueChecked(undefined); setSubmitError(undefined); }}>{t('editor.iReviewedTheDraftAllowAnother')}</button> : null}
        </div> : null}
      </section> : null}
      {showTrail && !partialId ? <div className="trail-slot">
        <TrailCard trail={trail} title={t('editor.currentProgress')} footer={failedStage?.key === 'author' && !trail.running && !activeRun ? undefined : trailFooter} />
        {failedRun ? <RunProblem run={failedRun} /> : null}
        {synchronizing ? <p className="inline-hint" role="status">{t('editor.syncingTheConversationDraftAndValidation')}</p> : null}
      </div> : null}
      {planMode && !authorActive && trackedRun ? <RunProblem run={trackedRun} /> : null}
      {!pendingTurn && (!showTrail || !trail.running) && watchAction ? <div className="pending-actions">{watchAction}</div> : null}
      {reportApi ? <CustomReportConversation key={`${editingSessionId}:${draft.revision}:${draft.validationRunId}`} api={reportApi}
        apiBase={apiBase} testId={testId} sessionId={editingSessionId} draftRevision={draft.revision} validationReportUrl={draft.reportUrl}
        visible={visible} disabled={blocked || Boolean(similarTest)} refreshKey={`${refreshRevision}:${completedKey}`}
        onWritingChange={setReportWriting} onRefreshRuns={onRefreshRuns}
        onRefreshEditor={() => { refreshConversation(); void onRefreshSession().catch(() => undefined); }}
        onDiscuss={() => document.getElementById('author-message')?.focus()} onShowPublish={() => onShowTab('publish')} /> : null}
      {liveView}
    </ChatScroll>
    {planMode && <ConversationPlan workflowSequence={workflowSequence} api={api} apiBase={apiBase} name={testName} draft={draft}
      visible={visible && !sideOpen && !similarTest} blocked={chatBlocked || !!replacementBusy} editing={!!content.trim()}
      refreshKey={`${refreshRevision}:${completedKey}:${lastMessage?.sequence}`}
      onBusy={setPlanBusy} onRunning={setPlanRunning}
      onRefresh={() => { onRefreshRuns(); void onRefreshSession().catch(() => undefined); }}
      onEdit={() => document.getElementById('author-message')?.focus()} />}
    <div className="composer-dock">
      <MessageReceipt progress={progress} sending={submitting} />
      {submitError ? <><Notice message={submitError} /><a href="#author-message">{t('editor.backToTestRequest')}</a></> : null}
      <Composer extraActions={planMode && !messages.length && !similarTest && !content && !submitting ?
        <button className="button quiet compact" type="button" onClick={() => {
          setContent(example());
          document.getElementById('author-message')?.focus();
        }}>{t('editor.useAnExample')}</button> : null} id="author-message" label={t('editor.testRequestOrChangeMessage')} value={content} onChange={setContent} onSubmit={() => { void send(); }} placeholder={messages.length ? t('editor.addStepsOrExpectedResultsOr') : t('editor.describeTheFlowToTestAnd')} sending={submitting} canSend={!blocked && !similarTest} reason={reason ?? (note && !content ? note : undefined)} helper={planMode ? t('editor.draftVersionEnterToSendShift', { revision: draft.revision }) : t('editor.playwrightTestingConversationUsingSavedDraft', { revision: draft.revision })} />
      {publishReady ? <p className="dock-hint">{t('editor.validationAndSummaryAreReadyIf')}</p> : null}
    </div>
    </div>
  </div>;
}

type LoadScript = (messageId: string, signal: AbortSignal) => Promise<ConversationScript>;

function ScriptChange({ message, loadScript, candidateDisabled, run, onUseCandidate }: {
  message: ConversationPageMessage; loadScript: LoadScript; candidateDisabled: boolean; run?: Run; onUseCandidate: (script: string) => boolean;
}) {
  const [requested, setRequested] = useState(false);
  const isCandidate = message.hasProposedScript && message.appliedRevision == null;
  const title = t('editor.scriptChanges', { value: message.baseRevision != null ? t('editor.draftVersion', { baseRevision: message.baseRevision }) : '', value2: isCandidate ? t('editor.candidateNotApplied') : t('editor.draftVersion2', { appliedRevision: message.appliedRevision }) });
  return <section className="artifact script-change" aria-label={title}>
    <header className="artifact-head"><strong>{title}</strong>
      <span className="ds-status" data-tone={isCandidate ? 'warning' : 'success'}>{isCandidate ? t('editor.notApplied') : t('editor.appliedToDraft')}</span></header>
    <details onToggle={(event) => { if (event.currentTarget.open) setRequested(true); }}>
      <summary className="artifact-note">{t('editor.viewScriptChanges')}</summary>
      {requested ? <ScriptComparison messageId={message.id} loadScript={loadScript} isCandidate={isCandidate} candidateDisabled={candidateDisabled} run={run} onUseCandidate={onUseCandidate} /> : null}
    </details>
  </section>;
}

function ScriptComparison({ messageId, loadScript, isCandidate, candidateDisabled, run, onUseCandidate }: {
  messageId: string; loadScript: LoadScript; isCandidate: boolean; candidateDisabled: boolean; run?: Run; onUseCandidate: (script: string) => boolean;
}) {
  const load = useCallback((signal: AbortSignal) => loadScript(messageId, signal), [loadScript, messageId]);
  const detail = useResource(load);
  const [appliedToEditor, setAppliedToEditor] = useState(false);
  const [expanded, setExpanded] = useState(false);
  const before = detail.data?.baseScript;
  const after = detail.data?.resultScript;
  const lines = useMemo(() => before !== undefined && after !== undefined ? diffLines(before, after) : undefined, [before, after]);
  const stat = useMemo(() => lines ? diffStat(lines) : undefined, [lines]);
  const items = useMemo(() => lines ? (expanded ? lines : collapseDiff(lines, 1)) : undefined, [lines, expanded]);
  if (detail.loading) return <Loading text={t('editor.loadingScriptChanges')} />;
  if (detail.error) return <Notice message={detail.error} retry={detail.retry} retryLabel={t('editor.reloadScriptChanges')} />;
  return <>
    {stat ? <div className="artifact-head artifact-meta"><span className="add">+{stat.added}</span><span className="del">−{stat.removed}</span></div> : null}
    {items ? (stat && stat.added + stat.removed === 0 ? <p className="artifact-note">{t('editor.theScriptDidNotChange')}</p> : <pre className="diff" tabIndex={0}>{items.map((item, index) => item.kind === 'skip'
      ? <button key={index} className="diff-skip" onClick={() => setExpanded(true)}>{t('editor.showUnchanged', { count: item.count })}</button>
      : <span key={index} className={`diff-line ${item.kind}`}><i>{item.after ?? item.before}</i><b aria-hidden="true">{item.kind === 'add' ? '+' : item.kind === 'del' ? '−' : ' '}</b>{item.text || ' '}{'\n'}</span>)}</pre>)
      : <div className="code-comparison">
        <section><h4>{t('editor.before')}</h4>{before === undefined ? <p className="muted">{t('editor.thisMessageHasNoReadableSnapshot')}</p> : <pre>{before || t('editor.emptyScript')}</pre>}</section>
        <section><h4>{isCandidate ? t('editor.candidateScriptNotApplied') : t('editor.after')}</h4>{after === undefined ? <p className="muted">{t('editor.thisMessageHasNoReadableScript')}</p> : <pre>{after || t('editor.emptyScript')}</pre>}</section>
      </div>}
    {expanded && lines ? <footer className="artifact-foot"><button className="button quiet compact" onClick={() => setExpanded(false)}>{t('editor.showChangesOnly')}</button></footer> : null}
    {isCandidate ? <footer className="artifact-foot"><span className="foot-note">{t('editor.theCandidateDoesNotOverwriteThe', { value: run?.status !== 'succeeded' ? t('editor.failedOrCanceledTasksCannotBe') : '' })}</span>
      <span className="foot-actions"><button className="button secondary compact" disabled={after === undefined || candidateDisabled || run?.status !== 'succeeded'} onClick={() => { if (after !== undefined && onUseCandidate(after)) setAppliedToEditor(true); }}>{t('editor.loadCandidateIntoEditor')}</button></span>
      {appliedToEditor ? <p className="action-message" role="status">{t('editor.loadedIntoTheEditorNotSaved')}</p> : null}</footer> : null}
  </>;
}

const ConversationMessage = memo(function ConversationMessage({ avatar, message, latest, loadScript, run, validation, apiBase, onRefreshRuns, onUseCandidate, onRequestRepair, candidateDisabled, actions }: {
  avatar: AssistantAvatar;
  message: ConversationPageMessage; latest: boolean; loadScript: LoadScript; run?: Run; validation?: Run; apiBase: string;
  onRefreshRuns: () => void; onUseCandidate: (script: string) => boolean; onRequestRepair?: () => void; candidateDisabled: boolean;
  actions: ReactNode;
}) {
  useLocale();
  const hasScript = message.hasProposedScript || message.appliedRevision !== undefined;
  const validationFailed = validation?.status === 'failed';
  return <AssistantTurn avatar={avatar} time={message.createdAt}>
    {message.content ? <p className="message-content">{noticed(message.content, message.notices)}</p> : null}
    {actions}
    {hasScript ? <ScriptChange message={message} loadScript={loadScript} candidateDisabled={candidateDisabled} run={run} onUseCandidate={onUseCandidate} /> : null}
    {message.validationRunId ? <section className="artifact validation" aria-label={t('editor.continuationValidation')}>
      <header className="artifact-head"><strong>{t('editor.continuationValidation')}</strong>{validation ? <RunStatusBadge run={validation} /> : null}</header>
      <div className="artifact-body">{validation ? <><ReportLink reportUrl={validation.reportUrl} apiBase={apiBase} label={t('editor.viewContinuationValidationReport')} /><RunProblem run={validation} />{validation.error ? <details className="error-details"><summary>{t('editor.viewTechnicalDetails')}</summary><pre className="run-error">{diagnostic(validation.error, validation.errorCode)}</pre></details> : null}</> : <button className="button quiet compact" onClick={onRefreshRuns}>{t('editor.refreshValidationRuns')}</button>}</div>
      {validationFailed && latest ? <footer className="artifact-foot">
        <span className="foot-note">{t('editor.validationFailedAskAiToInvestigate')}</span>
        <span className="foot-actions"><button className="button secondary compact" disabled={candidateDisabled} onClick={onRequestRepair}>{t('editor.askAiToInvestigateAndFix')}</button></span>
      </footer> : null}
    </section> : null}
    {latest ? <span className="sr-only">{t('editor.latestAiReply')}</span> : null}
  </AssistantTurn>;
});
