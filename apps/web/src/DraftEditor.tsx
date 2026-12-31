import { t } from './i18n';
import { formatNumber } from './time';
import { diagnostic } from './AdvancedInfo';
import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from 'react';
import type { ReactNode } from 'react';
import { ApiError, errorMessage, resolveReportUrl } from './api';
import { executionCapabilityForScript, scriptOriginLabel } from './capabilities';
import { formatDate, Loading, Notice, ReportLink, StatusBadge } from './components';
import { useResource } from './hooks';
import { emptyModule, ModuleFields, moduleProblem } from './ModuleFields';
import { PlanPanel } from './PlanPanel';
import { ConversationPanel } from './ConversationPanel';
import { AcceptanceSummaryCard } from './AcceptanceSummary';
import { VersionMarkdown } from './VersionMarkdown';
import { CapabilityStatus } from './WorkspaceSettings';
import { isActiveRun } from './types';
import { CheckIcon, CloseIcon, CollapseIcon, ExpandIcon, RefreshIcon, TrashIcon } from './icons';
import { moveTab } from './tabKeys';
import type { Draft, EditingSession, Run, Test, Version, WhippetApi, WorkspaceCapabilities } from './types';

interface Props {
  api: WhippetApi;
  apiBase: string;
  testId: string;
  visible: boolean;
  runs: Run[];
  onRun: (run: Run) => void;
  onPublished: (version: Version) => void;
  onDirtyChange: (dirty: boolean) => void;
  onRefreshRuns: () => void;
  loadRelatedRuns: (ids: readonly string[], signal: AbortSignal) => Promise<void>;
  settingsRefresh: number;
  onDraftChange: (draft: Draft) => void;
  capabilities: WorkspaceCapabilities | undefined;

  onWatch: (run: Run) => void;
  liveView?: ReactNode;
  renderRunHistory: (onWatch: (run: Run) => void) => ReactNode;
  session: EditingSession;
  sessionRefreshing: boolean;
  onRefreshSession: () => Promise<EditingSession | undefined>;
  onDiscard?: () => void;
  onReplaceDraft?: (replyId: string, revision: number) => void;
  onEditSimilarTest: (test: Test, content: string) => void;
  handoffContent?: string;
  deletesTest: boolean;
  discardBusy: boolean;
  onReloadSession: () => void;
  testName?: string;
  testSlug?: string;
  testKind?: 'test' | 'module' | 'usecase';
}

type SideTab = 'script' | 'publish' | 'runs' | 'background';

function subscribeToPageVisibility(onChange: () => void) {
  document.addEventListener('visibilitychange', onChange);
  return () => document.removeEventListener('visibilitychange', onChange);
}

function pageIsVisible() { return typeof document === 'undefined' || !document.hidden; }

export function DraftEditor(props: Props) {
  const settingsSequence = useRef(props.settingsRefresh);
  settingsSequence.current = props.settingsRefresh;
  const load = useCallback(async (signal: AbortSignal) => {
    const sequence = settingsSequence.current;
    const draft = await props.api.getDraft(props.testId, props.session.id, signal);
    return { draft, sequence };
  }, [props.api, props.testId, props.session.id]);
  const resource = useResource(load);
  return <section className="draft-section" aria-label={t('editor.conversationEditingArea')}>
    {resource.loading ? <Loading text={t('editor.loadingDraft')} /> : null}
    {resource.error ? <Notice message={resource.error} retry={resource.retry} /> : null}
    {resource.data ? <DraftForm {...props} initial={resource.data.draft} initialSettingsSequence={resource.data.sequence} /> : null}
  </section>;
}

function DraftForm({ api, apiBase, testId, visible: editorVisible, initial, runs, onRun, onPublished, onDirtyChange, onRefreshRuns, loadRelatedRuns, settingsRefresh, onDraftChange, onWatch, liveView, renderRunHistory, initialSettingsSequence, session, sessionRefreshing, onRefreshSession, capabilities, onDiscard, onReplaceDraft, onEditSimilarTest, handoffContent, deletesTest, discardBusy, onReloadSession, testName, testKind, testSlug }: Props & { initial: Draft; initialSettingsSequence: number }) {
  const [draft, setDraft] = useState(initial);
  const [script, setScript] = useState(initial.script);
  const [module, setModule] = useState(() => initial.module ?? emptyModule(testSlug ?? ''));
  useEffect(() => {
    if (testSlug) setModule(current => current.slug ? current : { ...current, slug: testSlug });
  }, [testSlug]);
  const [localAction, setLocalAction] = useState<'manual' | 'candidate'>();
  const manualPanel = useRef<HTMLDetailsElement | null>(null);
  const scriptInput = useRef<HTMLTextAreaElement | null>(null);
  const [busy, setBusy] = useState<'save' | 'validate' | 'publish' | 'reload'>();
  const [error, setError] = useState<string>();
  const [message, setMessage] = useState<string>();
  const [conflict, setConflict] = useState(false);
  const [reloadWarning, setReloadWarning] = useState(false);
  const [confirmed, setConfirmed] = useState(false);
  const [syncing, setSyncing] = useState(false);
  const [qualificationFresh, setQualificationFresh] = useState(true);
  const [settingsSyncing, setSettingsSyncing] = useState(false);
  const [conversationGuarded, setConversationGuarded] = useState(false);
  const [planGuarded, setPlanGuarded] = useState(false);
  const [summaryRequestBusy, setSummaryRequestBusy] = useState(false);
  const [invalidatedSummaryId, setInvalidatedSummaryId] = useState<string>();
  const minimumDraftRevision = useRef(initial.revision);
  const actionLock = useRef(false);
  const actionController = useRef<AbortController | null>(null);
  const [syncRevision, setSyncRevision] = useState(0);
  const [tab, setTab] = useState<SideTab>(testKind === 'usecase' ? 'script' : 'runs');
  const [sideOpen, setSideOpen] = useState(() => typeof window === 'undefined' ? true : window.innerWidth > 1220);
  const [sideExpanded, setSideExpanded] = useState(false);
  const moduleDirty = testKind === 'module' && JSON.stringify(module) !== JSON.stringify(draft.module ?? emptyModule(testSlug ?? ''));
  const dirty = script !== draft.script || moduleDirty;
  const moduleError = testKind === 'module' ? moduleProblem(module, testSlug, script) : undefined;
  const readOnly = session.status !== 'active';
  const pageVisible = useSyncExternalStore(subscribeToPageVisibility, pageIsVisible, pageIsVisible);
  const visible = editorVisible && pageVisible && !readOnly;
  const activeAuthor = runs.some((run) => run.kind === 'author' && isActiveRun(run));
  const editorState = useRef({ draft, script, busy, dirty });
  editorState.current = { draft, script, busy, dirty };
  const synchronizeDraft = useCallback((next: Draft, source: 'author' | 'settings' = 'author') => {
    const current = editorState.current;
    if (next.revision < Math.max(current.draft.revision, minimumDraftRevision.current)) return;
    minimumDraftRevision.current = next.revision;
    const changed = next.revision !== current.draft.revision || next.script !== current.draft.script;
    setConfirmed(false);
    if (changed && (current.dirty || current.busy)) {
      setConflict(true); setQualificationFresh(false);
      setError(source === 'settings' ? t('editor.theWorkspaceSettingsChangedYourUnsaved') : t('editor.theServerDraftChangedWhenAi'));
      return;
    }
    setDraft(next); setQualificationFresh(true); setConflict(false); setError(undefined);
    if (changed) {
      setScript(next.script); setModule(next.module ?? emptyModule(testSlug ?? ''));
      setLocalAction(undefined);
      setMessage(source === 'settings' ? t('editor.syncedDraftRevisionAfterTheSettings', { revision: next.revision }) : t('editor.syncedDraftRevisionAfterAiFinished', { revision: next.revision }));
    }
  }, [testSlug]);
  useEffect(() => { if (session.draft) synchronizeDraft(session.draft); }, [session.draft, synchronizeDraft]);
  const lastSettingsSequence = useRef(initialSettingsSequence);
  const settingsPending = settingsRefresh !== lastSettingsSequence.current;
  useEffect(() => {
    if (settingsRefresh === lastSettingsSequence.current) return;
    const controller = new AbortController();
    setSettingsSyncing(true); setQualificationFresh(false); setConfirmed(false);
    api.getDraft(testId, session.id, controller.signal).then(
      (next) => {
        if (controller.signal.aborted) return;
        if (next.revision < minimumDraftRevision.current) {
          setSettingsSyncing(false); setConflict(true);
          setError(t('editor.theDraftSyncResponseIsOut'));
          return;
        }
        minimumDraftRevision.current = next.revision;
        lastSettingsSequence.current = settingsRefresh;
        synchronizeDraft(next, 'settings'); setSettingsSyncing(false); void onRefreshSession().catch(() => undefined);
      },
      (cause: unknown) => {
        if (controller.signal.aborted) return;
        setError(t('editor.workspaceSettingsSavedButTheDraft', { errorMessage: errorMessage(cause) }));
        setConflict(true); setQualificationFresh(false); setSettingsSyncing(false);
      },
    );
    return () => controller.abort();
  }, [api, testId, session.id, settingsRefresh, synchronizeDraft, onRefreshSession]);
  const useCandidate = useCallback((candidate: string): boolean => {
    const current = editorState.current;
    if (current.busy) return false;
    if (current.script !== current.draft.script && !window.confirm(t('editor.loadingTheCandidateScriptReplacesYour'))) return false;
    setScript(candidate); setConfirmed(false);
    setLocalAction('candidate');
    setMessage(t('editor.candidateScriptLoadedIntoTheEditor'));
    return true;
  }, []);
  // 只保護會遺失的內容：未儲存腳本與尚未送達的請求。AI 任務、驗證與放棄回收都在 Server 背景進行，不綁住畫面。
  const guarded = planGuarded || dirty || Boolean(busy) || conversationGuarded || summaryRequestBusy;
  useEffect(() => { onDraftChange(draft); }, [draft, onDraftChange]);

  useEffect(() => {
    onDirtyChange(guarded);
    function beforeUnload(event: BeforeUnloadEvent) {
      event.preventDefault();
      event.returnValue = '';
    }
    if (guarded) window.addEventListener('beforeunload', beforeUnload);
    return () => {
      onDirtyChange(false);
      window.removeEventListener('beforeunload', beforeUnload);
    };
  }, [guarded, onDirtyChange]);
  useEffect(() => () => actionController.current?.abort(), []);

  const validation = runs.find((run) => run.id === draft.validationRunId);
  const completedValidation = validation && !isActiveRun(validation) ? `${validation.id}:${validation.status}:${validation.reportUrl ?? ''}` : '';
  const savedRevision = draft.revision;
  const savedScript = draft.script;
  useEffect(() => {
    if (!completedValidation && syncRevision === 0) return;
    const controller = new AbortController();
    setSyncing(true);
    api.getDraft(testId, session.id, controller.signal).then(
      (next) => {
        if (controller.signal.aborted) return;
        if (next.revision < minimumDraftRevision.current) { setSyncing(false); return; }
        minimumDraftRevision.current = next.revision;
        if (next.revision !== savedRevision || next.script !== savedScript) {
          setConflict(true);
          setQualificationFresh(false);
          setConfirmed(false);
          setError(t('editor.theServerDraftChangedYourCurrent'));
        } else {
          setDraft(next);
          setQualificationFresh(true);
          setConfirmed(false);
          setError(undefined);
        }
        setSyncing(false);
      },
      (cause: unknown) => {
        if (controller.signal.aborted) return;
        setError(t('editor.couldNotSyncTheDraftsValidation', { errorMessage: errorMessage(cause) }));
        setQualificationFresh(false);
        setConfirmed(false);
        setSyncing(false);
      },
    );
    return () => controller.abort();
  }, [api, testId, session.id, savedRevision, savedScript, completedValidation, syncRevision]);

  const report = resolveReportUrl(draft.reportUrl, apiBase, window.location.href);
  const validating = validation ? isActiveRun(validation) : Boolean(draft.validationStatus && ['queued', 'dispatched', 'running', 'collecting', 'cancelling'].includes(draft.validationStatus));
  const summary = session.summary;
  const summaryRunning = Boolean(summary && ['queued', 'dispatched', 'running', 'collecting', 'cancelling'].includes(summary.status));
  const summaryValid = Boolean(summary && summary.status === 'succeeded' && summary.validForCurrentDraft && summary.revision === draft.revision && summary.validationRunId === draft.validationRunId && summary.runId !== invalidatedSummaryId && summary.description?.trim() && summary.backgroundSummary?.trim());
  const executionCapability = executionCapabilityForScript(capabilities, draft.scriptOrigin);
  const executionAvailable = executionCapability?.available === true;
  const eligible = !moduleError && testKind !== 'usecase' && !planGuarded && executionAvailable && !readOnly && !dirty && !conflict && !syncing && !settingsSyncing && !settingsPending && !sessionRefreshing && !activeAuthor && !summaryRequestBusy && !conversationGuarded && summaryValid && qualificationFresh && draft.validationStatus === 'succeeded' && Boolean(draft.validationRunId && report);
  useEffect(() => { setConfirmed(false); }, [summary?.runId, summaryValid, session.status, executionAvailable, draft.scriptOrigin]);

  function openManualEditor() {
    if (readOnly) return;
    setTab('script');
    setSideOpen(true);
    setTimeout(() => {
      if (!manualPanel.current) return;
      manualPanel.current.open = true;
      scriptInput.current?.scrollIntoView({ block: 'center' });
      scriptInput.current?.focus({ preventScroll: true });
    }, 0);
  }
  function returnToAI() {
    const composer = document.getElementById('author-message');
    composer?.scrollIntoView({ block: 'center' }); composer?.focus({ preventScroll: true });
  }

  async function perform(kind: NonNullable<typeof busy>, discard = false) {
    if (actionLock.current) return;
    if (readOnly) return;
    if (kind !== 'reload' && (settingsSyncing || settingsPending)) return;
    if (kind === 'save' && (testKind === 'usecase' || conflict || moduleError)) return;
    if (kind === 'reload' && dirty && !discard) { setReloadWarning(true); return; }
    if ((kind === 'validate' && (Boolean(moduleError) || !executionAvailable || dirty || conflict || !script.trim())) || (kind === 'publish' && (!eligible || !confirmed))) return;
    actionLock.current = true;
    const controller = new AbortController();
    actionController.current = controller;
    setBusy(kind); setError(undefined); setMessage(undefined);
    try {
      if (kind === 'save' || kind === 'reload') {
        const next = kind === 'save' ? await api.saveDraft(testId, session.id, draft.revision, script, controller.signal, testKind === 'module' ? module : undefined) : await api.getDraft(testId, session.id, controller.signal);
        if (controller.signal.aborted) return;
        if (next.revision < minimumDraftRevision.current) {
          setConflict(true); setQualificationFresh(false); setConfirmed(false);
          setError(t('editor.anEarlierDraftResponseIsOut'));
          return;
        }
        minimumDraftRevision.current = next.revision;
        setDraft(next); setScript(next.script); setModule(next.module ?? emptyModule(testSlug ?? '')); setLocalAction(undefined); setConflict(false); setReloadWarning(false); setConfirmed(false);
        lastSettingsSequence.current = settingsRefresh;
        setQualificationFresh(true);
        setMessage(kind === 'save' ? t('editor.savedRevision', { revision: next.revision }) : t('editor.loadedRevision', { revision: next.revision }));
        void onRefreshSession().catch(() => undefined);
      } else if (kind === 'validate') {
        const run = await api.validateDraft(testId, session.id, draft.revision, controller.signal);
        if (controller.signal.aborted) return;
        if (draft.revision < minimumDraftRevision.current) {
          onRun(run); setConfirmed(false);
          setMessage(t('editor.validationIsQueuedButForThe', { revision: draft.revision }));
          return;
        }
        setDraft((current) => ({ ...current, validationRunId: run.id, validationStatus: run.status, reportUrl: undefined }));
        setQualificationFresh(false);
        setConfirmed(false); onRun(run);
        setMessage(t('editor.revisionSentForValidationSeeProgress', { revision: draft.revision }));
        void onRefreshSession().catch(() => undefined);
      } else {
        if (!summary) return;
        const version = await api.publishTest(testId, session.id, draft.revision, summary.runId, controller.signal);
        if (controller.signal.aborted) return;
        setConfirmed(false); onPublished(version);
        setMessage(t('editor.publishedRevisionAsVersion', { revision: version.revision, id: version.id }));
      }
    } catch (cause) {
      if (controller.signal.aborted) return;
      if (cause instanceof ApiError && cause.status === 409) { setConflict(true); setConfirmed(false); }
      const uncertain = kind === 'validate' || kind === 'publish' ? t('editor.refreshTheHistoryToCheckThe') : '';
      setError(`${errorMessage(cause)}${uncertain}`);
    } finally {
      if (!controller.signal.aborted) setBusy(undefined);
      actionLock.current = false;
    }
  }

  const conditions = [
    { label: t('editor.scriptSaved'), ok: !dirty },
    { label: t('editor.revisionPassedValidation', { revision: draft.revision }), ok: draft.validationStatus === 'succeeded' && qualificationFresh && !conflict },
    { label: t('editor.reportSaved'), ok: Boolean(report) && draft.validationStatus === 'succeeded' },
    { label: t('editor.acceptanceSummaryIsValid'), ok: summaryValid },
  ];
  const sideBadge: Record<SideTab, ReactNode> = {
    script: dirty ? <span className="tab-dot warm" role="img" aria-label={t('editor.unsavedChanges')} /> : null,
    publish: eligible ? <span className="tab-dot ok" role="img" aria-label={t('editor.readyToPublish')} /> : validating || summaryRunning ? <span className="tab-dot run" role="img" aria-label={t('editor.inProgress')} /> : null,
    runs: runs.some(isActiveRun) ? <span className="tab-dot run" role="img" aria-label={t('editor.inProgress')} /> : null,
    background: null,
  };
  const tabs: [SideTab, string][] = [['script', t('editor.script')], ['publish', t('editor.validateAndPublish')], ['runs', t('editor.runsAndScreens')], ['background', t('editor.background')]];

  const showSideTab = useCallback((next: SideTab) => {
    setTab(next);
    setSideOpen(true);
  }, []);

  function watchInConversation(run: Run) {
    onWatch(run);
    if (window.matchMedia('(max-width: 1220px)').matches) setSideOpen(false);
  }

  return <div className={`studio${sideOpen ? ' side-open' : ' side-closed'}${sideExpanded ? ' side-expanded' : ''}`}>
    {sideOpen ? <div className="side-backdrop" aria-hidden="true" onClick={() => setSideOpen(false)} /> : null}
    <section className="studio-chat" aria-label={t('editor.conversationEditingArea')}>
      <ConversationPanel workflowSequence={session.workflowSequence} api={api} apiBase={apiBase} testId={testId} editingSessionId={session.id} aiExploration={capabilities?.aiExploration} testKind={testKind} draft={draft} draftDirty={dirty} draftBusy={planGuarded || readOnly || Boolean(busy) || syncing || settingsSyncing || settingsPending || conflict || summaryRequestBusy} runs={runs} onRun={onRun} onRefreshRuns={onRefreshRuns} onSynchronized={synchronizeDraft} onUseCandidate={useCandidate} onOpenManual={openManualEditor} onGuardChange={setConversationGuarded} onConversationChanged={() => { setInvalidatedSummaryId(session.summary?.runId); setConfirmed(false); void onRefreshSession().catch(() => undefined); }} onRefreshSession={onRefreshSession} onShowTab={showSideTab} onWatch={watchInConversation} liveView={liveView} sideOpen={sideOpen} onToggleSide={() => setSideOpen((open) => !open)} testName={testName} publishReady={eligible} planMode={testKind === 'usecase'}
        visible={visible} loadRelatedRuns={loadRelatedRuns} onReplaceDraft={onReplaceDraft} onEditSimilarTest={onEditSimilarTest} handoffContent={handoffContent} replacementBusy={discardBusy || sessionRefreshing} />
    </section>
    <aside className="studio-side" aria-label={t('editor.scriptValidationAndPublishing')} hidden={!sideOpen}>
      <div className="side-head">
        <div className="ds-tabs" role="tablist" aria-label={t('common.moreDetails')} onKeyDown={moveTab}>
        {tabs.map(([id, label]) => <button key={id} id={`side-tab-${id}`} role="tab" aria-selected={tab === id} aria-controls={`side-panel-${id}`} tabIndex={tab === id ? 0 : -1} className="ds-tab" onClick={() => setTab(id)}>{label}{sideBadge[id]}</button>)}
        </div>
        <div className="side-tab-actions">
          <button type="button" className="rail-icon-button light small side-icon-btn" aria-label={sideExpanded ? t('editor.resetTheRightPanelToIts') : t('editor.widenTheRightPanelToRead')} title={sideExpanded ? t('editor.resetWidth') : t('editor.widenTheRightPanelToRead')} aria-pressed={sideExpanded} onClick={() => setSideExpanded((value) => !value)}>
            {sideExpanded ? <CollapseIcon /> : <ExpandIcon />}
          </button>
          <button type="button" className="rail-icon-button light small side-icon-btn side-close" aria-label={t('editor.collapseRightPanel')} title={t('editor.collapseRightPanel')} onClick={() => setSideOpen(false)}>
            <CloseIcon />
          </button>
        </div>
      </div>

      <div id="side-panel-script" role="tabpanel" aria-labelledby="side-tab-script" className="side-panel" hidden={tab !== 'script'}>
        <dl className="ds-facts">
          <dt>{t('editor.draftVersion3')}</dt><dd><span className="mono">{draft.revision}</span> · {dirty ? t('editor.unsavedChanges') : t('editor.saved')}</dd>
          <dt>{t('editor.updated')}</dt><dd>{formatDate(draft.updatedAt)}</dd>
          <dt>{t('editor.writtenBy')}</dt><dd>{scriptOriginLabel(draft.scriptOrigin)}</dd>
          {draft.workspaceSettings ? <><dt>{t('editor.settings')}</dt><dd>{t('editor.versionTimeoutMs', { revision: draft.workspaceSettings.revision, value: formatNumber(draft.workspaceSettings.timeoutMs) })}</dd></> : null}
        </dl>
        {settingsSyncing ? <p className="inline-hint" role="status">{t('editor.syncingWorkspaceSettingsAndTheDraft')}</p> : null}
        {dirty ? <p className="inline-hint" role="status">{t('editor.localChangeNotSavedYetSo', { value: localAction === 'candidate' ? t('editor.loadedAiCandidateScript') : t('editor.editScriptManually') })}</p> : null}
        <CapabilityStatus label={t('editor.runCapabilityForThisDraft')} capability={executionCapability} />
        <pre className="code-view" tabIndex={0} aria-label={t('editor.currentDraftScript')}>{script.split('\n').map((line, index) => <span key={index} className="code-line"><i>{index + 1}</i>{line || ' '}{'\n'}</span>)}</pre>
        <details ref={manualPanel} className="manual-script"><summary>{t('editor.editScriptManuallyAdvanced', { value: dirty ? t('editor.unsavedChanges2') : '' })}</summary>
          <p id="manual-source-note" className="inline-hint">{t('editor.youCanEditTheFullPlaywright')}</p>
          <label className="field-label" htmlFor="draft-script">{testKind === 'module' ? t('editor.moduleTypescriptSource') : t('editor.playwrightTypescriptScript')}</label>
          <textarea ref={scriptInput} id="draft-script" className="script-editor" rows={16} value={script} spellCheck={false} autoCapitalize="off" autoCorrect="off" disabled={testKind === 'usecase' || planGuarded || readOnly || Boolean(busy)} onChange={(event) => { setScript(event.target.value); setLocalAction('manual'); setConfirmed(false); setMessage(undefined); }} aria-describedby="draft-help manual-source-note" />
          {testKind === 'module' ? <ModuleFields value={module} disabled={readOnly || Boolean(busy) || planGuarded} onChange={value => { setModule(value); setLocalAction('manual'); setConfirmed(false); setMessage(undefined); }} /> : null}
          {testKind === 'usecase' ? <p className="inline-hint">{t('editor.theUseCaseScriptIsGenerated')}</p> : null}
          <p id="draft-help" className="inline-hint">{t('editor.aiContinuesOnlyFromASaved')}</p>
          <div className="action-row"><button className="button secondary compact" onClick={returnToAI}>{t('editor.backToAiEditing')}</button></div>
        </details>
        <div className="action-row">
          <button className="button secondary" disabled={testKind === 'usecase' || Boolean(moduleError) || readOnly || Boolean(busy) || settingsSyncing || settingsPending || !dirty || conflict} onClick={() => perform('save')}>{busy === 'save' ? t('common.saving') : t('editor.saveDraft')}</button>
          <button className="button quiet" disabled={planGuarded || readOnly || Boolean(busy)} onClick={() => perform('reload')}>{t('editor.reloadDraft')}</button>
        </div>
        {moduleError ? <p className="inline-hint">{moduleError}</p> : null}
        {conflict ? <Notice message={t('editor.theDraftOrItsValidationStatus')} /> : null}
        {reloadWarning ? <div className="confirmation-panel"><p>{t('editor.reloadingDiscardsYourUnsavedContentCopy')}</p><div className="action-row">
          <button className="button secondary" disabled={Boolean(busy)} onClick={() => perform('reload', true)}>{t('editor.discardAndReload')}</button>
          <button className="button quiet" disabled={Boolean(busy)} onClick={() => setReloadWarning(false)}>{t('editor.keepEditing')}</button>
        </div></div> : null}
        {error ? <Notice message={error} /> : null}
        {message ? <p className="action-message" role="status">{message}</p> : null}
      </div>

      <div id="side-panel-publish" role="tabpanel" aria-labelledby="side-tab-publish" className="side-panel" hidden={tab !== 'publish'}>
        {testKind === 'usecase' ? <PlanPanel api={api} apiBase={apiBase} testId={testId} session={session} draft={draft} runs={runs} visible={visible && sideOpen && tab === 'publish'} blocked={readOnly || dirty || Boolean(busy) || syncing || settingsSyncing || settingsPending || conflict || conversationGuarded || sessionRefreshing} onGuardChange={setPlanGuarded} onRun={onRun} onPublished={onPublished} onRefresh={() => { onRefreshRuns(); void onRefreshSession().catch(() => undefined); }} /> : <>
        <section className="validate-block" aria-labelledby="validate-title">
          <div className="section-heading"><h3 id="validate-title">{t('common.validation')}</h3><button className="button quiet compact" disabled={Boolean(busy) || syncing} onClick={() => setSyncRevision((value) => value + 1)}>{syncing ? t('editor.syncing') : t('editor.refreshStatus')}</button></div>
          <div className="validation-summary">
            {validation ? <StatusBadge status={validation.status} /> : draft.validationStatus ? <StatusBadge status={draft.validationStatus} /> : <span className="muted">{t('editor.currentRevisionNotValidatedYet')}</span>}
            <ReportLink reportUrl={draft.reportUrl} apiBase={apiBase} label={t('editor.viewDraftValidationReport')} />
          </div>
          {validation?.error ? <details className="error-details"><summary>{t('editor.viewValidationError')}</summary><pre className="run-error">{diagnostic(validation.error)}</pre></details> : null}
          {!executionAvailable ? <p className="blocked-hint">{t('editor.theSourceOrRunCapabilityFor')}</p> : null}
          <div className="action-row"><button className="button secondary" disabled={Boolean(moduleError) || !executionAvailable || readOnly || Boolean(busy) || settingsSyncing || settingsPending || dirty || conflict || validating || !script.trim()} onClick={() => perform('validate')}>{busy === 'validate' ? t('common.sending') : validating ? t('editor.validationInProgress') : t('editor.validateThisRevision')}</button></div>
          {dirty ? <p className="inline-hint">{t('editor.youHaveUnsavedChangesSaveThem')}</p> : null}
        </section>
        <AcceptanceSummaryCard api={api} apiBase={apiBase} testId={testId} session={session} draft={draft} runs={runs} blocked={readOnly || dirty || Boolean(busy) || syncing || settingsSyncing || settingsPending || conflict || conversationGuarded || sessionRefreshing || activeAuthor} onRun={onRun} onRefresh={onRefreshSession} onBusyChange={setSummaryRequestBusy} />
        <section className="publish-panel" aria-labelledby="publish-title">
          <h3 id="publish-title">{t('editor.publish')}</h3>
          <ul className="conditions" aria-label={t('editor.publishingRequirements')}>{conditions.map((item) => <li key={item.label} className={item.ok ? 'ok' : ''}><span className="node" aria-hidden="true">{item.ok ? <CheckIcon /> : null}</span>{item.label}<span className="sr-only">{item.ok ? t('editor.met') : t('editor.notMet')}</span></li>)}</ul>
          <p className="inline-hint">{dirty ? t('editor.youHaveUnsavedChangesTheValidation') : eligible ? t('editor.allRequirementsAreMetReviewThe') : t('editor.toPublishTheCurrentRevisionMust')}</p>
          {draft.scriptOrigin === 'ai' ? <p className="inline-hint">{t('editor.thisAiConversationIsPublishedWith')}</p> : null}
          <label className="checkbox-label"><input type="checkbox" checked={confirmed} disabled={!eligible || Boolean(busy)} onChange={(event) => setConfirmed(event.target.checked)} />{t('editor.iReviewedTheValidationReportAnd', { revision: draft.revision })}</label>
          <button className="button primary" disabled={!eligible || !confirmed || Boolean(busy)} onClick={() => perform('publish')}>{busy === 'publish' ? t('editor.publishing') : t('editor.publishRevision', { revision: draft.revision })}</button>
        </section>
        </>}
      </div>

      <div id="side-panel-runs" role="tabpanel" aria-labelledby="side-tab-runs" className="side-panel" hidden={tab !== 'runs'}>{renderRunHistory(watchInConversation)}</div>

      <div id="side-panel-background" role="tabpanel" aria-labelledby="side-tab-background" className="side-panel" hidden={tab !== 'background'}>
        <section className="session-background" aria-labelledby="background-title"><h3 id="background-title">{t('editor.versionBackgroundForThisEdit')}</h3>
          <p className="inline-hint">{t('editor.sourceVersion', { value: session.sourceVersionId ?? t('editor.noPublishedVersionYet') })}</p>
          <h4>{t('editor.sourceVersionNotes')}</h4><VersionMarkdown text={session.sourceVersion?.description ?? t('editor.noSourceVersionNotesYet')} />
          <h4>{t('editor.sourceBackgroundSummary')}</h4><p className="summary-content">{session.sourceVersion?.backgroundSummary ?? t('editor.noSourceBackgroundSummaryYet')}</p>
          <h4>{t('editor.conversationBackground')}</h4><p className="summary-content">{session.conversationSummary ?? t('editor.thisEditingSessionHasNoSaved')}</p>
        </section>
        <div className="side-actions"><button className="button quiet compact" disabled={sessionRefreshing} onClick={onReloadSession}><RefreshIcon />{t('editor.reloadSession')}</button></div>
        {onDiscard ? <section className="danger-zone" aria-labelledby="danger-title"><h3 id="danger-title">{deletesTest ? t('editor.deleteUnpublishedTest') : t('editor.discardThisEdit')}</h3>
          <p className="inline-hint">{deletesTest ? t('editor.deletingTheDraftRemovesThisUnpublished') : t('editor.thisDiscardsTheDraftAndIts')}</p>
          <button className="button danger-outline" disabled={discardBusy} onClick={onDiscard}><TrashIcon />{deletesTest ? t('editor.deleteTest') : t('editor.deleteDraft')}</button></section> : null}
      </div>
    </aside>
  </div>;
}
