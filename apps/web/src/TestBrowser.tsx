import { defaultName, t, useLocale } from './i18n';
import { lazy, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { ReactNode, RefObject } from 'react';
import { AppFrame } from '@agent-gateway/ui';
import { useActivity } from './activity';
import type { BackgroundCompletion, WorkspaceActivityCheckpoints } from './activity';
import { ApiError, errorMessage } from './api';
import type { AppProps, EditingGuard } from './App';
import { Notice, SurfaceBoundary } from './components';
import { useResource } from './hooks';
import { ArchiveIcon, BellIcon, BookIcon, CheckIcon, GearIcon, PlusIcon, ReportIcon, UsersIcon } from './icons';
import type { WorkspaceRoute } from './navigation';
import { RailBar, RailHead, RailTools } from './Rail';
import type { useRailDrawer } from './Rail';
import { TestRail } from './TestRail';
import type { DevUser, Test, WorkspaceDetail } from './types';
import { WorkspaceOverview } from './WorkspaceOverview';

const loadTestWorkspace = () => import('./TestWorkspace');
const TestWorkspace = lazy(() => loadTestWorkspace().then(({ TestWorkspace }) => ({ default: TestWorkspace })));
const ModuleCatalog = lazy(() => import('./ModuleCatalog').then(({ ModuleCatalog }) => ({ default: ModuleCatalog })));
const ArchivedTests = lazy(() => import('./ArchivedTests').then(({ ArchivedTests }) => ({ default: ArchivedTests })));
const ArchivedTestDetail = lazy(() => import('./ArchivedTests').then(({ ArchivedTestDetail }) => ({ default: ArchivedTestDetail })));

export type Surface = 'overview' | 'tests' | 'settings' | 'catalog' | 'members' | 'archive';
export type NavigationSurface = Exclude<Surface, 'tests' | 'settings'>;

const surfaceTitles = { get settings() { return t('shell.workspaceSettings'); }, get catalog() { return t('shell.sharedSteps'); }, get members() { return t('shell.workspaceMembers'); }, get archive() { return t('shell.archivedTests'); } } as const;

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

/** 單一工作區：側欄、測試清單與目前開啟的畫面。 */
export function TestBrowser({ workspace, workspaces, overviewTitle, api, apiBase, user, onLogout, switchWorkspace, openSetup, surface, setSurface, selectedId, setSelectedId, syncLocation, setupTarget, onDirtyChange, confirmNavigation, confirmReload, workspaceNotice, administration, onOpenSurface, onOpenSiteManagement, rail, activityCheckpoints, onBackgroundCompletion }: BrowserProps) {
  const { manageTests, manageSettings, manageMembers } = workspace.permissions;
  const loadTests = useCallback((signal: AbortSignal) => manageTests ? api.listTests(workspace.id, signal) : Promise.resolve([]), [api, workspace.id, manageTests]);
  const tests = useResource(loadTests, true);
  const [resumeSessionId, setResumeSessionId] = useState<string | undefined>(() => {
    const saved = history.state?.whippet;
    return saved?.userId === user.id && saved.workspaceId === workspace.id ? saved.sessionId : undefined;
  });
  const [archivedTest, setArchivedTest] = useState<Test>();
  // Fetch the test screens while idle, so opening the first test does not wait for code.
  useEffect(() => {
    if (!manageTests) return;
    const prefetch = () => { void loadTestWorkspace().then(({ loadDraftEditor }) => loadDraftEditor()).catch(() => undefined); };
    if (!window.requestIdleCallback) { const timer = setTimeout(prefetch, 1_500); return () => clearTimeout(timer); }
    const idle = window.requestIdleCallback(prefetch, { timeout: 4_000 });
    return () => window.cancelIdleCallback(idle);
  }, [manageTests]);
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
  const testsById = useMemo(() => new Map(allTests.map((test) => [test.id, test])), [allTests]);
  const selected = selectedId ? testsById.get(selectedId) : undefined;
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
  const language = useLocale();
  const pageTitle = surface === 'tests' ? selected?.name : surface === 'overview' ? undefined : surfaceTitles[surface];
  useEffect(() => {
    document.title = `${running ? '● ' : ''}${unread ? `(${unread}) ` : ''}${pageTitle ? `${pageTitle} · ` : ''}${workspace.name} · Whippet`;
    return () => { document.title = t('shell.whippetTestingWorkbench'); };
  }, [running, unread, pageTitle, workspace.name, language]);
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
    if (!session || test.workspaceId !== workspace.id) throw new ApiError(t('shell.theSimilarTestIsNotIn'), 'INVALID_RESPONSE');
    openCreatedTest(test);
    setSimilarEdit({ testId: test.id, sessionId: session.id, content });
  }

  async function createTest(kind: 'module' | 'usecase' = 'usecase') {
    if (!manageTests || createLock.current || !confirmNavigation()) return;
    createLock.current = true; setCreating(true); setCreateError(undefined);
    const controller = new AbortController(); createController.current = controller;
    try {
      const test = await api.createTest(workspace.id, { name: defaultName(t('shell.untitledTest')), kind, ...(kind === 'module' ? moduleInput : {}) }, controller.signal);
      if (controller.signal.aborted) return;
      openCreatedTest(test);
    } catch (cause) { if (!controller.signal.aborted) setCreateError(t('shell.ifYouAreNotSureOf', { errorMessage: errorMessage(cause) })); }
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
      <nav id="app-rail" className="rail" aria-label={t('shell.workspacesAndTests')} onKeyDown={rail.onKeyDown}>
        <RailHead rail={rail} current={showOverview} closeLabel={t('shell.closeTestMenu')} name={workspace.name} onHome={() => openRailSurface('overview')} />
        {manageTests && <div className="rail-shortcuts">
          <button tabIndex={0} className="rail-link" aria-label={t('shell.tests2')} aria-current={surface === 'tests' && !showOverview ? 'page' : undefined}
            onClick={showCases}><ReportIcon /><span>{t('shell.tests2')}</span></button>
          <button tabIndex={0} className="rail-link" aria-label={t('shell.sharedSteps')} aria-current={surface === 'catalog' ? 'page' : undefined} onClick={() => openRailSurface('catalog')}><BookIcon /><span>{t('shell.sharedSteps')}</span></button>
          <button tabIndex={0} className="rail-link" aria-label={t('shell.archivedTests')} aria-current={surface === 'archive' ? 'page' : undefined} onClick={() => openRailSurface('archive')}><ArchiveIcon /><span>{t('shell.archivedTests')}</span></button>
        </div>}
        {manageTests ? <TestRail key={railRevision} field={searchField} tests={allTests} tags={workspaceTags} activity={activity} initializing={initializing} activityError={activityError}
          selectedId={viewedTestId} creating={creating} loading={tests.loading} error={tests.error}
          onPick={pick} onRefresh={() => { if (confirmNavigation()) tests.retry(); }}>
          {createError && !showOverview && surface !== 'catalog' ? <Notice message={createError} /> : null}
        </TestRail> : null}
        <div className="rail-foot">
          <RailTools user={user} onLogout={onLogout} panel={rail.tools}>
            <div className="rail-tools-section rail-workspace-switch" role="group" aria-label={t('shell.switchWorkspace')}>
              <p>{t('shell.switchWorkspace')}</p>
              <ul>{workspaces.map((item) => <li key={item.id}>
                <button type="button" className="rail-link wide rail-workspace-option" aria-current={item.id === workspace.id ? 'true' : undefined} title={item.name} onClick={() => switchWorkspace(item.id)}>
                  <span>{item.name}</span>{item.id === workspace.id ? <CheckIcon /> : null}
                </button>
              </li>)}</ul>
            </div>
            {manageTests ? <div className="rail-tools-section" role="group" aria-label={t('shell.testAssets')}>
              <p>{t('shell.testAssets')}</p>
              <button type="button" className="rail-link wide" aria-current={surface === 'catalog' ? 'page' : undefined} onClick={() => openRailSurface('catalog')}><BookIcon />{t('shell.sharedSteps')}</button>
              <button type="button" className="rail-link wide" aria-current={surface === 'archive' ? 'page' : undefined} onClick={() => openRailSurface('archive')}><ArchiveIcon />{t('shell.archivedTests')}</button>
            </div> : null}
            {manageSettings || manageMembers || onOpenSiteManagement || user.permissions.createWorkspace ? <div className="rail-tools-section" role="group" aria-label={t('shell.manage')}>
              <p>{t('shell.manage')}</p>
              {manageSettings ? <button type="button" className="rail-link wide" aria-current={surface === 'settings' && setupTarget !== 'create' ? 'page' : undefined} onClick={() => { openSetup(); rail.close(); }}><GearIcon />{t('shell.workspaceSettings')}</button> : null}
              {manageMembers ? <button type="button" className="rail-link wide" aria-current={surface === 'members' ? 'page' : undefined} onClick={() => openRailSurface('members')}><UsersIcon />{t('shell.workspaceMembers')}</button> : null}
              {onOpenSiteManagement ? <button type="button" className="rail-link wide" onClick={onOpenSiteManagement}><UsersIcon />{t('shell.siteAdmin')}</button> : null}
              {user.permissions.createWorkspace ? <button type="button" className="rail-link wide" onClick={() => { openSetup(true); rail.close(); }}><PlusIcon /><span>{t('common.createWorkspace')}</span></button> : null}
            </div> : null}
            {permission === 'default' || permission === 'granted' ? <div className="rail-tools-section">
              <p>{t('shell.personal')}</p>
              {permission === 'default' ? <button type="button" className="rail-link wide" onClick={() => { void enableNotifications(); }}><BellIcon />{t('shell.turnOnBrowserNotifications')}</button>
                : <p className="rail-note"><BellIcon />{t('shell.browserNotificationsOn')}</p>}
            </div> : null}
          </RailTools>
          <p className="rail-activity" aria-live="polite">
            {running ? <span>{t('shell.inProgress', { running })}</span> : null}
            {unread ? <span className="rail-new-results">{t('shell.new2', { count: unread })}</span> : null}
          </p>
          {manageTests ? <button type="button" className="button rail-primary" aria-label={creating ? t('shell.creating') : t('shell.addTest')} disabled={creating} onClick={() => { void createTest(); }}><PlusIcon /><span>{creating ? t('shell.creating') : t('shell.addTest')}</span></button> : null}
        </div>
      </nav>
      <main id="main" className="main-pane" tabIndex={-1} inert={rail.open}>
        <RailBar rail={rail} name={workspace.name} unread={unread} onHome={() => openRailSurface('overview')} />
        {workspaceNotice}
        {administration}
        {missingTest ? <Notice message={t('shell.testNotFoundItMayBe')} /> : null}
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
        {manageTests && surface === 'catalog' ? <SurfaceBoundary loadingText={t('shell.openingSharedSteps')} confirmReload={confirmReload}>
          <ModuleCatalog api={api} workspaceId={workspace.id} testsById={testsById} onOpenTest={pick}
            action={<button className="button secondary" disabled={creating} aria-expanded={moduleForm} onClick={() => setModuleForm(value => !value)}>{t('shell.createSharedStepManually')}</button>}>
            {moduleForm ? <form className="module-create" onSubmit={event => { event.preventDefault(); void createTest('module'); }}>
              <p>{t('shell.createsASharedStepDraftIt')}</p>
              <label htmlFor="new-module-slug">{t('shell.slugCannotBeChanged')}</label>
              <input id="new-module-slug" required pattern="[a-z][a-z0-9\-]{0,63}" maxLength={64} value={moduleInput.slug} disabled={creating} onChange={event => setModuleInput({ ...moduleInput, slug: event.target.value })} />
              <label htmlFor="new-module-name">{t('common.name')}</label>
              <input id="new-module-name" required value={moduleInput.name} disabled={creating} onChange={event => setModuleInput({ ...moduleInput, name: event.target.value })} />
              <label htmlFor="new-module-description">{t('shell.description')}</label>
              <textarea id="new-module-description" value={moduleInput.description} disabled={creating} onChange={event => setModuleInput({ ...moduleInput, description: event.target.value })} />
              <p>{t('shell.startTheSlugWithALowercase')}</p>
              <button className="button secondary" disabled={creating || !moduleInput.name.trim()} type="submit">{creating ? t('shell.creating') : t('shell.createSharedStepDraft')}</button>
              <button className="button secondary" disabled={creating} type="button" onClick={() => setModuleForm(false)}>{t('common.cancel')}</button>
            </form> : null}
            {createError ? <Notice message={createError} /> : null}
          </ModuleCatalog>
        </SurfaceBoundary> : null}
        {manageTests && surface === 'archive' ? <SurfaceBoundary key={archivedTest?.id} loadingText={t('shell.openingArchivedTests')} confirmReload={confirmReload}>
          {archivedTest ? <ArchivedTestDetail api={api} apiBase={apiBase} archivedTest={archivedTest} onReturn={() => setArchivedTest(undefined)} />
            : <ArchivedTests api={api} workspace={workspace} onOpenTest={setArchivedTest} />}
        </SurfaceBoundary> : null}
        {manageTests && surface === 'tests' && selected ? <SurfaceBoundary key={selected.id} loadingText={t('shell.openingTest')} confirmReload={confirmReload}>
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
