import { t } from './i18n';
import { RunApprovals } from './ExternalApproval';
import { trackProgress } from './api/progress';
import { EditorContext } from './ConversationState';
import { lazy, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { ApiError, errorMessage } from './api';
import { ArchiveTestDialog } from './ArchiveTestDialog';
import { capabilityReason, executionCapabilityForScript } from './capabilities';
import { Loading, Notice, SurfaceBoundary } from './components';
import { ConfirmScriptEditDialog } from './ConfirmScriptEditDialog';
import { LiveView } from './LiveView';
import { RunHistory } from './RunHistory';
import { DiscardSessionDialog } from './DiscardSessionDialog';
import { BellIcon, ReportIcon, ScriptIcon } from './icons';
import { moveTab } from './tabKeys';
import { ManualRunControls } from './TestActions';
import { TestOverview } from './TestOverview';
import { VersionHistory } from './VersionHistory';
import { useResource } from './hooks';
import { usePublishedVersion, useRunHistory, useVersionHistory } from './useTestHistory';
import type { ActiveEditingSession, Draft, EditingSession, Run, Test, TestMetadataPatch, Version, WhippetApi, WorkspaceCapabilities, WorkspaceRunActivity } from './types';

export const loadDraftEditor = () => import('./DraftEditor');
const DraftEditor = lazy(() => loadDraftEditor().then(({ DraftEditor }) => ({ default: DraftEditor })));

interface Props {
  testId: string;
  api: WhippetApi;
  apiBase: string;
  initialEditing: boolean;
  resumeSessionId?: string;
  editHandoff?: { sessionId: string; content: string };
  preferredMode?: 'general' | 'editing';
  onModeChange?: (mode: 'general' | 'editing') => void;
  onConversationVisibilityChange?: (visible: boolean) => void;
  unreadAuthor?: string;
  activityRuns?: WorkspaceRunActivity[];
  tags: string[];
  workspaceTags: string[];
  capabilities: WorkspaceCapabilities | undefined;

  settingsRefresh: number;
  onDirtyChange: (dirty: boolean) => void;
  confirmReload: () => boolean;
  onTestUpdated: (test: Test) => void;
  onTestRemoved: (testId: string) => void;
  onArchived: (test: Test) => void;
  onTestCreated: (test: Test) => void;
  onEditSimilarTest: (test: Test, content: string) => void;
}

export function TestWorkspace({ testId, api, apiBase, initialEditing, resumeSessionId, editHandoff, preferredMode, onModeChange, onConversationVisibilityChange, unreadAuthor, activityRuns, tags, workspaceTags, capabilities, settingsRefresh, onDirtyChange, confirmReload, onTestUpdated, onTestRemoved, onArchived, onTestCreated, onEditSimilarTest }: Props) {
  const loadTest = useCallback((signal: AbortSignal) => api.getTest(testId, signal), [api, testId]);
  const test = useResource(loadTest);
  const loadedTest = useRef(test.data);
  if (test.data) loadedTest.current = test.data;
  const publishedId = loadedTest.current?.publishedVersionId;
  const release = usePublishedVersion(api, testId, publishedId);
  const versions = useVersionHistory(api, testId);
  const refreshVersions = useCallback(() => { versions.refresh(); release.retry(); }, [versions.refresh, release.retry]);
  const [mode, setMode] = useState<'general' | 'editing'>(initialEditing ? 'editing' : 'general');
  const [editorMounted, setEditorMounted] = useState(initialEditing);
  const [editorGuarded, setEditorGuarded] = useState(false);
  const [knownDraft, setKnownDraft] = useState<Draft>();
  const [session, setSession] = useState<EditingSession>();
  const tracking = session?.status === 'discarding' || (mode === 'editing' && session?.status === 'active');
  const history = useRunHistory(api, testId, session?.id, false, tracking ? session?.workflowSequence : undefined);
  const sessionRef = useRef(session); sessionRef.current = session;
  const [sessionBusy, setSessionBusy] = useState(false);
  const [sessionRefreshing, setSessionRefreshing] = useState(false);
  const [sessionError, setSessionError] = useState<string>();
  const [discardTarget, setDiscardTarget] = useState<{ session: EditingSession; replyId?: string }>();
  const [discardError, setDiscardError] = useState<string>();
  const [confirmingEdit, setConfirmingEdit] = useState(false);
  const [archiveTarget, setArchiveTarget] = useState<Test>();
  const sessionLock = useRef(false);
  const sessionGuard = useRef(false);
  sessionGuard.current = sessionBusy || session?.status === 'discarding';
  const sessionControllers = useRef(new Set<AbortController>());
  const sessionSequence = useRef(0);
  const initialStart = useRef(false);
  const [submitting, setSubmitting] = useState(false);
  const [submitError, setSubmitError] = useState<{ versionId: string; message: string }>();
  const [liveSelection, setLiveSelection] = useState<Run>();
  const [liveRequest, setLiveRequest] = useState(0);
  const userChoseMode = useRef<'general' | 'editing' | undefined>(preferredMode);
  const submitLock = useRef(false);
  const submitController = useRef<AbortController | null>(null);
  const conversationVisible = mode === 'editing' && session?.status === 'active';
  useEffect(() => {
    onConversationVisibilityChange?.(conversationVisible);
    return () => { if (conversationVisible) onConversationVisibilityChange?.(false); };
  }, [conversationVisible, onConversationVisibilityChange]);
  useEffect(() => () => submitController.current?.abort(), []);
  useEffect(() => () => { for (const controller of sessionControllers.current) controller.abort(); }, []);
  useEffect(() => { if (test.data) onTestUpdated(test.data); }, [test.data, onTestUpdated]);
  const handleEditorGuard = useCallback((guarded: boolean) => { setEditorGuarded(guarded); onDirtyChange(guarded || sessionGuard.current); }, [onDirtyChange]);
  useEffect(() => {
    onDirtyChange(editorGuarded || sessionBusy || session?.status === 'discarding');
    function beforeUnload(event: BeforeUnloadEvent) { event.preventDefault(); event.returnValue = ''; }
    if (sessionBusy || session?.status === 'discarding') window.addEventListener('beforeunload', beforeUnload);
    return () => window.removeEventListener('beforeunload', beforeUnload);
  }, [editorGuarded, sessionBusy, session?.status, onDirtyChange]);
  useEffect(() => () => onDirtyChange(false), [onDirtyChange]);
  const sessionId = session?.id;
  const isEditingRun = useCallback((run: Run) => run.editingSessionId === sessionId && (run.kind === 'author' || run.kind === 'validation'), [sessionId]);
  const editingRuns = useMemo(() => {
    if (!sessionId) return [];
    // Run 狀態由批次摘要更新。工作區活動已有 AI 工具進度，可供對話直接使用。
    const progress = new Map(activityRuns?.filter((run) => run.editingSessionId === sessionId && run.progressEvents).map((run) => [run.id, run.progressEvents]));
    return history.allRuns.filter(isEditingRun).map((run) => {
      const events = progress.get(run.id);
      return events ? { ...run, progressEvents: events } : run;
    });
  }, [sessionId, activityRuns, history.allRuns, isEditingRun]);
  const deletesUnpublishedTest = (loadedTest.current?.kind ?? 'test') === 'test' && loadedTest.current?.publishedVersionId === null;
  const publishedVersion = release.data;
  const formalCapability = executionCapabilityForScript(capabilities, publishedVersion?.scriptOrigin);
  const executionAvailable = formalCapability?.available === true;
  const liveRun = liveSelection ? history.allRuns.find((run) => run.id === liveSelection.id) ?? liveSelection : undefined;
  const pointer = test.data?.activeEditingSession;
  let activeInfo: ActiveEditingSession | null | undefined = pointer;
  if (session && ['active', 'discarding'].includes(session.status) && session.draft) activeInfo = { id: session.id, status: session.status as ActiveEditingSession['status'], draftRevision: session.draft.revision, updatedAt: session.draft.updatedAt };
  else if (session && ['discarded', 'published'].includes(session.status) && pointer?.id === session.id) activeInfo = null;

  const reading = useRef<{ id: string; controller: AbortController; promise: Promise<EditingSession | undefined> } | undefined>(undefined);
  const deniedSession = useRef<string | undefined>(undefined);
  const denySession = useCallback((id: string, cause: unknown) => {
    deniedSession.current = id;
    ++sessionSequence.current;
    reading.current?.controller.abort();
    setSessionRefreshing(false);
    setSession(undefined);
    setKnownDraft(undefined);
    setDiscardTarget(undefined);
    setLiveSelection(undefined);
    setSessionError(errorMessage(cause));
  }, []);
  const readSession = useCallback((sessionId: string, replace = false, signal?: AbortSignal) => {
    const pending = reading.current;
    if (pending?.id === sessionId && !pending.controller.signal.aborted) return pending.promise;
    pending?.controller.abort();
    const controller = new AbortController();
    sessionControllers.current.add(controller);
    const abort = () => controller.abort();
    signal?.addEventListener('abort', abort);
    const sequence = ++sessionSequence.current;
    setSessionRefreshing(true);
    const promise = api.getEditingSession(testId, sessionId, controller.signal).then(next => {
      if (controller.signal.aborted || sequence !== sessionSequence.current) return undefined;
      if (next.testId !== testId || next.id !== sessionId ||
          (sessionRef.current?.id === sessionId && sessionRef.current.workspaceId !== next.workspaceId)) {
        throw new ApiError(t('test.theTestOrEditingStatusDoes'), 'SESSION_CONFLICT');
      }
      const previous = sessionRef.current;
      if (previous?.id === sessionId && previous.workflowSequence !== undefined &&
          (next.workflowSequence ?? -1) < previous.workflowSequence) return previous;
      deniedSession.current = undefined;
      setSession(current => !replace && current && current.id !== sessionId ? current : next);
      setSessionError(undefined);
      return next;
    }).catch(cause => {
      if (controller.signal.aborted || sequence !== sessionSequence.current) return undefined;
      if (cause instanceof ApiError && [401, 403, 404].includes(cause.status)) denySession(sessionId, cause);
      throw cause;
    }).finally(() => {
      signal?.removeEventListener('abort', abort);
      sessionControllers.current.delete(controller);
      if (reading.current?.controller === controller) reading.current = undefined;
      if (sequence === sessionSequence.current) setSessionRefreshing(false);
    });
    reading.current = { id: sessionId, controller, promise };
    return promise;
  }, [api, testId, denySession]);
  const refreshSession = useCallback(async () => {
    const current = sessionRef.current;
    return current ? readSession(current.id) : undefined;
  }, [readSession]);

  const openEditor = useCallback(async () => {
    if (sessionLock.current) return;
    sessionLock.current = true; setSessionBusy(true); setSessionError(undefined);
    const controller = new AbortController(); sessionControllers.current.add(controller);
    try {
      const next = await api.startEditingSession(testId, controller.signal);
      if (controller.signal.aborted) return;
      ++sessionSequence.current; setSessionRefreshing(false);
      setSession(next); setEditorMounted(true); setMode('editing'); setLiveSelection(undefined);
      test.retry();
    } catch (cause) { if (!controller.signal.aborted) { setSessionError(t('test.theDraftStatusIsNotConfirmed', { errorMessage: errorMessage(cause) })); test.retry(); } }
    finally { sessionControllers.current.delete(controller); sessionLock.current = false; if (!controller.signal.aborted) setSessionBusy(false); }
  }, [api, testId, test.retry]);
  useEffect(() => {
    const confirmedHandoff = pointer?.status === 'active' && (pointer.id === editHandoff?.sessionId || pointer.id === resumeSessionId);
    if (initialStart.current || !test.data || (!confirmedHandoff && (!initialEditing || test.data.publishedVersionId))) return;
    const timer = setTimeout(() => {
      initialStart.current = true;
      onModeChange?.('editing');
      if (pointer?.id) {
        setEditorMounted(true);
        setMode('editing');
        void readSession(pointer.id, true).catch((cause: unknown) => setSessionError(errorMessage(cause)));
      } else {
        void openEditor();
      }
    }, 0);
    return () => clearTimeout(timer);
  }, [initialEditing, resumeSessionId, editHandoff, test.data, pointer?.id, pointer?.status, readSession, openEditor, onModeChange]);

  // 未發佈的測試可自動接續草稿。已發佈的測試由使用者確認後進入編輯。
  useEffect(() => {
    if (!pointer || deniedSession.current === pointer.id || session?.id === pointer.id) return;
    if (pointer.status === 'discarding') {
      void readSession(pointer.id, true).catch((cause: unknown) => setSessionError(errorMessage(cause)));
      return;
    }
    if (pointer.status === 'active' && !publishedId && userChoseMode.current !== 'general') {
      initialStart.current = true;
      setEditorMounted(true);
      setMode('editing');
      onModeChange?.('editing');
      void readSession(pointer.id, true).catch((cause: unknown) => setSessionError(errorMessage(cause)));
    }
  }, [pointer?.id, pointer?.status, publishedId, session?.id, readSession, onModeChange]);
  useEffect(() => {
    if (!session || (session.status !== 'active' && session.status !== 'discarding')) return;
    const controller = new AbortController();
    const ids = [session.draft?.validationRunId, session.summary?.runId, ...session.pendingRunIds].filter((id): id is string => Boolean(id));
    void history.loadRelated(ids, controller.signal).catch((cause: unknown) => {
      if (!controller.signal.aborted) setSessionError(t('test.couldNotLoadTheDraftsRuns', { errorMessage: errorMessage(cause) }));
    });
    return () => controller.abort();
  }, [session, history.loadRelated]);
  const watchedSession = useRef<string | undefined>(undefined);
  useEffect(() => {
    if (!tracking || !sessionId || !api.editingEvent) return;
    const controller = new AbortController();
    // Re-entering the editor must catch up even if no new notification arrives.
    let snapshot = sessionRef.current;
    let resume = watchedSession.current === sessionId;
    watchedSession.current = sessionId;
    void trackProgress({
      signal: controller.signal,
      cursor: () => resume ? undefined : snapshot?.workflowSequence,
      done: () => !snapshot || !['active', 'discarding'].includes(snapshot.status),
      events: (after, signal) => api.editingEvent!(testId, sessionId, after, signal),
      async read(signal) {
        const next = await readSession(sessionId, false, signal);
        if (signal.aborted) return;
        resume = false;
        snapshot = next?.workflowSequence == null ? undefined : next;
      },
    }).catch(cause => {
      if (controller.signal.aborted) return;
      if (cause instanceof ApiError && [401, 403, 404].includes(cause.status)) denySession(sessionId, cause);
      else setSessionError(errorMessage(cause));
    });
    return () => controller.abort();
  }, [api, testId, sessionId, tracking, readSession, denySession]);

  const activity = editingRuns.map((run) => `${run.id}:${run.status}`).join(',');
  useEffect(() => {
    if (!session || (tracking && api.editingEvent && session.workflowSequence != null) || (!activity && session.status !== 'discarding') || !['active', 'discarding'].includes(session.status)) return;
    let stopped = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const sessionId = session.id;
    async function sync() {
      try {
        const next = await readSession(sessionId);
        if (!stopped && next?.status === 'discarding') timer = setTimeout(sync, 2_000);
      } catch (cause) { if (!stopped) { setSessionError(t('test.couldNotSyncTheEditingStatus', { errorMessage: errorMessage(cause) })); if (session?.status === 'discarding') timer = setTimeout(sync, 2_000); } }
    }
    void sync();
    return () => { stopped = true; clearTimeout(timer); };
  }, [session?.id, session?.status, session?.workflowSequence, activity, readSession, tracking, api]);
  useEffect(() => {
    if (session && session.status !== 'active') setDiscardTarget((current) => current?.replyId ? current : undefined);
  }, [session?.status]);
  const replacingDraft = Boolean(discardTarget?.replyId);
  useEffect(() => {
    if (session?.status !== 'discarded' && session?.status !== 'published') return;
    if (session.testDeleted) {
      // Keep the confirmation available to replay a replacement whose response was lost.
      if (!replacingDraft) onTestRemoved(testId);
      return;
    }
    userChoseMode.current = 'general';
    onModeChange?.('general');
    setEditorMounted(false); setKnownDraft(undefined); setMode('general'); setLiveSelection(undefined); test.retry(); versions.refresh();
  }, [session?.id, session?.status, session?.testDeleted, replacingDraft, testId, onTestRemoved, test.retry, versions.refresh, onModeChange]);

  async function edit() {
    if (editorMounted && session && (session.status === 'active' || session.status === 'discarding')) {
      changeMode('editing');
      return;
    }
    userChoseMode.current = 'editing';
    onModeChange?.('editing');
    if (activeInfo?.status === 'discarding' || activeInfo?.status === 'active') {
      try { await readSession(activeInfo.id, true); setEditorMounted(true); setMode('editing'); setLiveSelection(undefined); }
      catch (cause) { setSessionError(errorMessage(cause)); }
    } else await openEditor();
  }

  function requestEdit() {
    if (!test.data || sessionBusy || (mode === 'editing' && session)) return;
    if (publishedId && activeInfo?.status !== 'discarding') {
      setConfirmingEdit(true);
      return;
    }
    void edit();
  }
  async function askDiscard(recommendation?: { id: string; revision: number }) {
    if (!activeInfo || sessionLock.current) return;
    sessionLock.current = true; setSessionBusy(true); setDiscardError(undefined);
    try {
      const next = await readSession(activeInfo.id, true);
      if (next?.status !== 'active') return;
      if (recommendation && next.draft?.revision !== recommendation.revision) {
        setSessionError(t('test.theDraftWasUpdatedRefreshThe'));
        return;
      }
      setDiscardTarget({ session: next, replyId: recommendation?.id });
    } catch (cause) { setSessionError(errorMessage(cause)); }
    finally { sessionLock.current = false; setSessionBusy(false); }
  }
  async function discard() {
    if (!discardTarget?.session.draft || sessionLock.current) return;
    const { session: target, replyId } = discardTarget;
    const revision = discardTarget.session.draft.revision;
    sessionLock.current = true; setSessionBusy(true); setDiscardError(undefined);
    const controller = new AbortController(); sessionControllers.current.add(controller);
    try {
      if (replyId) {
        const result = await api.replaceDraftWithNewTest(testId, target.id, revision, replyId, controller.signal);
        if (controller.signal.aborted) return;
        setDiscardTarget(undefined);
        onModeChange?.('general');
        if (result.sourceTest.deleted || deletesUnpublishedTest) onTestRemoved(testId);
        else onTestUpdated(result.sourceTest);
        onTestCreated(result.test);
        return;
      }
      const next = await api.discardEditingSession(testId, target.id, revision, controller.signal);
      if (controller.signal.aborted) return;
      ++sessionSequence.current; setSessionRefreshing(false);
      setSession(next); setDiscardTarget(undefined);
      if (next.status === 'discarding') { setMode('editing'); setEditorMounted(true); test.retry(); }
    } catch (cause) {
      if (controller.signal.aborted) return;
      if (replyId) {
        setDiscardError(cause instanceof ApiError && cause.status === 409
          ? t('test.theDraftOrConversationWasUpdated')
          : t('test.youCanRetryAndContinueWith', { errorMessage: errorMessage(cause) }));
      } else {
        setDiscardError(t('test.theDraftIsNotConsideredDeleted', { errorMessage: errorMessage(cause) }));
      }
      void refreshSession().catch(() => undefined);
    }
    finally { sessionControllers.current.delete(controller); sessionLock.current = false; if (!controller.signal.aborted) setSessionBusy(false); }
  }

  function changeMode(next: 'general' | 'editing') {
    userChoseMode.current = next;
    onModeChange?.(next);
    setLiveSelection(undefined);
    if (next === 'editing') setEditorMounted(true);
    setMode(next);
  }
  function startLive(run: Run) { setLiveSelection(run); setLiveRequest((value) => value + 1); }
  const liveView = liveRun ? <LiveView key={`${liveRun.id}:${liveRequest}`} run={liveRun} apiBase={apiBase} onClose={() => setLiveSelection(undefined)} revealInChat={mode === 'editing'} /> : null;

  async function runTest(version: Version, customReport?: boolean) {
    if (submitLock.current || version.testId !== testId || !executionCapabilityForScript(capabilities, version.scriptOrigin)?.available) return false;
    submitLock.current = true; setSubmitting(true); setSubmitError(undefined);
    const controller = new AbortController(); submitController.current = controller;
    try {
      const run = await api.createRun(testId, controller.signal, { versionId: version.id, customReport });
      if (controller.signal.aborted) return false;
      if (run.testId !== testId || (run.versionId !== undefined && run.versionId !== version.id)) {
        throw new ApiError(t('test.theRunResponseDoesNotMatch'), 'INVALID_RESPONSE');
      }
      history.addRun(run);
      return true;
    } catch (cause) {
      if (!controller.signal.aborted) setSubmitError({ versionId: version.id, message: t('test.ifYouAreNotSureOf', { errorMessage: errorMessage(cause) }) });
      return false;
    }
    finally { if (!controller.signal.aborted) setSubmitting(false); submitLock.current = false; }
  }

  function renderVersionRun(version: Version, onSubmitted: () => void) {
    const capability = executionCapabilityForScript(capabilities, version.scriptOrigin);
    return <>
      <ManualRunControls label={t('test.runThisVersion')} hasCustomReport={version.hasCustomReport} disabled={capability?.available !== true || test.data?.archived === true}
        busy={submitting} reasonId={capability?.available === true ? undefined : 'version-execution-reason'} onRun={async (option) => {
          const submitted = await runTest(version, option);
          if (submitted) onSubmitted();
          return submitted;
        }} />
      {capability?.available !== true ? <p id="version-execution-reason" className="blocked-hint">{capabilityReason(capability)}</p> : null}
      {submitError?.versionId === version.id ? <Notice message={submitError.message} retry={history.formal.refresh} retryLabel={t('test.refreshPublishedRuns')} /> : null}
    </>;
  }
  function published(version: Version) {
    test.updateData((current) => current ? { ...current, publishedVersionId: version.id } : current);
    setSession((current) => current ? { ...current, status: 'published', draft: null, publishedVersionId: version.id } : current);
    setEditorMounted(false); setKnownDraft(undefined); changeMode('general');
  }

  async function saveMetadata(patch: TestMetadataPatch, signal: AbortSignal) {
    try {
      const saved = await api.updateTestMetadata(testId, patch, signal);
      if (signal.aborted) return;
      onTestUpdated(saved);
      test.retry();
      if (patch.description !== undefined || patch.backgroundSummary !== undefined) refreshVersions();
    } catch (cause) {
      if (!signal.aborted && cause instanceof ApiError && cause.status === 409) {
        test.retry();
        refreshVersions();
      }
      throw cause;
    }
  }
  const runHistoryProps = (page: typeof history.formal) => ({
    api, apiBase, runs: page.runs, loading: page.loading, loadingMore: page.loadingMore, hasMore: page.hasMore, error: page.error, pollError: history.pollError,
    polling: history.polling, onRefresh: page.refresh, onRetry: page.retry, onLoadMore: page.loadMore, onRun: history.addRun, onWatch: startLive,
  });

  const statusChips = <>
    <span className="ds-status" data-tone={publishedId ? 'success' : undefined}>{publishedId ? t('common.published') : test.loading ? t('test.loading3') : !test.data ? t('test.statusNotConfirmed') : t('test.notPublished')}</span>
    {activeInfo ? <span className="ds-status" data-tone="warning">{activeInfo.status === 'discarding' ? (deletesUnpublishedTest ? t('test.deletingTest') : t('test.discardingDraft')) : t('test.currentDraftVersion', { value: knownDraft?.revision ?? activeInfo.draftRevision })}</span> : null}
    {mode === 'editing' ? tags.map((tag) => <span key={tag} className="tag-pill">#{tag}</span>) : null}
  </>;
  const tabBusy = sessionBusy && !session;

  return <div className="test-view">
    {test.loading ? <Loading text={t('test.loadingTestDetails')} /> : null}
    {test.error ? <Notice message={test.error} retry={test.retry} /> : null}
    {sessionError ? <Notice message={sessionError} retry={() => { test.retry(); void refreshSession().catch((cause: unknown) => setSessionError(errorMessage(cause))); }} retryLabel={t('test.reloadEditingStatus')} /> : null}
    <div className="test-head">
      <header className="ds-head">
        <div className="test-title">
          <h1 className="ds-title">{test.data?.name ?? t('test.testDetails')}</h1>
          <div className="test-chips">{statusChips}</div>
        </div>
        <div className="ds-actions test-actions">
          {mode === 'editing' && test.data?.kind === 'usecase' ? null : <ManualRunControls key={publishedId} label={test.data?.kind === 'usecase' ? t('test.runTest') : t('test.runPublishedVersion')} hasCustomReport={publishedVersion?.hasCustomReport}
            disabled={!test.data?.publishedVersionId || !publishedVersion || !executionAvailable} busy={submitting}
            reasonId={publishedVersion && !executionAvailable ? 'formal-execution-reason' : undefined}
            onRun={(option) => publishedVersion ? runTest(publishedVersion, option) : Promise.resolve(false)} />}
          {mode === 'general' && test.data && !test.data.archived ? <button type="button" className="button secondary test-archive-button" aria-haspopup="dialog" disabled={submitting || sessionBusy}
            onClick={() => setArchiveTarget(test.data)}>{t('test.archiveTest2')}</button> : null}
        </div>
      </header>
      <div className="ds-tabs" role="tablist" aria-label={t('test.view2')} onKeyDown={(event) => moveTab(event, false)}>
        <button type="button" id="test-tab-general" role="tab" className="ds-tab" aria-selected={mode === 'general'} aria-controls="test-panel-general" tabIndex={mode === 'general' ? 0 : -1} onClick={() => changeMode('general')}><ReportIcon />{t('test.overview')}</button>
        <button type="button" id="test-tab-editing" role="tab" aria-selected={mode === 'editing'} aria-controls={editorMounted ? 'test-panel-editing' : undefined} tabIndex={mode === 'editing' ? 0 : -1} aria-haspopup={publishedId && mode === 'general' && activeInfo?.status !== 'discarding' ? 'dialog' : undefined} className="ds-tab" disabled={sessionBusy || !test.data} onClick={requestEdit}>
          <ScriptIcon />{tabBusy ? t('common.working') : publishedId ? t('test.editTest') : t('test.editInConversation')}
          {mode === 'general' && unreadAuthor ? <span className="case-result-bell" role="img" aria-label={t('test.notViewedYet', { unreadAuthor })} title={unreadAuthor}><BellIcon /></span>
            : activeInfo && mode !== 'editing' ? <span className="tab-dot" role="img" aria-label={t('test.draftInProgress')} /> : null}
        </button>
      </div>
    </div>
    <div id="test-panel-general" className="test-mode general-mode overview" hidden={mode !== 'general'} role="tabpanel" aria-label={t('test.testOverview')} data-mode="general">
      <TestOverview test={test.data} version={publishedVersion} loading={test.loading || release.loading} versionError={release.error} executionCapability={formalCapability} onRefreshVersion={release.retry} tags={tags} workspaceTags={workspaceTags} onSaveMetadata={saveMetadata}
        runHistory={<>
          {mode === 'general' && test.data && !test.data.archived && test.data.kind !== 'module' && publishedVersion &&
            <RunApprovals key={publishedVersion.id} api={api} workspaceId={test.data.workspaceId} testId={testId}
              versionId={publishedVersion.id} disabled={!executionAvailable || submitting || sessionBusy} />}
          {submitError ? <Notice message={submitError.message} retry={history.formal.refresh} retryLabel={t('test.refreshPublishedRuns')} /> : null}
          <RunHistory {...runHistoryProps(history.formal)} group="formal" showReportChoice={loadedTest.current?.kind === 'test'} liveView={mode === 'general' ? liveView : null} />
        </>}
        versionHistory={<VersionHistory api={api} apiBase={apiBase} versions={versions.items} runs={history.allRuns} publishedVersionId={publishedId}
          loading={versions.loading} loadingMore={versions.loadingMore} hasMore={versions.hasMore} error={versions.error} onRefresh={refreshVersions} onRetry={versions.retry} onLoadMore={versions.loadMore}
          onEditDraft={requestEdit} onDiscardDraft={() => { void askDiscard(); }} activeEditingSession={activeInfo} sessionBusy={sessionBusy} knownDraft={knownDraft} editorGuarded={editorGuarded} deletesTest={deletesUnpublishedTest}
          renderRunControls={loadedTest.current?.kind === 'test' ? renderVersionRun : undefined} />}
      />
    </div>
    {editorMounted ? <div id="test-panel-editing" className="test-mode editing-mode" hidden={mode !== 'editing'} role="tabpanel" aria-label={t('test.testEditing')} data-mode="editing">
      {session ? (session.status === 'discarding' ? <section className="editing-session-status" aria-label={t('test.editingStatus')}><p role="status">{t('test.waitingForTasksToStopAnd', { value: deletesUnpublishedTest ? t('test.deletingTest') : t('test.discardingDraft') })}</p>
        <p className="inline-hint">{t('test.tasksToConfirmPublishedRunsAre', { value: session.reclaimPending ? t('test.waitingForTheRunNodeTo') : t('test.checkingThatAllTasksFromThis'), count: session.pendingRunIds.length })}</p>
        <div className="action-row"><button className="button quiet compact" disabled={sessionRefreshing} onClick={() => { void refreshSession().catch((cause: unknown) => setSessionError(errorMessage(cause))); }}>{t('test.reloadStatus')}</button></div></section> : null)
        : sessionBusy ? <Loading text={t('test.openingDraft')} /> : <div className="mode-empty"><p>{t('test.theDraftIsNotLoadedYet')}</p><button className="button secondary" onClick={requestEdit}>{t('test.startOrContinueEditing')}</button></div>}
      {session && session.draft && (session.status === 'active' || session.status === 'discarding') ? <SurfaceBoundary key={session.id} loadingText={t('test.openingDraftEditor')} confirmReload={confirmReload}>
        <EditorContext.Provider value={{ session, release: publishedVersion, published }}>
          <DraftEditor api={api} apiBase={apiBase} testId={testId} capabilities={capabilities} session={session} sessionRefreshing={sessionRefreshing} onRefreshSession={refreshSession} runs={editingRuns} onRun={history.addRun} onPublished={published} onDirtyChange={handleEditorGuard} onRefreshRuns={history.editing.refresh} loadRelatedRuns={history.loadRelated} settingsRefresh={settingsRefresh} onDraftChange={setKnownDraft} onDiscard={session.status === 'active' ? () => { void askDiscard(); } : undefined} discardBusy={sessionBusy} onReloadSession={() => { void refreshSession().catch((cause: unknown) => setSessionError(errorMessage(cause))); }} testName={loadedTest.current?.name} testKind={loadedTest.current?.kind} testSlug={loadedTest.current?.slug}
          onReplaceDraft={session.status === 'active' ? (id, revision) => { void askDiscard({ id, revision }); } : undefined} deletesTest={deletesUnpublishedTest}
          visible={mode === 'editing'} onEditSimilarTest={onEditSimilarTest} handoffContent={editHandoff?.sessionId === session.id ? editHandoff.content : undefined}
          onWatch={startLive} liveView={mode === 'editing' && liveRun?.editingSessionId === session.id ? liveView : null}
          renderRunHistory={(onWatch) => <RunHistory {...runHistoryProps(history.editing)} group="editing" onWatch={onWatch} />}
        />
        </EditorContext.Provider>
      </SurfaceBoundary> : null}
    </div> : null}
    {confirmingEdit ? <ConfirmScriptEditDialog hasDraft={activeInfo?.status === 'active'} onCancel={() => setConfirmingEdit(false)} onConfirm={() => { setConfirmingEdit(false); void edit(); }} /> : null}
    {archiveTarget ? <ArchiveTestDialog api={api} test={archiveTarget} activeEditing={Boolean(activeInfo)} onCancel={() => setArchiveTarget(undefined)} onArchived={onArchived} /> : null}
    {discardTarget ? <DiscardSessionDialog session={discardTarget.session} replacing={replacingDraft} deletesTest={deletesUnpublishedTest} busy={sessionBusy} error={discardError} onCancel={() => setDiscardTarget(undefined)} onConfirm={() => { void discard(); }} /> : null}
  </div>;
}
