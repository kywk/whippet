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

const EXAMPLE = '幫我確認氣泡飲加入購物車後，數量和合計有沒有一起變。';
const STARTERS = [
  '登入後檢查首頁是否顯示使用者名稱',
  '把商品加入購物車並完成結帳，最後確認出現訂單編號',
  '搜尋關鍵字，確認結果清單依相關度排序',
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
      throw new ApiError('部分完成明細與編輯週期不符。', 'INVALID_RESPONSE');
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
        if (!stopped && !isAbort(cause)) setLoadError(`對話更新暫時失敗，將自動重試。${errorMessage(cause)}`);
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
        setSyncError(`AI 任務已結束，但草稿或對話同步失敗。請重新整理對話後再繼續。${errorMessage(cause)}`);
      },
    ).finally(() => { if (!controller.signal.aborted) setSynchronizing(false); });
    return () => controller.abort();
  }, [api, testId, editingSessionId, visible, completedKey, refreshRevision, fetchConversation, onSynchronized, onRefreshRuns, onRefreshSession]);

  const loading = !conversation && !loadError;
  const similarTest = conversation?.similarTest;
  const chatBlocked = submitting || receiptPending(progress) || loading || refreshing || composerGuarded || authorActive || draftDirty || draftBusy || !conversation || Boolean(loadError || syncError);
  const planHeld = planMode && (planRunning || (sideOpen && !similarTest));
  const blocked = chatBlocked || planHeld;
  const reason = planHeld ? (sideOpen ? '請收合面板，核對最新計畫後再送出。' : '請先核對計畫進度，目前可輸入下一則需求。') : authorActive ? 'AI 正在處理這一輪。可以先輸入下一則，完成後再送出；離開此頁也不會中斷。'
    : draftDirty ? '有未儲存的腳本修改，請先到「腳本」儲存，再送出訊息。'
      : draftBusy ? '正在處理草稿操作、同步或版本衝突，完成後即可送出。'
        : loadError || syncError ? '對話尚未同步，請先重新整理。'
          : similarTest ? '請先選擇調整既有腳本或繼續新增。' : undefined;

  function trackSentRun(run: Run, revision: number) {
    abortLatest();
    onRun(run);
    setSentRunId(run.id);
    onConversationChanged();
    setNote(planMode ? undefined : run.authorEngine === 'external'
      ? `訊息已送出，使用已儲存的草稿版本 ${revision}。等待外部助手接單；候選${testKind === 'module' ? '共用步驟' : '腳本'}仍需獨立正式驗證與人工確認發佈。`
      : `訊息已送出，使用已儲存的草稿版本 ${revision}。`);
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
      if (result.conversationId !== conversation?.id) throw new ApiError('回應的測試對話不符。', 'SESSION_CONFLICT');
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
      setSubmitError(`${errorMessage(cause)} ${conflict ? '請確認目前已儲存的草稿版本，或等待既有 AI 任務結束；輸入內容已保留。' : '若請求結果不明，請先重新整理對話與執行紀錄，確認是否已保存或排隊，再決定是否重送；輸入內容已保留。'}`);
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
        if (result.test.id !== similarTest.testId) throw new ApiError('開啟的測試與選擇的案例不符。', 'INVALID_RESPONSE');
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
        throw new ApiError('繼續回應的測試、週期或對話不符，請重新載入確認。', 'INVALID_RESPONSE');
      }
      setContinuedSources((current) => [...current, partialRun.id]);
      abortLatest();
      onRun(result.run); setSentRunId(result.run.id); onConversationChanged();
      setNote('已收到繼續製作的要求，尚未完成驗證或發佈。');
      setRefreshRevision((value) => value + 1);
    } catch (cause) {
      if (controller.signal.aborted) return;
      // Lock all uncertain outcomes until an explicit read/confirmation. No POST retries.
      setContinueConflict(partialRun.id); setContinueChecked(undefined);
      setSubmitError(cause instanceof ApiError && cause.code === 'continuation_budget_exhausted'
        ? '已達續接上限或剩餘額度不足；候選已保留。請重新規劃剩餘工作，不會自動重送或補額。'
        : cause instanceof ApiError && cause.status === 409
        ? '繼續條件已變更或執行資源尚未回收。請重新載入並確認草稿；不會自動改用新版本重送。'
        : `${errorMessage(cause)} 繼續尚未確認成功；端點可能未就緒或結果不明，請重新載入對話與草稿確認。`);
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
        setSubmitError('已重新讀取草稿；請檢視內容後明確確認。送出時會再次核對執行資源與對話背景。');
      } else {
        setSubmitError(`目前草稿版本 ${nextDraft.revision} 與來源預期版本 ${expectedRevision ?? '未知'} 不符；不能以新版自動繼續，請重新討論需求。`);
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
        <button type="button" className="button danger-outline" disabled={blocked || replacementBusy} onClick={() => onReplaceDraft(lastMessage.id, draft.revision)}>放棄草稿並新增測試</button>
        <button type="button" className="button secondary" disabled={submitting || replacementBusy} onClick={() => {
          setDismissedRecommendationId(lastMessage.id);
          document.getElementById('author-message')?.focus();
        }}>繼續調整</button>
      </div>
    ) : null;
  const lastTurnChangedDraft = lastAssistantMessage
    ? (lastAssistantMessage.hasProposedScript || lastAssistantMessage.appliedRevision !== undefined)
    : undefined;
  const lastTurnTouchedPipeline = Boolean(lastTurnChangedDraft || lastAssistantMessage?.validationRunId);
  const trail = useMemo(
    () => trailFromRuns(runs, { id: editingSessionId, draftRevision: draft.revision, latestTurnChangedDraft: lastTurnChangedDraft }),
    [runs, editingSessionId, draft.revision, lastTurnChangedDraft],
  );
  // 僅在任務失敗、本輪有腳本/驗證進展、或尚未有對話但已有執行紀錄時顯示四站進度卡；AI 執行中已由對話氣泡即時顯示步驟，純對話與環境問題回報保持自然對話呈現。
  const showTrail = !planMode && !partialRun && ((trail.running && !pendingTurn) || (!authorActive && (trail.failed || lastTurnTouchedPipeline)) || (messages.length === 0 && runs.length > 0 && !pendingTurn));
  const failedStage = trail.failed ? trail.stages[trail.step - 1] : undefined;
  const failedRun = runById(failedStage?.runId);
  const canRepairValidation = failedStage?.key === 'validate' && failedRun?.status === 'failed';
  const activeRun = runs.find(isActiveRun);
  const watchRun = runs.find((run) => run.kind === 'validation' && canWatchRun(run))
    ?? (aiExploration?.available && trackedRun && canWatchRun(trackedRun) ? trackedRun : undefined);
  const watchAction = watchRun ? <button className="button secondary compact" onClick={() => onWatch(watchRun)}>開始監看</button> : null;
  const scrollWatch = `${lastMessage?.sequence ?? ''}:${similarTest?.id ?? ''}:${pendingTurn}:${trackedRun?.progressEvents?.length ?? 0}:${trail.step}:${trail.running}:${failedRun?.id ?? ''}:${loading}`;
  const repairPrompt = planMode
    ? '請根據目前 Plan 與失敗原因提出修訂建議。'
    : '請根據最新驗證失敗原因排查問題，提出修正候選並要求獨立正式驗證。';

  const trailFooter = <>
    <span className="foot-note">{trail.running ? '可以離開，任務在背景繼續；完成後左欄會亮燈。' : trail.awaitingPublish ? '摘要已完成，請檢視發佈資格。' : null}</span>
    <span className="foot-actions">
      {activeRun ? <CancelRunButton api={api} run={activeRun} onUpdated={onRun} /> : null}
      {canRepairValidation && !trail.running ? <button className="button primary compact" disabled={blocked} onClick={() => { void send(repairPrompt); }}>請 AI 排查並修正</button> : null}
      {trail.running ? <>{watchAction}<button className="button quiet compact" onClick={() => onShowTab('runs')}>查看執行紀錄</button></>
        : trail.awaitingPublish ? <button className="button primary compact" onClick={() => onShowTab('publish')}>前往確認發佈</button>
          : <button className="button secondary compact" onClick={() => onShowTab('publish')}>{failedStage?.key === 'summary' ? '前往重試摘要' : '前往驗證與發佈'}</button>}
    </span>
  </>;

  const refreshConversation = useCallback(() => {
    setRefreshRevision((value) => value + 1);
    onRefreshRuns();
  }, [onRefreshRuns]);

  const conversationId = conversation?.id;
  const reportApi = testKind === 'test' && draft.validationStatus === 'succeeded' && draft.validationRunId && !draftDirty ? api.draftCustomReport : undefined;
  const loadScript = useCallback((messageId: string, signal: AbortSignal) => {
    if (!conversationId) throw new ApiError('對話尚未載入。', 'INVALID_RESPONSE');
    return api.getConversationScript(testId, editingSessionId, conversationId, messageId, signal);
  }, [api, testId, editingSessionId, conversationId]);

  return <div className={planMode ? 'chat qa-chat' : 'chat'}>
    <div className="chat-bar">
      <span className="ds-status" data-tone={aiExploration?.available === true ? 'success' : undefined} title={capabilityReason(aiExploration)}>AI 探索：{aiExploration ? aiExploration.available ? '可用' : '尚未就緒' : '未知'}</span>
      <span className="chat-bar-spacer" />
      {!planMode ? <button className="button quiet compact" disabled={draftBusy || submitting || synchronizing} onClick={onOpenManual}><ScriptIcon />工程師手動修改</button> : null}
      <button className="rail-icon-button light small" aria-label="重新整理對話" title="重新整理對話" disabled={refreshing || composerGuarded} onClick={refreshConversation}><RefreshIcon /></button>
      {onToggleSide ? <button className={`button ${sideOpen ? 'quiet' : 'secondary'} compact side-toggle${!sideOpen ? ' is-closed' : ''}`} disabled={planBusy} aria-expanded={Boolean(sideOpen)} title={sideOpen ? '收合右側面板' : '展開右側面板'} onClick={onToggleSide}><PanelIcon />{sideOpen ? '收合面板' : '進階資訊'}{publishReady ? <span className="tab-dot ok" aria-hidden="true" /> : null}</button> : null}
    </div>
    <div className={planMode ? 'qa-body' : 'qa-body-default'}>
    <ChatScroll watch={scrollWatch} label="對話訊息">
      {loading ? <Loading text="正在載入對話…" /> : null}
      {loadError ? <Notice message={loadError} /> : null}
      {syncError ? <Notice message={syncError} /> : null}
      {conversation && messages.length === 0 && !pendingTurn && !similarTest ? <div className="chat-empty">
        <h2>要驗證什麼流程？</h2>
        <p>{planMode ? '說明測試對象、使用身分、操作與預期結果，送出後在這裡確認測試步驟。' : '描述步驟與預期結果，草稿完成後可檢視驗證報告並發佈。'}</p>
        {aiExploration?.available !== true ? <p className="inline-hint">AI 探索尚未確認可用，仍可送出離線訪談與改稿需求；不代表已造訪網站。</p> : null}
        {planMode ? <p>{EXAMPLE}</p> : <ul className="starters" aria-label="可用的開場">{STARTERS.map((text) => <li key={text}><button className="starter" onClick={() => setContent(text)}>{text}</button></li>)}</ul>}
      </div> : null}
      {conversation?.before ? <div className="action-row">
        <button className="button secondary compact" disabled={loadingOlder} onClick={() => { void loadOlder(); }}>{loadingOlder ? '正在載入較早訊息…' : '載入較早訊息'}</button>
        {olderError ? <Notice message={olderError} /> : null}
      </div> : null}
      <ol className="turns" aria-label="已儲存的對話訊息">
        {messages.map((message, index) => message.role === 'user'
          ? <UserTurn key={message.id} message={message} />
          : <ConversationMessage key={message.id} avatar={avatar} message={message} latest={index === lastAssistantIndex} loadScript={loadScript}
            run={runById(message.runId)} validation={runById(message.validationRunId)} apiBase={apiBase} onRefreshRuns={refreshConversation} onUseCandidate={onUseCandidate} onRequestRepair={index === lastAssistantIndex ? () => { void send(repairPrompt); } : undefined}
            candidateDisabled={blocked || planMode || message !== lastMessage || message.baseRevision !== draft.revision} actions={message === lastMessage ? recommendationActions : null} />)}
        {similarTest ? <UserTurn message={{ id: similarTest.id, role: 'user', content: similarTest.content, createdAt: similarTest.createdAt }} /> : null}
        {similarTest ? <AssistantTurn avatar={avatar}>
          <section className="artifact" aria-label="相似測試確認">
            <div className="artifact-body">
              <p role="status">找到目的相近的測試「{similarTest.name}」。要調整既有腳本，還是繼續新增？</p>
              <div className="action-row">
                <button type="button" className="button primary" disabled={blocked} onClick={() => { void decideSimilarity('edit'); }}>調整既有腳本</button>
                <button type="button" className="button secondary" disabled={blocked} onClick={() => { void decideSimilarity('continue'); }}>繼續新增</button>
              </div>
            </div>
          </section>
        </AssistantTurn> : null}
        {pendingTurn ? <AssistantTurn avatar={avatar} pending>
          <AuthorLiveStatus run={trackedRun ?? activeRun} mode="edit" />
          <div className="pending-actions">
            {activeRun ? <CancelRunButton api={api} run={activeRun} onUpdated={onRun} /> : null}
            {watchAction}
            <button className="button quiet compact" onClick={() => onShowTab('runs')}>查看執行紀錄</button>
          </div>
        </AssistantTurn> : null}
      </ol>
      <ReceiptHistory progress={progress} />
      {partialId && partialDetail.loading ? <Loading text="正在載入部分完成明細…" /> : null}
      {partialId && partialDetail.error ? <Notice message={partialDetail.error} retry={partialDetail.retry} retryLabel="重新載入部分完成明細" /> : null}
      {partialRun ? <section className="artifact partial-card" aria-label="部分完成與繼續">
        <h3>部分完成 · {partialRun.authorPartial!.reason === 'checkpoint_saved' ? '已保存候選' : '預算耗盡'}</h3>
        <details className="advanced-info"><summary>進階資訊</summary>任務編號 {partialRun.id}</details>
        <p>預期草稿版本 {expectedRevision ?? '未知'}</p>
        <p className="summary-content">下一步：{partialRun.authorPartial!.nextStep}</p>
        <p>{partialRun.authorPartial!.checkpoint?.moduleHash ? '共用步驟及相關設定已通過自我試跑並保存；仍須完成剩餘工作與正式驗證。' : partialRun.authorPartial!.checkpoint ? '保留最後自我試跑通過的候選結果；不等於正式驗證通過。' : '沒有自我試跑通過的紀錄；此輪不套用新腳本。'}</p>
        <p className="inline-hint">繼續前仍會核對草稿、背景與執行資源回收狀態。此結果不可直接發佈。</p>
        {!partialMatches ? <p className="blocked-hint">原任務與目前草稿／週期不符，或缺少來源版本，無法繼續。</p> : null}
        {partialMatches ? <button className="button primary" disabled={!canContinue} onClick={() => { void continuePartial(); }}>{submitting ? '處理中…' : '繼續'}</button> : null}
        {continueConflict === partialRun.id ? <div className="action-row">
          <button className="button secondary" disabled={submitting || draftDirty || draftBusy} onClick={() => { void reloadPartial(); }}>重新載入草稿與對話</button>
          {continueChecked === partialRun.id && partialMatches ? <button className="button secondary" disabled={blocked} onClick={() => { setContinueConflict(undefined); setContinueChecked(undefined); setSubmitError(undefined); }}>已檢視草稿，允許再次嘗試</button> : null}
        </div> : null}
      </section> : null}
      {showTrail && !partialId ? <div className="trail-slot">
        <TrailCard trail={trail} title="目前進度" footer={failedStage?.key === 'author' && !trail.running && !activeRun ? undefined : trailFooter} />
        {failedRun ? <RunProblem run={failedRun} /> : null}
        {synchronizing ? <p className="inline-hint" role="status">正在同步對話、草稿與驗證紀錄…</p> : null}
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
      {submitError ? <><Notice message={submitError} /><a href="#author-message">返回測試需求</a></> : null}
      <Composer extraActions={planMode && !messages.length && !similarTest && !content && !submitting ?
        <button className="button quiet compact" type="button" onClick={() => {
          setContent(EXAMPLE);
          document.getElementById('author-message')?.focus();
        }}>使用範例</button> : null} id="author-message" label="測試需求或修改訊息" value={content} onChange={setContent} onSubmit={() => { void send(); }} placeholder={messages.length ? '補充操作步驟、預期結果，或說明想調整的內容…' : '描述測試流程與預期結果…'} sending={submitting} canSend={!blocked && !similarTest} reason={reason ?? (note && !content ? note : undefined)} helper={planMode ? `草稿版本 ${draft.revision} · Enter 送出 · Shift+Enter 換行` : `Playwright 驗測對話 · 使用已儲存的草稿版本 ${draft.revision} · Enter 送出`} />
      {publishReady ? <p className="dock-hint">驗證與摘要已就緒；繼續送出訊息若修改草稿，將使目前的驗證與摘要失效。</p> : null}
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
  const title = `腳本變更 · ${message.baseRevision != null ? `草稿版本 ${message.baseRevision} → ` : ''}${isCandidate ? '候選（未套用）' : `草稿版本 ${message.appliedRevision}`}`;
  return <section className="artifact script-change" aria-label={title}>
    <header className="artifact-head"><strong>{title}</strong>
      <span className="ds-status" data-tone={isCandidate ? 'warning' : 'success'}>{isCandidate ? '尚未套用' : '已套用至草稿'}</span></header>
    <details onToggle={(event) => { if (event.currentTarget.open) setRequested(true); }}>
      <summary className="artifact-note">查看腳本差異</summary>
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
  if (detail.loading) return <Loading text="正在載入腳本差異…" />;
  if (detail.error) return <Notice message={detail.error} retry={detail.retry} retryLabel="重新載入腳本差異" />;
  return <>
    {stat ? <div className="artifact-head artifact-meta"><span className="add">+{stat.added}</span><span className="del">−{stat.removed}</span></div> : null}
    {items ? (stat && stat.added + stat.removed === 0 ? <p className="artifact-note">腳本沒有變更。</p> : <pre className="diff" tabIndex={0}>{items.map((item, index) => item.kind === 'skip'
      ? <button key={index} className="diff-skip" onClick={() => setExpanded(true)}>展開未變更的 {item.count} 行</button>
      : <span key={index} className={`diff-line ${item.kind}`}><i>{item.after ?? item.before}</i><b aria-hidden="true">{item.kind === 'add' ? '+' : item.kind === 'del' ? '−' : ' '}</b>{item.text || ' '}{'\n'}</span>)}</pre>)
      : <div className="code-comparison">
        <section><h4>變更前</h4>{before === undefined ? <p className="muted">此訊息沒有可讀取的原始腳本快照。</p> : <pre>{before || '（空腳本）'}</pre>}</section>
        <section><h4>{isCandidate ? '候選腳本 · 未套用' : '變更後'}</h4>{after === undefined ? <p className="muted">此訊息沒有可讀取的腳本結果。</p> : <pre>{after || '（空腳本）'}</pre>}</section>
      </div>}
    {expanded && lines ? <footer className="artifact-foot"><button className="button quiet compact" onClick={() => setExpanded(false)}>只看變更處</button></footer> : null}
    {isCandidate ? <footer className="artifact-foot"><span className="foot-note">候選不會覆蓋目前草稿；只帶入本機編輯器，需儲存並重新驗證。{run?.status !== 'succeeded' ? '失敗或取消的任務不能套用。' : ''}</span>
      <span className="foot-actions"><button className="button secondary compact" disabled={after === undefined || candidateDisabled || run?.status !== 'succeeded'} onClick={() => { if (after !== undefined && onUseCandidate(after)) setAppliedToEditor(true); }}>將候選帶入編輯器</button></span>
      {appliedToEditor ? <p className="action-message" role="status">已帶入編輯器，尚未儲存或發佈。</p> : null}</footer> : null}
  </>;
}

const ConversationMessage = memo(function ConversationMessage({ avatar, message, latest, loadScript, run, validation, apiBase, onRefreshRuns, onUseCandidate, onRequestRepair, candidateDisabled, actions }: {
  avatar: AssistantAvatar;
  message: ConversationPageMessage; latest: boolean; loadScript: LoadScript; run?: Run; validation?: Run; apiBase: string;
  onRefreshRuns: () => void; onUseCandidate: (script: string) => boolean; onRequestRepair?: () => void; candidateDisabled: boolean;
  actions: ReactNode;
}) {
  const hasScript = message.hasProposedScript || message.appliedRevision !== undefined;
  const validationFailed = validation?.status === 'failed';
  return <AssistantTurn avatar={avatar} time={message.createdAt}>
    {message.content ? <p className="message-content">{message.content}</p> : null}
    {actions}
    {hasScript ? <ScriptChange message={message} loadScript={loadScript} candidateDisabled={candidateDisabled} run={run} onUseCandidate={onUseCandidate} /> : null}
    {message.validationRunId ? <section className="artifact validation" aria-label="續接驗證">
      <header className="artifact-head"><strong>續接驗證</strong>{validation ? <RunStatusBadge run={validation} /> : null}</header>
      <div className="artifact-body">{validation ? <><ReportLink reportUrl={validation.reportUrl} apiBase={apiBase} label="查看續接驗證報告" /><RunProblem run={validation} />{validation.error ? <details className="error-details"><summary>查看技術細節</summary><pre className="run-error">{diagnostic(validation.error)}</pre></details> : null}</> : <button className="button quiet compact" onClick={onRefreshRuns}>重新整理驗證紀錄</button>}</div>
      {validationFailed && latest ? <footer className="artifact-foot">
        <span className="foot-note">驗證未通過，可請 AI 依據錯誤訊息試跑排查或回報環境問題。</span>
        <span className="foot-actions"><button className="button secondary compact" disabled={candidateDisabled} onClick={onRequestRepair}>請 AI 排查並修正</button></span>
      </footer> : null}
    </section> : null}
    {latest ? <span className="sr-only">最新一則 AI 回覆</span> : null}
  </AssistantTurn>;
});
