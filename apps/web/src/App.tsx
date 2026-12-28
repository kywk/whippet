import { readReviewLink, ReviewContext, ReviewEntry } from './InteractiveReview';
import { ConversationInputs } from './ConversationState';
import { lazy, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { ReactNode, RefObject } from 'react';
import { AppFrame, EmptyState } from '@agent-gateway/ui';
import { DEFAULT_DEV_USER, DEV_IDENTITIES, readSiteManagementRoute, siteManagementHref } from './access';
import type { SiteManagementRoute } from './access';
import { ApiError, errorMessage } from './api';
import { BackgroundNotices, Loading, Notice, SurfaceBoundary } from './components';
import { WorkspaceOverview } from './WorkspaceOverview';
import { TestRail } from './TestRail';
import { useActivity } from './activity';
import { readWorkspaceRoute, workspaceHref } from './navigation';
import type { WorkspaceRoute } from './navigation';
import type { BackgroundCompletion, WorkspaceActivityCheckpoints } from './activity';
import { useResource } from './hooks';
import { ArchiveIcon, ArrowRightIcon, BellIcon, BookIcon, CheckIcon, GearIcon, PlusIcon, ReportIcon, UsersIcon } from './icons';
import { RailHead, RailTools, RailBar, useRailDrawer } from './Rail';
import whippetIllustration from './assets/brand/login-art.webp';
import type { DevUser, Test, WhippetApi, WorkspaceDetail, WorkspacePermissions } from './types';

const TestWorkspace = lazy(() => import('./TestWorkspace').then(({ TestWorkspace }) => ({ default: TestWorkspace })));
const WorkspaceConversation = lazy(() => import('./WorkspaceConversation').then(({ WorkspaceConversation }) => ({ default: WorkspaceConversation })));
const SiteManagement = lazy(() => import('./SiteManagement').then(({ SiteManagement }) => ({ default: SiteManagement })));
const WorkspaceMembers = lazy(() => import('./UserAccess').then(({ WorkspaceMembers }) => ({ default: WorkspaceMembers })));
const ModuleCatalog = lazy(() => import('./ModuleCatalog').then(({ ModuleCatalog }) => ({ default: ModuleCatalog })));
const ArchivedTests = lazy(() => import('./ArchivedTests').then(({ ArchivedTests }) => ({ default: ArchivedTests })));
const ArchivedTestDetail = lazy(() => import('./ArchivedTests').then(({ ArchivedTestDetail }) => ({ default: ArchivedTestDetail })));

interface AppProps {
  api: WhippetApi;
  apiBase: string;
}

interface EditingGuard {
  onDirtyChange: (dirty: boolean) => void;
  confirmNavigation: () => boolean;
}

type Surface = 'overview' | 'tests' | 'settings' | 'catalog' | 'members' | 'archive';
type NavigationSurface = Exclude<Surface, 'tests' | 'settings'>;

const currentHref = () => location.pathname + location.search;
/** 清除目前位置，避免下一個登入身分沿用上一位的畫面。 */
function forgetLocation() {
  history.replaceState({ ...history.state, whippet: undefined }, '', workspaceHref(location.pathname, location.search));
}

export function App({ api, apiBase }: AppProps) {
  const [user, setUser] = useState<DevUser | null>();
  const [identity, setIdentity] = useState<string>(DEFAULT_DEV_USER);
  const [loggingIn, setLoggingIn] = useState(false);
  const [loggingOut, setLoggingOut] = useState(false);
  const [loginError, setLoginError] = useState<string>();
  const [adminKeyInput, setAdminKeyInput] = useState('');
  const loginLock = useRef(false);
  const draftDirty = useRef(false);
  const settingsDirty = useRef(false);
  const onDirtyChange = useCallback((dirty: boolean) => { draftDirty.current = dirty; }, []);
  const onSettingsDirtyChange = useCallback((dirty: boolean) => { settingsDirty.current = dirty; }, []);
  // AI 任務在背景進行，離開不需要確認；只有「真的會遺失的內容」才詢問：
  // 未儲存的手動腳本、尚未送達的請求、未保存的帳密。未送出的訊息會自動保留為草稿。
  const confirmTestNavigation = useCallback(() => !draftDirty.current || window.confirm('有未儲存的腳本修改或尚未送達的操作。確定離開？未儲存的內容會遺失；AI 任務與已送出的請求會在背景繼續。'), []);
  const confirmNavigation = useCallback(() => (!draftDirty.current && !settingsDirty.current) || window.confirm('有未儲存的腳本修改、帳密或尚未送達的操作。確定離開？未儲存的內容會遺失；AI 任務與已送出的請求會在背景繼續。'), []);

  useEffect(() => {
    const controller = new AbortController();
    void api.getMe(controller.signal).then((current) => {
      if (!controller.signal.aborted) setUser(current);
    }, (cause) => {
      if (controller.signal.aborted) return;
      setUser(null);
      if (!(cause instanceof ApiError && cause.status === 401)) setLoginError(errorMessage(cause));
    });
    return () => controller.abort();
  }, [api]);

  async function login() {
    if (loginLock.current) return;
    loginLock.current = true;
    setLoggingIn(true);
    setLoginError(undefined);
    api.setAdminToken(adminKeyInput);
    try { setUser(await api.login(identity)); setAdminKeyInput(''); }
    catch (error) {
      setLoginError(error instanceof ApiError && error.status === 401 ? '請確認管理金鑰後再登入。' : errorMessage(error));
    }
    finally { api.setAdminToken(''); setLoggingIn(false); loginLock.current = false; }
  }

  const sessionChanged = useCallback(() => {
    forgetLocation();
    setUser(null);
    setIdentity(DEFAULT_DEV_USER);
    setLoginError('登入身分已變更或過期。請重新選擇開發身分登入。');
  }, []);
  const updateUser = useCallback((current: DevUser) => {
    setUser((previous) => previous?.id === current.id ? current : previous);
  }, []);

  async function logout() {
    if (!confirmNavigation()) return;
    forgetLocation();
    setUser(null);
    setIdentity(DEFAULT_DEV_USER);
    setAdminKeyInput('');
    api.setAdminToken('');
    setLoginError(undefined);
    setLoggingOut(true);
    try { await api.logout(); }
    catch (error) { setLoginError(`登出請求未確認：${errorMessage(error)} 請關閉此分頁並確認 Server session 已失效。`); }
    finally { setLoggingOut(false); }
  }

  return (
    <>
      <a className="skip-link" href="#main">跳至主要內容</a>
      {user === undefined ? <main id="main" tabIndex={-1}><Loading text="正在確認登入狀態…" /></main> : !user ? (
        <main id="main" className="login-layout">
          <section className="login-brand" aria-hidden="true">
            <img className="login-illustration" src={whippetIllustration} width={640} height={640} alt="" />
            <strong>Whippet</strong>
            <span>自動化測試工作台</span>
          </section>
          <section className="login-panel" aria-labelledby="login-title">
            <h1 id="login-title">登入 Whippet</h1>
            <p>用對話建立測試案例，核對測試步驟與驗證結果後，再確認發佈。</p>
            <form className="login-form" onSubmit={(event) => { event.preventDefault(); void login(); }}>
              <div className="settings-field">
                <label htmlFor="dev-identity">開發身分</label>
                <select id="dev-identity" className="text-input" value={identity} disabled={loggingIn || loggingOut} onChange={(event) => setIdentity(event.target.value)}>
                  {DEV_IDENTITIES.map(({ id, name }) => <option key={id} value={id}>{name}</option>)}
                </select>
              </div>
              <label className="settings-field">管理金鑰（環境要求時才需填寫）
                <input className="text-input" id="login-key" type="password" aria-describedby={loginError ? "login-error" : undefined} value={adminKeyInput} onChange={(event) => setAdminKeyInput(event.target.value)} autoComplete="off" spellCheck={false} disabled={loggingIn || loggingOut} />
              </label>
              <button type="submit" className="button primary login-button" disabled={loggingIn || loggingOut}>
                {loggingOut ? '登出中…' : loggingIn ? '登入中…' : '登入'}<ArrowRightIcon />
              </button>
            </form>
            {loginError ? <div id="login-error"><Notice message={loginError} /><a href="#login-key">檢查管理金鑰</a> · <a href="#dev-identity">檢查開發身分</a></div> : null}
            <p className="fine-print">開發身分供開發與驗收使用。</p>
          </section>
        </main>
      ) : <WorkspaceView key={user.id} api={api} apiBase={apiBase} user={user} onUserUpdated={updateUser} onSessionChanged={sessionChanged}
        onLogout={() => { void logout(); }} onDirtyChange={onDirtyChange} confirmNavigation={confirmNavigation} onSettingsDirtyChange={onSettingsDirtyChange} confirmTestNavigation={confirmTestNavigation} />}
    </>
  );
}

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

function WorkspaceView({ api, apiBase, user, onLogout, onUserUpdated, onSessionChanged, onDirtyChange, confirmNavigation, onSettingsDirtyChange, confirmTestNavigation }: ViewProps) {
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
        throw new ApiError('全站角色已變更，請重新載入工作區權限。', 'WORKSPACE_ACCESS_CHANGED');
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
    message={workspace ? `工作區清單更新暫時失敗，將自動重試。${workspaces.error}` : workspaces.error} /> : null;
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
    if (!same && setupDirty.current && !window.confirm('切換設定對話會放棄尚未送出的工作區帳密內容，確定繼續？')) return;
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
    <SurfaceBoundary loadingText="正在開啟全站管理…" confirmReload={confirmNavigation}>
      <SiteManagement rail={rail} api={api} apiBase={apiBase} user={user} route={siteRoute} workspaces={workspaces}
        onNavigate={navigateSiteManagement} onLogout={onLogout} onCreated={addWorkspace} onAccessChanged={refreshAccess}
        onOpenWorkspace={(id) => { setSelectedId(id); setSelectedTestId(undefined); setSurface('overview'); navigateSiteManagement(); }} />
    </SurfaceBoundary>
  </main>;

  const setupView = canShowSetup ? <div className="workspace-setup-view" hidden={visibleSurface !== 'settings'} data-surface="workspace">
    <SurfaceBoundary key={setupTarget} loadingText="正在開啟工作區設定…" confirmReload={confirmNavigation}>
      <WorkspaceConversation api={api} apiBase={apiBase} active={visibleSurface === 'settings'} workspace={setupWorkspace}
        onReturn={() => setSurface(setupReturnSurface.current)} onDirtyChange={reportSetupGuard} onCreated={createdWorkspace} onWorkspaceUpdated={updateWorkspace} onRefreshList={workspaces.retry} />
    </SurfaceBoundary>
  </div> : null;
  const membersView = visibleSurface === 'members' && workspace ? <SurfaceBoundary key={workspace.id} loadingText="正在開啟工作區成員管理…" confirmReload={confirmNavigation}>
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
      <nav id="app-rail" className="rail" aria-label="導覽" onKeyDown={rail.onKeyDown}>
        <RailHead rail={rail} name="工作區" onHome={() => { openSurface('overview'); rail.close(); }} />
        {user.permissions.createWorkspace ? <button type="button" className="button rail-primary" aria-label="建立工作區" onClick={() => { openSetup(true); rail.close(); }}><PlusIcon /><span>建立工作區</span></button> : null}
        <div className="rail-foot">
          <RailTools user={user} onLogout={onLogout} panel={rail.tools}>
            {canOpenSiteManagement ? <div className="rail-tools-section">
              <button type="button" className="rail-link wide" onClick={openSiteManagement}><UsersIcon />全站管理</button>
            </div> : null}
          </RailTools>
        </div>
      </nav>
      <main id="main" className="main-pane" tabIndex={-1} inert={rail.open}>
        <RailBar rail={rail} name={user.name} />
        {workspaces.loading ? <Loading text="正在載入工作區…" /> : null}
        {workspaceNotice}
        {setupView}
        {visibleSurface === 'overview' && !workspaces.loading && !workspaces.error ? <EmptyState title="尚無可使用的工作區"
          text={user.permissions.createWorkspace ? '建立工作區後，指定驗測目的與網站範圍。' : '請聯絡工作區管理員協助加入。'}
          action={user.permissions.createWorkspace ? <button className="button primary" onClick={() => openSetup(true)}>建立工作區</button> : undefined} /> : null}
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

const surfaceTitles = { settings: '工作區設定', catalog: '共用步驟庫', members: '工作區成員管理', archive: '已封存測試' } as const;

interface BrowserProps extends Pick<AppProps, 'api' | 'apiBase'>, EditingGuard {
  user: DevUser; onLogout: () => void; workspace: WorkspaceDetail; workspaces: WorkspaceDetail[];
  overviewTitle: RefObject<HTMLHeadingElement | null>;
  switchWorkspace: (id: string) => void; openSetup: (create?: boolean) => void;
  surface: Surface; setSurface: (surface: Surface) => void; setupTarget?: string;
  selectedId?: string; setSelectedId: (id: string | undefined) => void;
  syncLocation: (whippet: object, route: WorkspaceRoute, replace: boolean) => void;
  confirmReload: () => boolean;
  workspaceNotice: ReactNode; administration: ReactNode; onOpenSurface: (surface: NavigationSurface) => void;
  onOpenSiteManagement?: () => void;
  rail: ReturnType<typeof useRailDrawer>;
  onBackgroundCompletion: (batch: BackgroundCompletion[]) => void;
  activityCheckpoints: WorkspaceActivityCheckpoints;
}

function TestBrowser({ workspace, workspaces, overviewTitle, api, apiBase, user, onLogout, switchWorkspace, openSetup, surface, setSurface, selectedId, setSelectedId, syncLocation, setupTarget, onDirtyChange, confirmNavigation, confirmReload, workspaceNotice, administration, onOpenSurface, onOpenSiteManagement, rail, activityCheckpoints, onBackgroundCompletion }: BrowserProps) {
  const { manageTests, manageSettings, manageMembers } = workspace.permissions;
  const loadTests = useCallback((signal: AbortSignal) => manageTests ? api.listTests(workspace.id, signal) : Promise.resolve([]), [api, workspace.id, manageTests]);
  const tests = useResource(loadTests, true);
  const [resumeSessionId, setResumeSessionId] = useState<string | undefined>(() => {
    const saved = history.state?.whippet;
    return saved?.userId === user.id && saved.workspaceId === workspace.id ? saved.sessionId : undefined;
  });
  const [archivedTest, setArchivedTest] = useState<Test>();
  const searchField = useRef<HTMLInputElement>(null);
  function showCases() {
    rail.toggle();
    requestAnimationFrame(() => searchField.current?.focus());
  }
  const focusSearch = useRef(() => {});
  focusSearch.current = () => {
    if (matchMedia('(max-width: 960px)').matches) rail.show();
    else if (rail.collapsed) rail.toggle();
    // 抽屜開啟後會先聚焦關閉按鈕，等它完成再移到搜尋。
    requestAnimationFrame(() => requestAnimationFrame(() => { searchField.current?.focus(); searchField.current?.select(); }));
  };
  useEffect(() => {
    if (!manageTests) return;
    function onKeyDown(event: KeyboardEvent) {
      if (event.key.toLowerCase() !== 'k' || !(event.metaKey || event.ctrlKey) || event.altKey || event.shiftKey || event.isComposing) return;
      if (document.querySelector('dialog[open]')) return;
      event.preventDefault();
      focusSearch.current();
    }
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [manageTests]);
  const [railRevision, setRailRevision] = useState(0);
  const [creating, setCreating] = useState(false);
  const [moduleForm, setModuleForm] = useState(false);
  const [moduleInput, setModuleInput] = useState({ slug: '', name: '', description: '' });
  const [createError, setCreateError] = useState<string>();
  const [autoEditId, setAutoEditId] = useState<string>();
  const [similarEdit, setSimilarEdit] = useState<{ testId: string; sessionId: string; content: string }>();
  const [testModes, setTestModes] = useState<Record<string, 'general' | 'editing'>>({});
  const [visibleConversationTestId, setVisibleConversationTestId] = useState<string>();
  const editorDirty = useRef(false);
  const creationPending = useRef(false);
  const reportEditorGuard = useCallback((guarded: boolean) => { editorDirty.current = guarded; onDirtyChange(guarded || creationPending.current); }, [onDirtyChange]);
  useEffect(() => {
    creationPending.current = creating;
    onDirtyChange(creating || editorDirty.current);
    function beforeUnload(event: BeforeUnloadEvent) { event.preventDefault(); event.returnValue = ''; }
    if (creating) window.addEventListener('beforeunload', beforeUnload);
    return () => window.removeEventListener('beforeunload', beforeUnload);
  }, [creating, onDirtyChange]);
  useEffect(() => () => onDirtyChange(false), [onDirtyChange]);
  const createLock = useRef(false);
  const createController = useRef<AbortController | null>(null);
  useEffect(() => () => createController.current?.abort(), []);
  const [overrides, setOverrides] = useState<Record<string, Test | null>>({});
  const allTests = useMemo(() => manageTests ? [...new Map<string, Test | null>([
    ...(tests.data ?? []).map((test) => [test.id, test] as const),
    ...Object.entries(overrides),
  ]).values()].filter((test) => test !== null) : [], [tests.data, overrides, manageTests]);
  const selected = allTests.find((item) => item.id === selectedId);
  useEffect(() => {
    if (surface === 'tests' && tests.loading && !selected) return;
    const whippet = { userId: user.id, workspaceId: workspace.id,
      reviewSession: history.state?.whippet?.reviewSession === selected?.activeEditingSession?.id ? selected?.activeEditingSession?.id : undefined,
      sessionId: surface === 'tests' && selected && visibleConversationTestId === selected.id ? selected.activeEditingSession?.id : undefined,
      testId: surface === 'tests' ? selected?.id : undefined,
      setup: surface === 'settings' && setupTarget !== 'create' ? setupTarget : undefined };
    const missing = surface === 'tests' && !selected;
    syncLocation(whippet, { workspaceId: workspace.id, testId: whippet.testId,
      view: surface === 'overview' || missing || (surface === 'settings' && !whippet.setup) ? undefined : surface }, missing);
  }, [syncLocation, surface, selected?.id, selected?.activeEditingSession?.id, visibleConversationTestId, setupTarget, tests.loading, user.id, workspace.id]);
  const showOverview = surface === 'overview' || (surface === 'tests' && !selected && !tests.loading);
  const missingTest = surface === 'tests' && Boolean(selectedId) && !selected && !tests.loading && !tests.error;
  const workspaceTags = useMemo(() => {
    const set = new Set<string>();
    for (const item of allTests) {
      for (const tag of item.tags) set.add(tag);
    }
    return [...set];
  }, [allTests]);
  const updateTest = useCallback((test: Test) => {
    setOverrides((current) => current[test.id] === null ? current : { ...current, [test.id]: test.archived ? null : test });
  }, []);
  const removeTest = useCallback((id: string) => {
    setOverrides((current) => ({ ...current, [id]: null }));
    setSelectedId(undefined);
    setAutoEditId(undefined);
    setSurface('overview');
  }, [setSurface]);
  const onArchive = useCallback((test: Test) => {
    setOverrides((current) => ({ ...current, [test.id]: null }));
    setSelectedId(undefined);
    setAutoEditId(undefined);
    setArchivedTest({ ...test, archived: true });
    setSurface('archive');
  }, [setSurface]);
  const selectedTestId = selected?.id;
  const viewedTestId = surface === 'tests' ? selectedTestId : undefined;
  const viewedAuthorTestId = viewedTestId && (viewedTestId === visibleConversationTestId || !selected?.activeEditingSession) ? viewedTestId : undefined;
  const { activity, running, unread, initializing, permission, enableNotifications, runsByTest, error: activityError, formalRevision } = useActivity(
    api, workspace.id, allTests, { testId: viewedTestId, authorTestId: viewedAuthorTestId }, user.id, manageTests, activityCheckpoints, onBackgroundCompletion,
  );
  const pageTitle = surface === 'tests' ? selected?.name : surface === 'overview' ? undefined : surfaceTitles[surface];
  useEffect(() => {
    document.title = `${running ? '● ' : ''}${unread ? `(${unread}) ` : ''}${pageTitle ? `${pageTitle} · ` : ''}${workspace.name} · Whippet`;
    return () => { document.title = 'Whippet · 測試工作台'; };
  }, [running, unread, pageTitle, workspace.name]);
  const reportConversationVisibility = useCallback((visible: boolean) => {
    if (visible) setResumeSessionId(undefined);
    setVisibleConversationTestId(visible ? selectedTestId : undefined);
  }, [selectedTestId]);
  // Session closure effects depend on this callback; keep its identity stable
  // across Test refreshes so switching to general mode cannot trigger a retry loop.
  const handleModeChange = useCallback((mode: 'general' | 'editing') => {
    if (!selectedTestId) return;
    setTestModes((current) => current[selectedTestId] === mode ? current : { ...current, [selectedTestId]: mode });
  }, [selectedTestId]);

  function openCreatedTest(test: Test, edit = true) {
    setSimilarEdit(undefined);
    setModuleForm(false); setModuleInput({ slug: '', name: '', description: '' });
    updateTest(test); setSelectedId(test.id); setAutoEditId(edit ? test.id : undefined);
    setTestModes((current) => ({ ...current, [test.id]: edit ? 'editing' : 'general' }));
    setRailRevision(value => value + 1); setSurface('tests'); rail.close();
  }

  function openSimilarTest(test: Test, content: string) {
    const session = test.activeEditingSession;
    if (!session || test.workspaceId !== workspace.id) throw new ApiError('相似測試不在目前的工作區或編輯週期。', 'INVALID_RESPONSE');
    openCreatedTest(test);
    setSimilarEdit({ testId: test.id, sessionId: session.id, content });
  }

  async function createTest(kind: 'module' | 'usecase' = 'usecase') {
    if (!manageTests || createLock.current || !confirmNavigation()) return;
    createLock.current = true; setCreating(true); setCreateError(undefined);
    const controller = new AbortController(); createController.current = controller;
    try {
      const test = await api.createTest(workspace.id, kind === 'module' ? { kind, ...moduleInput } : { kind }, controller.signal);
      if (controller.signal.aborted) return;
      openCreatedTest(test);
    } catch (cause) { if (!controller.signal.aborted) setCreateError(`${errorMessage(cause)} 若結果不明，請先重新載入列表確認是否已建立，避免重複新增。`); }
    finally { if (!controller.signal.aborted) setCreating(false); createLock.current = false; }
  }
  function pick(test: Test) {
    if (!manageTests) return;
    if (surface === 'tests' && selected?.id === test.id) { rail.close(); return; }
    if (!confirmNavigation()) return;
    setSimilarEdit(undefined);
    const info = activity[test.id];
    const hasActiveConversation = !test.publishedVersionId && Boolean(test.activeEditingSession || info?.running);
    if (hasActiveConversation && info?.running && test.activeEditingSession) {
      setTestModes((current) => ({ ...current, [test.id]: 'editing' }));
    }
    setSelectedId(test.id);
    setAutoEditId(hasActiveConversation && testModes[test.id] !== 'general' ? test.id : undefined);
    setSurface('tests'); rail.close();
  }

  function openRailSurface(next: NavigationSurface) {
    if (next === 'archive') setArchivedTest(undefined);
    onOpenSurface(next);
    rail.close();
  }

  const selectedInfo = selected ? activity[selected.id] : undefined;
  const selectedPreferredMode = selected?.publishedVersionId ? 'general' : selected
    ? (selectedInfo?.running && selected.activeEditingSession
      ? 'editing'
      : testModes[selected.id] ?? (selected.activeEditingSession ? 'editing' : undefined))
    : undefined;
  const shouldInitialEdit = Boolean(
    selected && !selected.publishedVersionId && (
      autoEditId === selected.id ||
      selectedPreferredMode === 'editing' ||
      (selected.activeEditingSession && selectedPreferredMode !== 'general')
    )
  );

  return (
    <AppFrame className={rail.shell}>
      {rail.open ? <div className="rail-backdrop" aria-hidden="true" onClick={rail.close} /> : null}
      <nav id="app-rail" className="rail" aria-label="工作區與測試" onKeyDown={rail.onKeyDown}>
        <RailHead rail={rail} closeLabel="關閉測試選單" name={workspace.name} onHome={() => openRailSurface('overview')} />
        {manageTests && <div className="rail-shortcuts">
          <button tabIndex={0} className="rail-link" aria-label="測試案例" aria-current={surface === 'tests' ? 'page' : undefined}
            onClick={showCases}><ReportIcon /><span>測試案例</span></button>
          <button tabIndex={0} className="rail-link" aria-label="共用步驟庫" aria-current={surface === 'catalog' ? 'page' : undefined} onClick={() => openRailSurface('catalog')}><BookIcon /><span>共用步驟庫</span></button>
          <button tabIndex={0} className="rail-link" aria-label="已封存測試" aria-current={surface === 'archive' ? 'page' : undefined} onClick={() => openRailSurface('archive')}><ArchiveIcon /><span>已封存測試</span></button>
        </div>}
        {manageTests ? <TestRail key={railRevision} field={searchField} tests={allTests} tags={workspaceTags} activity={activity} initializing={initializing} activityError={activityError}
          selectedId={viewedTestId} creating={creating} loading={tests.loading} error={tests.error}
          onPick={pick} onRefresh={() => { if (confirmNavigation()) tests.retry(); }}>
          {createError && !showOverview && surface !== 'catalog' ? <Notice message={createError} /> : null}
        </TestRail> : null}
        <div className="rail-foot">
          <RailTools user={user} onLogout={onLogout} panel={rail.tools}>
            <div className="rail-tools-section rail-workspace-switch" role="group" aria-label="切換工作區">
              <p>切換工作區</p>
              <ul>{workspaces.map((item) => <li key={item.id}>
                <button type="button" className="rail-link wide rail-workspace-option" aria-current={item.id === workspace.id ? 'true' : undefined} title={item.name} onClick={() => switchWorkspace(item.id)}>
                  <span>{item.name}</span>{item.id === workspace.id ? <CheckIcon /> : null}
                </button>
              </li>)}</ul>
            </div>
            {manageTests ? <div className="rail-tools-section" role="group" aria-label="測試資產">
              <p>測試資產</p>
              <button type="button" className="rail-link wide" aria-current={surface === 'catalog' ? 'page' : undefined} onClick={() => openRailSurface('catalog')}><BookIcon />共用步驟庫</button>
              <button type="button" className="rail-link wide" aria-current={surface === 'archive' ? 'page' : undefined} onClick={() => openRailSurface('archive')}><ArchiveIcon />已封存測試</button>
            </div> : null}
            {manageSettings || manageMembers || onOpenSiteManagement || user.permissions.createWorkspace ? <div className="rail-tools-section" role="group" aria-label="管理">
              <p>管理</p>
              {manageSettings ? <button type="button" className="rail-link wide" aria-current={surface === 'settings' && setupTarget !== 'create' ? 'page' : undefined} onClick={() => { openSetup(); rail.close(); }}><GearIcon />工作區設定</button> : null}
              {manageMembers ? <button type="button" className="rail-link wide" aria-current={surface === 'members' ? 'page' : undefined} onClick={() => openRailSurface('members')}><UsersIcon />工作區成員管理</button> : null}
              {onOpenSiteManagement ? <button type="button" className="rail-link wide" onClick={onOpenSiteManagement}><UsersIcon />全站管理</button> : null}
              {user.permissions.createWorkspace ? <button type="button" className="rail-link wide" onClick={() => { openSetup(true); rail.close(); }}><PlusIcon /><span>建立工作區</span></button> : null}
            </div> : null}
            {permission === 'default' || permission === 'granted' ? <div className="rail-tools-section">
              <p>個人</p>
              {permission === 'default' ? <button type="button" className="rail-link wide" onClick={() => { void enableNotifications(); }}><BellIcon />啟用瀏覽器通知</button>
                : <p className="rail-note"><BellIcon />瀏覽器通知已開啟</p>}
            </div> : null}
          </RailTools>
          <p className="rail-activity" aria-live="polite">
            {running ? <span>{running} 項進行中</span> : null}
            {unread ? <span className="rail-new-results">{unread} 項新結果</span> : null}
          </p>
          {manageTests ? <button type="button" className="button rail-primary" aria-label={creating ? '建立中…' : '新增測試'} disabled={creating} onClick={() => { void createTest(); }}><PlusIcon /><span>{creating ? '建立中…' : '新增測試'}</span></button> : null}
        </div>
      </nav>
      <main id="main" className="main-pane" tabIndex={-1} inert={rail.open}>
        <RailBar rail={rail} name={workspace.name} unread={unread} onHome={() => openRailSurface('overview')} />
        {workspaceNotice}
        {administration}
        {missingTest ? <Notice message="找不到這項測試。它可能已封存、刪除，或不在這個工作區。請從測試列表重新選擇。" /> : null}
        {showOverview ? <WorkspaceOverview
          workspace={workspace}
          titleRef={overviewTitle}
          tests={allTests}
          testsLoading={tests.loading}
          testsError={tests.error}
          onRefreshTests={tests.retry}
          api={api}
          formalRevision={formalRevision}
          activityError={activityError}
          apiBase={apiBase}
          creating={creating}
          createError={createError}
          onCreate={manageTests ? () => { void createTest(); } : undefined}
          onSettings={manageSettings ? () => openSetup() : undefined}
          onOpenTest={pick}
        /> : null}
        {manageTests && surface === 'catalog' ? <SurfaceBoundary loadingText="正在開啟共用步驟庫…" confirmReload={confirmReload}>
          <ModuleCatalog api={api} workspaceId={workspace.id}>
            <button className="button secondary" disabled={creating} aria-expanded={moduleForm} onClick={() => setModuleForm(value => !value)}>手動建立共用步驟</button>
            {moduleForm ? <form className="module-create" onSubmit={event => { event.preventDefault(); void createTest('module'); }}>
              <p>建立共用步驟草稿，尚未驗證或發佈。</p>
              <label htmlFor="new-module-slug">slug（不可修改）</label>
              <input id="new-module-slug" required pattern="[a-z][a-z0-9\-]{0,63}" maxLength={64} value={moduleInput.slug} disabled={creating} onChange={event => setModuleInput({ ...moduleInput, slug: event.target.value })} />
              <label htmlFor="new-module-name">名稱</label>
              <input id="new-module-name" required value={moduleInput.name} disabled={creating} onChange={event => setModuleInput({ ...moduleInput, name: event.target.value })} />
              <label htmlFor="new-module-description">說明</label>
              <textarea id="new-module-description" value={moduleInput.description} disabled={creating} onChange={event => setModuleInput({ ...moduleInput, description: event.target.value })} />
              <p>slug 使用小寫英文字母開頭，可含數字與連字號，工作區內不可重複。</p>
              <button className="button secondary" disabled={creating || !moduleInput.name.trim()} type="submit">{creating ? '建立中…' : '建立共用步驟草稿'}</button>
              <button className="button secondary" disabled={creating} type="button" onClick={() => setModuleForm(false)}>取消</button>
            </form> : null}
            {createError ? <Notice message={createError} /> : null}
          </ModuleCatalog>
        </SurfaceBoundary> : null}
        {manageTests && surface === 'archive' ? <SurfaceBoundary key={archivedTest?.id} loadingText="正在開啟已封存測試…" confirmReload={confirmReload}>
          {archivedTest ? <ArchivedTestDetail api={api} apiBase={apiBase} archivedTest={archivedTest} onReturn={() => setArchivedTest(undefined)} />
            : <ArchivedTests api={api} workspace={workspace} onOpenTest={setArchivedTest} />}
        </SurfaceBoundary> : null}
        {manageTests && surface === 'tests' && selected ? <SurfaceBoundary key={selected.id} loadingText="正在開啟測試…" confirmReload={confirmReload}>
            <TestWorkspace
              testId={selected.id}
              api={api}
              apiBase={apiBase}
              onDirtyChange={reportEditorGuard}
              confirmReload={confirmReload}
              onTestUpdated={updateTest}
              onTestRemoved={removeTest}
              onArchived={onArchive}
              onTestCreated={(test) => openCreatedTest(test, Boolean(test.activeEditingSession))}
              onEditSimilarTest={openSimilarTest}
              settingsRefresh={0}
              initialEditing={shouldInitialEdit}
              resumeSessionId={resumeSessionId}
              editHandoff={similarEdit?.testId === selected.id ? similarEdit : undefined}
              preferredMode={selectedPreferredMode}
              onModeChange={handleModeChange}
              onConversationVisibilityChange={reportConversationVisibility}
              unreadAuthor={selectedInfo?.unreadAuthor}
              activityRuns={runsByTest[selected.id]}
              tags={selected.tags}
              workspaceTags={workspaceTags}
              capabilities={workspace.capabilities}
            />
        </SurfaceBoundary> : null}
      </main>
    </AppFrame>
  );
}
