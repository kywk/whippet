import { defaultName, t } from './i18n';
import { noticed } from './notices';
import { MessageReceipt, ReceiptHistory, receiptPending, useConversationInput } from './ConversationState';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { FormEvent, ReactNode } from 'react';
import { ApiError, errorMessage, type MessageProgress } from './api';
import { Loading, Notice, RunProblem, RunStatusBadge } from './components';
import { AssistantTurn, ChatScroll, Composer, UserTurn } from './chat';
import { avatarForSession } from './assistantAvatar';
import { CancelRunButton } from './TestActions';
import { AuthorLiveStatus, isBadStatus } from './trail';
import { LiveView } from './LiveView';
import { WorkspaceAvailability, WorkspaceSettings } from './WorkspaceSettings';
import { WorkspaceProposalCard } from './WorkspaceProposal';
import { WorkspaceCredentials } from './WorkspaceCredentials';
import { WorkspaceTestAccountSettings } from './WorkspaceTestAccounts';
import { WorkspaceAgentAccess } from './WorkspaceAgentAccess';
import { WorkspaceAgentSources } from './WorkspaceAgentSources';
import { WorkspaceBrowserSessions } from './WorkspaceBrowserSessions';
import { isActiveRun } from './types';
import { ArrowRightIcon, CloseIcon, EyeIcon, PanelIcon, RefreshIcon } from './icons';
import { moveTab } from './tabKeys';
import type { Run, WhippetApi, WorkspaceConversationData, WorkspaceDetail, WorkspaceProposal } from './types';

interface Props {
  api: WhippetApi; apiBase: string; workspace?: WorkspaceDetail; active: boolean;
  onReturn: () => void; onDirtyChange: (dirty: boolean) => void;
  onCreated: (workspace: WorkspaceDetail) => void; onWorkspaceUpdated: (workspace: WorkspaceDetail) => void;
  onRefreshList: () => void;
}

type WsSideTab = 'proposal' | 'credentials' | 'settings';
const workspaceMessageId = 'workspace-message';

export function WorkspaceConversation(props: Props) {
  return props.workspace ? <WorkspaceInterview key={props.workspace.conversationId} {...props} workspace={props.workspace} /> : <CreateWorkspace {...props} />;
}

function CreateWorkspace({ api, onReturn, onCreated, onDirtyChange, onRefreshList }: Props) {
  const [name, setName] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const lock = useRef(false);
  const controller = useRef<AbortController | null>(null);
  useLeaveGuard(Boolean(name) || busy, onDirtyChange);
  useEffect(() => () => controller.current?.abort(), []);
  async function create(event: FormEvent) {
    event.preventDefault();
    if (lock.current) return;
    if (new TextEncoder().encode(name.trim()).length > 200) { setError(t('settings.workspaceNamesAreLimitedTo200')); return; }
    lock.current = true; setBusy(true); setError(undefined);
    const request = new AbortController(); controller.current = request;
    try { const workspace = await api.createWorkspace(name.trim() || defaultName(t('common.untitledWorkspace')), request.signal); if (!request.signal.aborted) onCreated(workspace); }
    catch (cause) { if (!request.signal.aborted) setError(t('settings.ifYouAreNotSureOf', { errorMessage: errorMessage(cause) })); }
    finally { lock.current = false; if (!request.signal.aborted) setBusy(false); }
  }
  return <section id="workspace-conversation" className="workspace-create-wrap" aria-labelledby="workspace-create-title">
    <div className="workspace-create-card">
      <div className="workspace-create-head">
        <div><h1 id="workspace-create-title">{t('common.createWorkspace')}</h1><p>{t('settings.createAnInactiveWorkspaceFirstThen')}</p></div>
        <button className="button secondary compact" disabled={busy} onClick={onReturn}>{t('settings.backToWorkbench')}</button>
      </div>
      <form className="workspace-create-form" onSubmit={(event) => { void create(event); }}>
        <label className="settings-field">{t('settings.workspaceNameOptional')}<input id="workspace-create-name" className="text-input" value={name} disabled={busy} placeholder={t('settings.eGOnlineStoreCheckoutQa')} onChange={(event) => setName(event.target.value)} autoComplete="off" /></label>
        <p className="inline-hint">{t('settings.creatingItDoesNotActivateSettings')}</p>
        <div className="action-row">
          <button className="button primary" type="submit" disabled={busy}>{busy ? t('settings.creating') : t('settings.createAndStartInterview')}<ArrowRightIcon /></button>
          <button className="button quiet" type="button" disabled={busy} onClick={onRefreshList}>{t('settings.reloadWorkspaceList')}</button>
        </div>
      </form>
      {error ? <><Notice message={error} /><a href="#workspace-create-name">{t('settings.checkTheWorkspaceName')}</a></> : null}
    </div>
  </section>;
}

function WorkspaceInterview({ api, apiBase, workspace, active, onReturn, onDirtyChange, onWorkspaceUpdated }: Props & { workspace: WorkspaceDetail }) {
  const [current, setCurrent] = useState(workspace);
  const avatar = useMemo(() => avatarForSession(current.conversationId), [current.conversationId]);
  const [conversation, setConversation] = useState<WorkspaceConversationData>();
  const [content, setContent] = useConversationInput(workspace.conversationId);
  const [run, setRun] = useState<Run>();
  const [liveSelection, setLiveSelection] = useState<Run>();
  const [refreshing, setRefreshing] = useState(false);
  const [sending, setSending] = useState(false);
  const [proposalBusy, setProposalBusy] = useState(false);
  const [credentialGuard, setCredentialGuard] = useState({ dirty: false, busy: false });
  const [accountGuard, setAccountGuard] = useState({ dirty: false, busy: false });
  const [loadError, setLoadError] = useState<string>();
  const [sendError, setSendError] = useState<string>();
  const [runError, setRunError] = useState<string>();
  const [note, setNote] = useState<string>();
  const [fresh, setFresh] = useState(false);
  const [sideTab, setSideTab] = useState<WsSideTab>('proposal');
  const [sideOpen, setSideOpen] = useState(false);
  const sequence = useRef(0);
  const controllers = useRef(new Set<AbortController>());
  const sendLock = useRef(false);
  useEffect(() => () => { for (const controller of controllers.current) controller.abort(); }, []);

  const refresh = useCallback(async (proposalToReload?: string) => {
    const request = new AbortController(); controllers.current.add(request);
    const turn = ++sequence.current; setRefreshing(true);
    try {
      const [loaded, messages, reloadedProposal] = await Promise.all([
        api.getWorkspace(workspace.id, request.signal),
        api.getWorkspaceConversation(workspace.id, request.signal),
        proposalToReload ? api.getWorkspaceProposal(workspace.id, proposalToReload, request.signal) : undefined,
      ]);
      if (request.signal.aborted || turn !== sequence.current) return;
      let proposal = loaded.currentProposal;
      if (proposal?.status === 'pending') {
        proposal = reloadedProposal?.id === proposal.id ? reloadedProposal : await api.getWorkspaceProposal(workspace.id, proposal.id, request.signal);
      }
      if (messages.id !== loaded.conversationId || (proposal && proposal.conversationId !== messages.id)) throw new ApiError(t('settings.theSetupConversationAndProposalDo'), 'WORKSPACE_CONFLICT');
      if (!request.signal.aborted && turn === sequence.current) {
        const next = { ...loaded, currentProposal: proposal };
        setCurrent(next); setConversation(messages); setLoadError(undefined); setFresh(true); onWorkspaceUpdated(next);
      }
    } catch (cause) {
      if (!request.signal.aborted && turn === sequence.current) { setLoadError(errorMessage(cause)); setFresh(false); }
      throw cause;
    } finally { controllers.current.delete(request); if (!request.signal.aborted && turn === sequence.current) setRefreshing(false); }
  }, [api, workspace.id, onWorkspaceUpdated]);

  useEffect(() => { if (active) void refresh().catch(() => undefined); }, [active, refresh]);

  const recentRunId = [...(conversation?.messages ?? [])].reverse().find((message) => message.runId)?.runId;
  const trackedId = conversation?.activeRunId ?? current.activeRunId ?? recentRunId ?? run?.id ?? current.currentProposal?.sourceRunId;
  const runActive = Boolean(trackedId && (!run || run.id !== trackedId || isActiveRun(run)));
  const explorationAvailable = current.capabilities?.aiExploration?.available === true;
  const liveRun = liveSelection?.id === run?.id ? run : liveSelection;

  useEffect(() => {
    setLiveSelection((selected) => {
      if (!selected || !active) return undefined;
      const updated = selected.id === run?.id ? run : selected;
      return updated && (!explorationAvailable && isActiveRun(updated)) ? undefined : updated;
    });
  }, [active, explorationAvailable, run]);

  useEffect(() => {
    if (!trackedId) return;
    const request = new AbortController(); let timer: ReturnType<typeof setTimeout> | undefined;
    async function poll() {
      try {
        const next = await api.getRun(trackedId!, request.signal);
        if (next.id !== trackedId || next.workspaceId !== workspace.id || next.testId !== null || next.authorMode !== 'workspace') throw new ApiError(t('settings.theSetupTaskBelongsToA'), 'WORKSPACE_CONFLICT');
        if (request.signal.aborted) return;
        setRun(next); setRunError(undefined);
        if (isActiveRun(next)) timer = setTimeout(poll, 2_000);
        else await refresh();
      } catch (cause) { if (!request.signal.aborted) { setRunError(t('settings.couldNotSyncTheTaskStatus', { errorMessage: errorMessage(cause) })); timer = setTimeout(poll, 2_000); } }
    }
    void poll();
    return () => { request.abort(); clearTimeout(timer); };
  }, [api, workspace.id, trackedId, refresh]);

  const [progress, setProgress] = useState<MessageProgress>();
  const refreshMessage = useRef(() => {});
  refreshMessage.current = () => { void refresh().catch(() => undefined); };
  useEffect(() => {
    setProgress(undefined);
    return api.watchMessage?.(workspace.id, value => {
      setProgress(value);
      if (value?.refresh) refreshMessage.current();
    });
  }, [api, workspace.id]);
  const mutating = (sending && !progress?.cancel) || proposalBusy || credentialGuard.busy || accountGuard.busy;
  const draft = current.currentProposal;
  const verifyingProposalId = draft?.status === 'pending' && draft.siteReadiness.some((site) => site.accounts.some((account) => account.state === 'running')) ? draft.id : undefined;
  useEffect(() => {
    if (!active || !verifyingProposalId || mutating) return;
    let timer: ReturnType<typeof setTimeout>;
    let stopped = false;
    async function poll() {
      await refresh(verifyingProposalId).catch(() => undefined);
      if (!stopped) timer = setTimeout(poll, 2_000);
    }
    timer = setTimeout(poll, 2_000);
    return () => { stopped = true; clearTimeout(timer); };
  }, [active, verifyingProposalId, mutating, refresh]);
  // 背景訪談與一般草稿文字不綁住頁面切換，只保護正在送出的請求、未保存帳密或設定選擇。
  useLeaveGuard(mutating || credentialGuard.dirty || accountGuard.dirty, onDirtyChange);
  const reportCredentialGuard = useCallback((state: { dirty: boolean; busy: boolean }) => setCredentialGuard(state), []);
  const reportAccountGuard = useCallback((state: { dirty: boolean; busy: boolean }) => setAccountGuard(state), []);
  const canSend = Boolean(!sending && !receiptPending(progress) && fresh && conversation && !refreshing && !mutating && !runActive && !credentialGuard.dirty);

  function draftScopeAnswer(origin: string, answer: string) {
    if (!canSend || content) return;
    setContent(t('settings.originAnswerFormat', { origin, answer }));
    setSideOpen(false);
    document.getElementById(workspaceMessageId)?.focus();
  }

  async function send() {
    if (sendLock.current || !canSend || !conversation || !content.trim() || Array.from(content).length > 16_000) return;
    sendLock.current = true; setProgress(undefined); setSending(true); setSendError(undefined); setNote(undefined); setFresh(false); ++sequence.current;
    const request = new AbortController(); controllers.current.add(request);
    try {
      const result = await api.sendWorkspaceMessage(workspace.id, { content, revision: current.revision, contextRevision: conversation.contextRevision }, request.signal);
      if (request.signal.aborted) return;
      if (result.conversationId !== conversation.id) throw new ApiError(t('settings.theResponseBelongsToADifferent'), 'WORKSPACE_CONFLICT');
      setContent(''); setRun(result.run); setConversation((previous) => previous ? { ...previous, activeRunId: result.run.id } : previous); setCurrent((previous) => ({ ...previous, activeRunId: result.run.id })); setNote(t('settings.messageSavedAndQueuedAsA'));
      try { await refresh(); } catch { setSendError(t('settings.messageSentButTheConversationDid')); }
    } catch (cause) {
      if (!request.signal.aborted) {
        if (cause instanceof ApiError && ['author_clarification_required', 'needs_input', 'cancelled'].includes(cause.code)) setProgress({ text: cause.message });
        else setSendError(t('settings.yourInputIsKeptReloadThe', { errorMessage: errorMessage(cause) }));
        void refresh().catch(() => undefined);
      }
    } finally { controllers.current.delete(request); sendLock.current = false; if (!request.signal.aborted) setSending(false); }
  }

  function proposalUpdated(proposal: WorkspaceProposal, next?: WorkspaceDetail) {
    ++sequence.current; setRefreshing(false);
    const updated = next ?? { ...current, currentProposal: proposal }; setCurrent(updated); onWorkspaceUpdated(updated);
    setNote(proposal.status === 'applied' ? t('settings.proposalAppliedToSettingsVersion', { appliedRevision: proposal.appliedRevision }) : proposal.status === 'cancelled' ? t('settings.theServerCanceledTheProposalThe') : proposal.scopeConfirmed ? t('settings.theServerSavedTheProposalsScope') : t('settings.proposalStatusUpdated'));
    setFresh(false);
  }

  function accountUpdated(next: WorkspaceDetail) {
    ++sequence.current; setRefreshing(false); setFresh(false);
    setCurrent(next); onWorkspaceUpdated(next);
  }

  function returnToTests() {
    if (mutating) return;
    if (accountGuard.dirty && !window.confirm(t('settings.theTestAccountNotesAreNot'))) return;
    if (credentialGuard.dirty && !window.confirm(t('settings.returningToTheWorkbenchClearsCredentials'))) return;
    setLiveSelection(undefined);
    onReturn();
  }

  const messages = conversation?.messages ?? [];
  const lastMessage = messages[messages.length - 1];
  const pendingTurn = runActive && (!lastMessage || lastMessage.role === 'user');
  const lifecycleLabel = ({ draft: t('settings.creating2'), active: t('settings.active') })[current.lifecycle];
  const reason = runActive ? t('settings.theSetupInterviewIsRunningIn')
    : credentialGuard.dirty ? t('settings.thereAreUnsavedCredentialsOnThe')
      : !fresh && loadError ? t('settings.theConversationIsNotSyncedYet') : undefined;

  const tabs: [WsSideTab, string][] = [['proposal', t('settings.setupProposal')], ['credentials', t('settings.signInDetails')], ['settings', t('settings.settingsAndCapabilities')]];
  const sideBadge: Record<WsSideTab, ReactNode> = {
    proposal: current.currentProposal?.status === 'pending' ? <span className="tab-dot warm" role="img" aria-label={t('settings.proposalWaitingForConfirmation')} /> : null,
    credentials: credentialGuard.dirty ? <span className="tab-dot warm" role="img" aria-label={t('settings.unsavedCredentials')} /> : null,
    settings: current.scopeStatus === 'revoking' ? <span className="tab-dot run" role="img" aria-label={t('settings.withdrawingPermission')} /> : null,
  };

  return <section id="workspace-conversation" className="test-view workspace-view" aria-labelledby="workspace-conversation-title">
    <header className="test-head"><div className="ds-head">
      <div className="test-title">
        <h1 id="workspace-conversation-title" className="ds-title">{t('settings.workspace', { name: current.name })}</h1>
        <div className="test-chips">
          <span className="ds-status" data-tone={current.lifecycle === 'active' ? 'success' : 'warning'}>{lifecycleLabel}</span>
          <span className="ds-status">{t('settings.settingsVersion')}<span className="mono">{current.revision}</span></span>
        </div>
      </div>
      <div className="ds-actions test-actions">
        <button className="button secondary compact" disabled={mutating} onClick={returnToTests}>{t('settings.backToWorkbench')}</button>
      </div>
    </div></header>
    <div className={`studio${sideOpen ? ' side-open' : ''}`}>
      {sideOpen ? <div className="side-backdrop" aria-hidden="true" onClick={() => { setSideOpen(false); setSideTab('proposal'); }} /> : null}
      <section className="studio-chat" aria-labelledby="workspace-chat-title">
        <div className="chat-bar">
          <h2 id="workspace-chat-title" className="chat-bar-title">{t('settings.workspaceSetupConversation')}</h2>
          <span className="chat-bar-spacer" />
          <button className="button quiet compact side-toggle" aria-expanded={sideOpen} onClick={() => { if (sideOpen) setSideTab('proposal'); setSideOpen((open) => !open); }}><PanelIcon />{sideOpen ? t('settings.collapseSettingsPanel') : t('settings.proposalAndSignInDetails')}</button>
          <button className="rail-icon-button light small" aria-label={t('settings.reloadSetupConversation')} title={t('settings.reloadSetupConversation')} disabled={refreshing || mutating} onClick={() => { void refresh().catch(() => undefined); }}><RefreshIcon /></button>
        </div>
        <ChatScroll watch={`${messages.length}:${pendingTurn}:${trackedId}:${run?.status}:${Boolean(liveRun)}`} label={t('settings.workspaceSetupConversation')}>
          {!conversation && refreshing ? <Loading text={t('settings.loadingSavedSetupConversation')} /> : null}
          {loadError ? <Notice message={loadError} /> : null}
          {conversation && messages.length === 0 && !pendingTurn ? <div className="chat-empty">
            <h2>{t('settings.setThisWorkspacesGoalsAndScope')}</h2>
            <p>{t('settings.describeTheTargetUrlsTestGoals')}</p>
            <p className="inline-hint">{t('settings.doNotEnterAccountsPasswordsOr')}</p>
          </div> : null}
          <ol className="turns" aria-label={t('settings.savedWorkspaceMessages')}>
            {messages.map((message) => message.role === 'user'
              ? <UserTurn key={message.id} message={message} />
              : <AssistantTurn key={message.id} avatar={avatar} name={t('settings.workspaceAssistant')} time={message.createdAt}><p className="message-content">{noticed(message.content, message.notices)}</p></AssistantTurn>)}
            {pendingTurn ? <AssistantTurn avatar={avatar} name={t('settings.workspaceAssistant')} pending><AuthorLiveStatus run={run} mode="workspace" /></AssistantTurn> : null}
          </ol>
          <ReceiptHistory progress={progress} />
          {trackedId ? <section className={`artifact trail-card ${run && isActiveRun(run) ? 'is-running' : run?.status === 'failed' ? 'is-failed' : ''}`} aria-label={t('settings.setupInterviewStatus')}>
            <header className="artifact-head" aria-live="polite">
              <strong>{t('settings.setupInterviewStatus')}</strong>
              {run?.id === trackedId ? <RunStatusBadge run={run} /> : <span className="muted">{t('settings.loading')}</span>}
            </header>
            <div className="artifact-body">
              {run && isBadStatus(run.status) ? <RunProblem run={run} /> : <details className="advanced-info"><summary>{t('common.moreDetails')}</summary>{t('settings.taskId', { trackedId })}</details>}
              <p className="inline-hint">{t('settings.finishingTheInterviewDoesNotMean')}</p>
            </div>
            <footer className="artifact-foot">
              <span className="foot-note">{t('settings.leavingThisPageDoesNotCancel')}</span>
              <span className="foot-actions">
                {run?.id === trackedId ? <CancelRunButton api={api} run={run} onUpdated={(next) => { setRun(next); void refresh().catch(() => undefined); }} /> : null}
                {run?.id === trackedId && isActiveRun(run) && explorationAvailable ? <button className="button secondary compact" disabled={liveSelection?.id === run.id} aria-label={t('settings.watchWorkspaceTaskLive', { id: run.id })} onClick={() => setLiveSelection(run)}><EyeIcon />{t('common.watchLive')}</button> : null}
              </span>
            </footer>
          </section> : null}
          {active && liveRun && (explorationAvailable || !isActiveRun(liveRun)) ? <LiveView key={liveRun.id} run={liveRun} apiBase={apiBase} onClose={() => setLiveSelection(undefined)} /> : null}
          {runError ? <Notice message={runError} /> : null}
        </ChatScroll>
        <div className="composer-dock">
          <MessageReceipt progress={progress} sending={sending} />
          {sendError ? <><Notice message={sendError} /><a href={`#${workspaceMessageId}`}>{t('settings.backToWorkspaceRequest')}</a></> : null}
          <Composer id={workspaceMessageId} label={t('settings.workspaceRequestOrChangeMessage')} value={content} onChange={setContent} onSubmit={() => { void send(); }} placeholder={t('settings.describeTheTargetUrlsTestGoals2')} sending={sending} canSend={canSend} reason={reason ?? (note && !content ? note : undefined)} helper={t('settings.settingsVersionConversationVersionDoNot', { revision: current.revision, value: conversation?.contextRevision ?? t('settings.notAvailableYet') })} />
        </div>
      </section>
      <aside className="studio-side" aria-label={t('settings.workspaceSettingsAndProposal')}>
        <div className="side-head">
        <div className="ds-tabs" role="tablist" aria-label={t('settings.workspacePanel')} onKeyDown={moveTab}>
          {tabs.map(([id, label]) => <button key={id} id={`ws-tab-${id}`} role="tab" aria-selected={sideTab === id} aria-controls={`ws-panel-${id}`} tabIndex={sideTab === id ? 0 : -1} className="ds-tab" onClick={() => setSideTab(id)}>{label}{sideBadge[id]}</button>)}
        </div>
          <button className="rail-icon-button light small side-close" aria-label={t('settings.closeRightPanel')} onClick={() => setSideOpen(false)}><CloseIcon /></button>
        </div>
        <div id="ws-panel-proposal" role="tabpanel" aria-labelledby="ws-tab-proposal" className="side-panel" hidden={sideTab !== 'proposal'}>
          {current.currentProposal && conversation ? <WorkspaceProposalCard key={current.currentProposal.id} api={api} workspace={current} proposal={current.currentProposal} contextRevision={conversation.contextRevision}
            blocked={!canSend || Boolean(content)} onDraftScope={draftScopeAnswer} onUpdated={proposalUpdated} onBusyChange={setProposalBusy} onRefresh={refresh}
          /> : <section className="workspace-proposal" aria-label={t('settings.setupProposal')}><h3>{t('settings.setupProposal')}</h3><p className="mode-empty">{t('settings.noProposalYetTheActiveSettings')}</p></section>}
        </div>
        <div id="ws-panel-credentials" role="tabpanel" aria-labelledby="ws-tab-credentials" className="side-panel" hidden={sideTab !== 'credentials'}>
          {active ? <WorkspaceCredentials api={api} apiBase={apiBase} workspace={current} contextRevision={conversation?.contextRevision}
            blocked={!fresh || refreshing || sending || proposalBusy || accountGuard.busy} onGuardChange={reportCredentialGuard} onRefresh={refresh} /> : null}
        </div>
        <div id="ws-panel-settings" role="tabpanel" aria-labelledby="ws-tab-settings" className="side-panel" hidden={sideTab !== 'settings'}>
          <WorkspaceAvailability workspace={current} />
          <WorkspaceSettings workspace={current} />
          {active ? <WorkspaceTestAccountSettings api={api} workspace={current} blocked={!fresh || refreshing || mutating} onUpdated={accountUpdated}
            onGuardChange={reportAccountGuard} onRefresh={refresh} /> : null}
          {api.agents ? <WorkspaceAgentSources api={api.agents} workspaceId={workspace.id} canManage={workspace.permissions.manageSettings} active={active && sideTab === 'settings'} /> : null}
          {workspace.permissions.manageAgentTokens ? <WorkspaceAgentAccess api={api} workspaceId={workspace.id} active={active && sideTab === 'settings'} /> : null}
          <WorkspaceBrowserSessions api={api} apiBase={apiBase} workspaceId={workspace.id} active={active && sideTab === 'settings'} />
          {conversation?.conversationSummary ? <section className="session-background" aria-label={t('settings.workspaceConversationBackground')}><h4>{t('settings.workspaceConversationBackground')}</h4><p className="summary-content">{conversation.conversationSummary}</p></section> : null}
        </div>
      </aside>
    </div>
  </section>;
}

function useLeaveGuard(guarded: boolean, onDirtyChange: (dirty: boolean) => void) {
  useEffect(() => {
    onDirtyChange(guarded);
    function beforeUnload(event: BeforeUnloadEvent) { event.preventDefault(); event.returnValue = ''; }
    if (guarded) window.addEventListener('beforeunload', beforeUnload);
    return () => { onDirtyChange(false); window.removeEventListener('beforeunload', beforeUnload); };
  }, [guarded, onDirtyChange]);
}
