import { t } from './i18n';
import { lazy, useCallback, useEffect, useRef, useState } from 'react';
import { AppFrame, EmptyState } from '@agent-gateway/ui';
import { readSiteManagementRoute, siteManagementHref } from './access';
import type { SiteManagementRoute } from './access';
import type { BackgroundCompletion, WorkspaceActivityCheckpoints } from './activity';
import { ApiError, errorMessage } from './api';
import type { AppProps, EditingGuard } from './App';
import { BackgroundNotices, Loading, Notice, SurfaceBoundary } from './components';
import { ConversationInputs } from './ConversationState';
import { useResource } from './hooks';
import { PlusIcon, UsersIcon } from './icons';
import { readReviewLink, ReviewContext, ReviewEntry } from './InteractiveReview';
import { readWorkspaceRoute, workspaceHref } from './navigation';
import type { WorkspaceRoute } from './navigation';
import { RailBar, RailHead, RailTools, useRailDrawer } from './Rail';
import { TestBrowser } from './TestBrowser';
import type { NavigationSurface, Surface } from './TestBrowser';
import type { DevUser, WorkspaceDetail, WorkspacePermissions } from './types';

const WorkspaceConversation = lazy(() => import('./WorkspaceConversation').then(({ WorkspaceConversation }) => ({ default: WorkspaceConversation })));
const SiteManagement = lazy(() => import('./SiteManagement').then(({ SiteManagement }) => ({ default: SiteManagement })));
const WorkspaceMembers = lazy(() => import('./UserAccess').then(({ WorkspaceMembers }) => ({ default: WorkspaceMembers })));

const currentHref = () => location.pathname + location.search;

interface ViewProps extends Pick<AppProps, 'api' | 'apiBase'>, EditingGuard {
  user: DevUser; onLogout: () => void;
  onUserUpdated: (user: DevUser) => void; onSessionChanged: () => void;
  onSettingsDirtyChange: (dirty: boolean) => void; confirmTestNavigation: () => boolean;
}

function isTemporaryWorkspaceError(error: unknown): error is ApiError {
  return error instanceof ApiError && (error.status >= 500 ||
    (error.status === 0 && (error.code === 'NETWORK_ERROR' || error.code === 'REQUEST_TIMEOUT')));
}

class WorkspaceIdentityRefreshError extends Error {
  readonly observedPermissions: ReadonlyMap<string, WorkspacePermissions>;

  constructor(error: ApiError, workspaces: WorkspaceDetail[]) {
    super(errorMessage(error), { cause: error });
    this.observedPermissions = new Map(workspaces.map(({ id, permissions }) => [id, permissions]));
  }
}

function recoverWorkspacesOnError(current: WorkspaceDetail[] | undefined, error: unknown) {
  if (!(error instanceof WorkspaceIdentityRefreshError)) return isTemporaryWorkspaceError(error) ? current : undefined;
  // This list can revoke cached access while the session identity is unknown.
  return current?.flatMap((workspace) => {
    const observed = error.observedPermissions.get(workspace.id);
    if (!observed) return [];
    const permissions = { ...workspace.permissions };
    for (const key of Object.keys(permissions) as (keyof WorkspacePermissions)[]) {
      permissions[key] = permissions[key] && observed[key];
    }
    const retained = { ...workspace, permissions };
    if (workspace.permissions.manageSettings && !permissions.manageSettings) {
      return [{ ...retained, conversationId: '', currentProposal: null, activeRunId: null, roles: [], secretsAvailable: false }];
    }
    return [retained];
  });
}

/** 工作區清單、權限更新與目前位置（網址、瀏覽紀錄）。 */
export function WorkspaceView({ api, apiBase, user, onLogout, onUserUpdated, onSessionChanged, onDirtyChange, confirmNavigation, onSettingsDirtyChange, confirmTestNavigation }: ViewProps) {
  const recheckIdentity = useRef(false);
  const loadWorkspaces = useCallback(async (signal: AbortSignal) => {
    function handleError(error: unknown) {
      // A transient failure must leave the other request's access check running.
      if (isTemporaryWorkspaceError(error)) return { error };
      if (!signal.aborted && error instanceof ApiError && error.status === 401) onSessionChanged();
      throw error;
    }
    const listRequest = api.listWorkspaces(signal).then((items) => ({ items }), handleError);
    // App already verified the identity through session restoration or login.
    if (!recheckIdentity.current) {
      const list = await listRequest;
      if ('error' in list) throw list.error;
      return list.items;
    }
    const [session, list] = await Promise.all([
      api.getMe(signal).then((current) => {
        if (!signal.aborted && current.id !== user.id) onSessionChanged();
        return { current };
      }, handleError),
      listRequest,
    ]);
    if (signal.aborted) return [];
    if ('error' in session) {
      if ('items' in list) throw new WorkspaceIdentityRefreshError(session.error, list.items);
      throw session.error;
    }
    if (session.current.id !== user.id) return [];
    if ('error' in list) {
      if (session.current.role !== user.role) {
        throw new ApiError(t('shell.yourSiteRoleChangedReloadYour'), 'WORKSPACE_ACCESS_CHANGED');
      }
      throw list.error;
    }
    onUserUpdated(session.current);
    return list.items;
  }, [api, user.id, user.role, onUserUpdated, onSessionChanged]);
  const { retry: retryWorkspaces, ...workspaceResource } = useResource(loadWorkspaces, true, recoverWorkspacesOnError);
  const refreshWorkspaces = useCallback(() => {
    recheckIdentity.current = true;
    retryWorkspaces();
  }, [retryWorkspaces]);
  const workspaces = { ...workspaceResource, retry: refreshWorkspaces };
  useEffect(() => {
    const refresh = () => { if (document.visibilityState === 'visible') refreshWorkspaces(); };
    const timer = setInterval(refresh, 15_000);
    window.addEventListener('focus', refresh);
    return () => { clearInterval(timer); window.removeEventListener('focus', refresh); };
  }, [refreshWorkspaces]);
  const inputs = useRef(new Map<string, Map<string, string>>());
  const [link, setLink] = useState(readReviewLink);
  const [resume] = useState(() => {
    if (link) return undefined;
    const saved = history.state?.whippet;
    return saved?.userId === user.id ? saved : undefined;
  });
  // 網址可分享；history.state 另存同一身分才可恢復的編輯週期。
  const [route] = useState(() => link ? undefined : readWorkspaceRoute(location.search));
  const [reviewEpoch, setReviewEpoch] = useState(0);
  const [reviewSession, setReviewSession] = useState<string | undefined>(resume?.reviewSession);
  const [selectedId, setSelectedId] = useState<string>(link?.workspaceId ?? route?.workspaceId ?? resume?.workspaceId ?? '');
  const [surface, setSurface] = useState<Surface>(route ? route.view ?? 'overview' : resume?.testId ? 'tests' : resume?.setup ? 'settings' : 'overview');
  const [selectedTestId, setSelectedTestId] = useState<string | undefined>(route ? route.testId : resume?.testId);
  const [siteRoute, setSiteRoute] = useState(readSiteManagementRoute);
  const [setupTarget, setSetupTarget] = useState<string | undefined>(route?.view === 'settings' ? route.workspaceId : resume?.setup);
  const [completions, setCompletions] = useState<BackgroundCompletion[]>([]);
  const activityCheckpoints = useRef<WorkspaceActivityCheckpoints>(new Map());
  const addCompletions = useCallback((batch: BackgroundCompletion[]) => setCompletions(current => [...current, ...batch]), []);
  const expireCompletion = useCallback((id: string) => setCompletions(current => current.filter(item => item.id !== id)), []);
  const rail = useRailDrawer();
  const setupReturnSurface = useRef<Exclude<Surface, 'settings'>>('overview');
  const setupDirty = useRef(false);
  const reportSetupGuard = useCallback((dirty: boolean) => { setupDirty.current = dirty; onSettingsDirtyChange(dirty); }, [onSettingsDirtyChange]);
  const allWorkspaces = workspaces.data ?? [];
  const workspace = allWorkspaces.find((item) => item.id === selectedId) ?? allWorkspaces[0];
  const workspaceNotice = workspaces.error ? <Notice retry={workspaces.retry}
    message={workspace ? t('shell.couldNotUpdateTheWorkspaceList', { error: workspaces.error }) : workspaces.error} /> : null;
  const setupWorkspace = allWorkspaces.find((item) => item.id === setupTarget);
  const canShowSetup = setupTarget === 'create' ? user.permissions.createWorkspace : setupWorkspace?.permissions.manageSettings;
  const canOpenSiteManagement = user.permissions.manageSiteWorkspaces || user.permissions.manageSiteRoles || user.permissions.manageExecutionNodes;
  const canManageTests = workspace?.permissions.manageTests;
  useEffect(() => {
    if (!workspaces.data) return;
    const allowed = new Set(workspaces.data.filter(item => item.permissions.manageTests).map(item => item.id));
    for (const id of activityCheckpoints.current.keys()) {
      if (!allowed.has(id)) activityCheckpoints.current.delete(id);
    }
    for (const [id, values] of inputs.current) {
      const item = workspaces.data.find(entry => entry.id === id);
      if (!item) inputs.current.delete(id);
      else for (const key of values.keys()) {
        if (key === item.conversationId ? !item.permissions.manageSettings : !item.permissions.manageTests) values.delete(key);
      }
    }
  }, [workspaces.data, canManageTests]);
  useEffect(() => { setCompletions([]); }, [workspace?.id, canManageTests]);
  const canManageMembers = workspace?.permissions.manageMembers;
  const surfaceAllowed = {
    overview: true, settings: canShowSetup, members: canManageMembers,
    tests: canManageTests, catalog: canManageTests, archive: canManageTests,
  }[surface];
  const visibleSurface = surfaceAllowed ? surface : 'overview';
  const overviewTitle = useRef<HTMLHeadingElement>(null);
  const previousView = useRef<{ workspaceId?: string; surface: Surface }>({ surface: 'overview' });
  const workspaceId = workspace?.id;
  useEffect(() => {
    const previous = previousView.current;
    previousView.current = { workspaceId, surface: visibleSurface };
    // Keep the browser's focus order on arrival. Announce subsequent overview navigation.
    if (previous.workspaceId && visibleSurface === 'overview' &&
        (previous.workspaceId !== workspaceId || previous.surface !== visibleSurface)) {
      overviewTitle.current?.focus({ preventScroll: true });
    }
  }, [workspaceId, visibleSurface]);
  useEffect(() => {
    if (!workspaces.data) return;
    if (!surfaceAllowed) setSurface('overview');
    if (setupTarget && !canShowSetup) setSetupTarget(undefined);
  }, [workspaces.data, surfaceAllowed, setupTarget, canShowSetup]);
  // 目前這筆瀏覽紀錄。第一次同步補上網址，之後換位置才新增紀錄。
  const entry = useRef<{ href: string; state: unknown; ready: boolean }>({ href: currentHref(), state: history.state, ready: false });
  const syncLocation = useCallback((whippet: object, next: WorkspaceRoute, replace: boolean) => {
    const href = workspaceHref(location.pathname, location.search, next);
    const state = { ...history.state, whippet };
    if (href === currentHref() || replace || !entry.current.ready) history.replaceState(state, '', href);
    else history.pushState(state, '', href);
    entry.current = { href, state, ready: true };
  }, []);
  useEffect(() => {
    function restoreLocation() {
      // 頁內錨點（例如「跳至主要內容」）也會觸發 popstate。
      if (link || currentHref() === entry.current.href) return;
      if (!siteRoute && !confirmNavigation()) {
        history.pushState(entry.current.state, '', entry.current.href);
        return;
      }
      rail.close();
      const nextSite = readSiteManagementRoute();
      const next = nextSite ? undefined : readWorkspaceRoute(location.search);
      entry.current = { href: currentHref(), state: history.state, ready: !nextSite };
      setSiteRoute(nextSite);
      if (next) setSelectedId(next.workspaceId);
      setSelectedTestId(next?.testId);
      setSetupTarget(next?.view === 'settings' ? next.workspaceId : undefined);
      setSurface(next?.view ?? 'overview');
    }
    window.addEventListener('popstate', restoreLocation);
    return () => window.removeEventListener('popstate', restoreLocation);
  }, [link, siteRoute, confirmNavigation, rail.close]);

  const updateWorkspace = useCallback((next: WorkspaceDetail) => {
    workspaces.updateData((items) => items?.map((item) => item.id === next.id ? { ...next, permissions: item.permissions } : item));
  }, [workspaces.updateData]);
  const addWorkspace = useCallback((next: WorkspaceDetail) => {
    workspaces.updateData((items) => [...(items ?? []).filter((item) => item.id !== next.id), next]);
    workspaces.retry();
  }, [workspaces.updateData, workspaces.retry]);
  const createdWorkspace = useCallback((next: WorkspaceDetail) => {
    setupReturnSurface.current = 'overview';
    addWorkspace(next);
    setSelectedId(next.id);
    setSelectedTestId(undefined);
    setSetupTarget(next.id);
    setSurface('settings');
  }, [addWorkspace]);
  const refreshAccess = useCallback((current?: DevUser) => {
    if (current) onUserUpdated(current);
    workspaces.retry();
  }, [onUserUpdated, workspaces.retry]);
  function openSetup(create = false) {
    if (create ? !user.permissions.createWorkspace : !workspace?.permissions.manageSettings) return;
    if (visibleSurface !== 'settings' && !confirmTestNavigation()) return;
    const target = create ? 'create' : workspace?.id;
    const same = target === setupTarget;
    if (!same && setupDirty.current && !window.confirm(t('shell.switchingSetupConversationsDiscardsWorkspaceCredentials'))) return;
    if (!same) setSetupTarget(target);
    if (visibleSurface !== 'settings') setupReturnSurface.current = visibleSurface;
    setSurface('settings');
  }
  function switchWorkspace(id: string) {
    if (id === workspace?.id) { rail.close(); return; }
    if (!confirmNavigation()) return;
    rail.close();
    setSelectedId(id);
    setSelectedTestId(undefined);
    setSetupTarget(undefined);
    setSurface('overview');
  }
  function openSurface(next: NavigationSurface) {
    if (visibleSurface !== next && confirmNavigation()) setSurface(next);
  }
  function navigateSiteManagement(next?: SiteManagementRoute) {
    const href = siteManagementHref(next);
    if (new URL(href, window.location.href).href !== window.location.href) window.history.pushState(null, '', href);
    // 返回工作區時沿用剛建立的紀錄補上位置，不多留一筆。
    entry.current = { href: currentHref(), state: history.state, ready: false };
    setSiteRoute(next);
  }
  function openSiteManagement() {
    if (!canOpenSiteManagement || !confirmNavigation()) return;
    rail.close();
    setSetupTarget(undefined);
    setSurface('overview');
    navigateSiteManagement(user.permissions.manageSiteWorkspaces ? { page: 'workspaces' } : user.permissions.manageSiteRoles
      ? { page: 'roles' } : { page: 'managers' });
  }

  if (siteRoute) return <main id="main" className="site-management" tabIndex={-1}>
    <SurfaceBoundary loadingText={t('shell.openingSiteAdmin')} confirmReload={confirmNavigation}>
      <SiteManagement rail={rail} api={api} apiBase={apiBase} user={user} route={siteRoute} workspaces={workspaces}
        onNavigate={navigateSiteManagement} onLogout={onLogout} onCreated={addWorkspace} onAccessChanged={refreshAccess}
        onOpenWorkspace={(id) => { setSelectedId(id); setSelectedTestId(undefined); setSurface('overview'); navigateSiteManagement(); }} />
    </SurfaceBoundary>
  </main>;

  const setupView = canShowSetup ? <div className="workspace-setup-view" hidden={visibleSurface !== 'settings'} data-surface="workspace">
    <SurfaceBoundary key={setupTarget} loadingText={t('shell.openingWorkspaceSettings')} confirmReload={confirmNavigation}>
      <WorkspaceConversation api={api} apiBase={apiBase} active={visibleSurface === 'settings'} workspace={setupWorkspace}
        onReturn={() => setSurface(setupReturnSurface.current)} onDirtyChange={reportSetupGuard} onCreated={createdWorkspace} onWorkspaceUpdated={updateWorkspace} onRefreshList={workspaces.retry} />
    </SurfaceBoundary>
  </div> : null;
  const membersView = visibleSurface === 'members' && workspace ? <SurfaceBoundary key={workspace.id} loadingText={t('shell.openingWorkspaceMembers')} confirmReload={confirmNavigation}>
    <WorkspaceMembers api={api} workspace={workspace} userId={user.id} onAccessChanged={workspaces.retry} />
  </SurfaceBoundary> : null;

  if (link && workspaces.data) {
    const allowed = workspace?.id === link.workspaceId && canManageTests;
    return <ReviewEntry key={String(allowed)} api={api} userId={user.id} {...link}
      workspaceName={allowed ? workspace.name : undefined} onClose={review => {
        const url = new URL(location.href);
        url.searchParams.delete('interactiveReviewId');
        url.searchParams.delete('workspaceId');
        const whippet = { userId: user.id, workspaceId: link.workspaceId, testId: review?.testId, sessionId: review?.editingSessionId, reviewSession: review?.editingSessionId };
        history.replaceState({ ...history.state, whippet }, '', url);
        setReviewSession(review?.editingSessionId);
        setSelectedTestId(review?.testId);
        setSurface(review ? 'tests' : 'overview');
        setLink(undefined);
      }} />;
  }
  if (!workspace) {
    return <AppFrame className={rail.shell}>
      {rail.open ? <div className="rail-backdrop" aria-hidden="true" onClick={rail.close} /> : null}
      <nav id="app-rail" className="rail" aria-label={t('shell.navigation')} onKeyDown={rail.onKeyDown}>
        <RailHead rail={rail} name={t('shell.workspace')} onHome={() => { openSurface('overview'); rail.close(); }} />
        {user.permissions.createWorkspace ? <button type="button" className="button rail-primary" aria-label={t('common.createWorkspace')} onClick={() => { openSetup(true); rail.close(); }}><PlusIcon /><span>{t('common.createWorkspace')}</span></button> : null}
        <div className="rail-foot">
          <RailTools user={user} onLogout={onLogout} panel={rail.tools}>
            {canOpenSiteManagement ? <div className="rail-tools-section">
              <button type="button" className="rail-link wide" onClick={openSiteManagement}><UsersIcon />{t('shell.siteAdmin')}</button>
            </div> : null}
          </RailTools>
        </div>
      </nav>
      <main id="main" className="main-pane" tabIndex={-1} inert={rail.open}>
        <RailBar rail={rail} name={user.name} />
        {workspaces.loading ? <Loading text={t('shell.loadingWorkspaces')} /> : null}
        {workspaceNotice}
        {setupView}
        {visibleSurface === 'overview' && !workspaces.loading && !workspaces.error ? <EmptyState title={t('shell.noWorkspacesAvailable')}
          text={user.permissions.createWorkspace ? t('shell.createAWorkspaceThenSetIts') : t('shell.askAWorkspaceAdminToAdd')}
          action={user.permissions.createWorkspace ? <button className="button primary" onClick={() => openSetup(true)}>{t('common.createWorkspace')}</button> : undefined} /> : null}
      </main>
    </AppFrame>;
  }
  if (!inputs.current.has(workspace.id)) inputs.current.set(workspace.id, new Map());
  return <ConversationInputs.Provider value={inputs.current.get(workspace.id)!}>
    <ReviewContext.Provider value={{ userId: user.id, reviewSession, reviewEpoch, refreshReviews: () => setReviewEpoch(n => n + 1) }}>
      <TestBrowser key={`${workspace.id}:${canManageTests}`} api={api} apiBase={apiBase} user={user} onLogout={onLogout}
        workspace={workspace} workspaces={allWorkspaces} overviewTitle={overviewTitle} switchWorkspace={switchWorkspace} openSetup={openSetup} rail={rail}
        surface={visibleSurface} setSurface={setSurface} selectedId={selectedTestId} setSelectedId={setSelectedTestId} syncLocation={syncLocation} setupTarget={setupTarget} onDirtyChange={onDirtyChange} confirmNavigation={confirmTestNavigation} confirmReload={confirmNavigation}
        workspaceNotice={workspaceNotice} administration={<>{setupView}{membersView}</>} onOpenSurface={openSurface} onOpenSiteManagement={canOpenSiteManagement ? openSiteManagement : undefined}
        activityCheckpoints={activityCheckpoints.current} onBackgroundCompletion={addCompletions} />
    </ReviewContext.Provider>
    {canManageTests && <BackgroundNotices completions={completions} onExpire={expireCompletion} />}
  </ConversationInputs.Provider>;
}
