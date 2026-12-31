import { defaultName, t } from './i18n';
import { useCallback, useEffect, useId, useRef, useState } from 'react';
import type { MouseEvent, ReactNode } from 'react';
import { siteManagementHref, siteRoleNames } from './access';
import type { SiteManagementRoute } from './access';
import { Loading, Notice } from './components';
import { useResource } from './hooks';
import { ExternalIcon, GearIcon, LogOutIcon, PanelIcon, PlusIcon, RefreshIcon, UsersIcon } from './icons';
import { SiteWorkspaceDetail } from './SiteWorkspaceDetail';
import { SiteUsers, WorkspaceMembers } from './UserAccess';
import { WorkspaceNameForm } from './WorkspaceNameForm';
import type { DevUser, ManagedWorkspaceApi, WhippetApi, WorkspaceDetail, WorkspaceManagementState } from './types';
import { RailBar, RailHead, RailTools, type Rail } from './Rail';
import { AdminHealth } from './AdminHealth';
import { ManagerList } from './ManagerList';
import { SiteAgentSources } from './SiteAgentSources';
import './access.css';

interface Props {
  rail: Rail;
  api: WhippetApi;
  apiBase: string;
  user: DevUser;
  route: SiteManagementRoute;
  workspaces: { data?: WorkspaceDetail[]; loading: boolean; error?: string; retry: () => void };
  onNavigate: (next?: SiteManagementRoute) => void;
  onLogout: () => void;
  onCreated: (workspace: WorkspaceDetail) => void;
  onAccessChanged: (user?: DevUser) => void;
  onOpenWorkspace: (id: string) => void;
}

const workspaceListRoute = { page: 'workspaces' } as const;
const rolesRoute = { page: 'roles' } as const;
function followLink(event: MouseEvent<HTMLAnchorElement>, navigate: () => void) {
  if (event.button !== 0 || event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return;
  event.preventDefault();
  navigate();
}

export function SiteManagement({ rail, api, apiBase, user, route, workspaces, onNavigate, onLogout, onCreated, onAccessChanged, onOpenWorkspace }: Props) {
  const { manageSiteWorkspaces: workspaceAccess, manageSiteRoles: rolesAccess, manageExecutionNodes: aiAccess } = user.permissions;
  const adminApi = api.adminWorkspaces;
  const aiRoute = { page: 'managers' } as const;
  const agentsRoute = { page: 'agents' } as const;
  const allowed = (route.page === 'managers') ? aiAccess : route.page === 'agents' ? workspaceAccess : route.page === 'roles' ? rolesAccess : workspaceAccess && (route.page !== 'create' || user.permissions.createWorkspace);
  let content: ReactNode;

  if (!allowed) {
    content = <section className="access-view"><ManagementHeading>{t('admin.couldNotOpenTheAdminPage')}</ManagementHeading>
      <Notice message={(route.page === 'managers') ? t('admin.managedManagersAreHandledByA') : route.page === 'roles' ? t('admin.siteRolesAreManagedByA')
        : route.page === 'create' && workspaceAccess ? t('admin.yourAccountCannotCreateWorkspaces') : t('admin.yourAccountDoesNotHaveSite')} />
    </section>;
  } else if (route.page === 'managers') {
    content = api.managers ? <><ManagerList api={api.managers} workspaces={workspaces.data ?? []} onAccessChanged={onAccessChanged} /><AdminHealth apiBase={apiBase} /></> : <Notice message={t('admin.couldNotLoadManagedManagers')} />;
  } else if (route.page === 'agents') {
    content = api.agents ? <SiteAgentSources api={api.agents} workspaces={workspaces.data ?? []} canManage={aiAccess} /> : <Notice message={t('admin.couldNotLoadAgentSources')} />;
  } else if (route.page === 'roles') {
    content = <SiteUsers api={api} user={user} onAccessChanged={onAccessChanged} />;
  } else if (route.page === 'create') {
    content = <section className="access-view">
      <ManagementHeading>{t('common.createWorkspace')}</ManagementHeading>
      <p>{t('admin.afterCreatingItAssignMembersThen')}</p>
      <WorkspaceNameForm action="create" onCancel={() => onNavigate(workspaceListRoute)} onAccessChanged={onAccessChanged} onSave={async (name, signal) => {
        const created = await api.createWorkspace(name || defaultName(t('common.untitledWorkspace')), signal);
        if (signal.aborted) return;
        onCreated(created);
        onNavigate({ page: 'members', workspaceId: created.id });
      }} />
    </section>;
  } else if (route.page === 'workspace') {
    const { workspaceId } = route;
    content = workspaceId ? <SiteWorkspaceDetail key={workspaceId} api={adminApi} workspaceId={workspaceId}
      onMembers={() => onNavigate({ page: 'members', workspaceId })} onOpenWorkspace={() => onOpenWorkspace(workspaceId)}
      onAccessChanged={onAccessChanged} /> : <section className="access-view"><ManagementHeading>{t('admin.workspaceDetails')}</ManagementHeading>
      <Notice message={t('admin.workspaceNotFound')} />
    </section>;
  } else if (route.page === 'members') {
    const { workspaceId } = route;
    content = <SiteWorkspaceMembers key={workspaceId} api={api} adminApi={adminApi} workspaceId={workspaceId} userId={user.id}
      onNavigate={onNavigate} onAccessChanged={onAccessChanged} />;
  } else {
    content = <SiteWorkspaceList api={adminApi} canCreate={user.permissions.createWorkspace} onNavigate={onNavigate} />;
  }

  const workspaceSection = route.page !== 'roles' && route.page !== 'managers' && route.page !== 'agents';
  const sectionLabel = workspaceSection ? t('admin.workspaces') : route.page === 'roles' ? t('admin.siteRoles') : route.page === 'agents' ? t('admin.agentSources') : t('admin.managedManagers');
  return <div className={rail.shell + ' admin-shell'}>
    {rail.open && <div className="rail-backdrop" aria-hidden="true" onClick={rail.close} />}
    <aside id="app-rail" className="rail" onKeyDown={rail.onKeyDown}>
      <RailHead rail={rail} name="Whippet" onHome={() => { rail.close(); onNavigate(); }} />
      <nav aria-label={t('admin.siteAdminNavigation')} className="admin-nav">
        {workspaceAccess && <a aria-label={t('admin.workspaces')} href={siteManagementHref(workspaceListRoute)} aria-current={workspaceSection ? route.page === 'workspaces' ? 'page' : 'location' : undefined}
          onClick={(event) => followLink(event, () => { rail.close(); onNavigate(workspaceListRoute); })}><PanelIcon /><span>{t('admin.workspaces')}</span></a>}
        {rolesAccess && <a aria-label={t('admin.siteRoles')} href={siteManagementHref(rolesRoute)} aria-current={route.page === 'roles' ? 'page' : undefined}
          onClick={(event) => followLink(event, () => { rail.close(); onNavigate(rolesRoute); })}><UsersIcon /><span>{t('admin.siteRoles')}</span></a>}
        {workspaceAccess && <a aria-label={t('admin.agentSources')} href={siteManagementHref(agentsRoute)} aria-current={route.page === 'agents' ? 'page' : undefined}
          onClick={(event) => followLink(event, () => { rail.close(); onNavigate(agentsRoute); })}><GearIcon /><span>{t('admin.agentSources')}</span></a>}
        {aiAccess && <a aria-label={t('admin.managedManagers')} href={siteManagementHref(aiRoute)} aria-current={(route.page === 'managers') ? 'location' : undefined}
          onClick={(event) => followLink(event, () => { rail.close(); onNavigate(aiRoute); })}><GearIcon /><span>{t('admin.managedManagers')}</span></a>}
      </nav>
      <a aria-label={t('admin.backToWorkbench')} className="admin-return" href={siteManagementHref()} onClick={(event) => followLink(event, () => { rail.close(); onNavigate(); })}><ExternalIcon /><span>{t('admin.backToWorkbench')}</span></a>
      <div className="rail-foot"><RailTools user={user} onLogout={onLogout} panel={rail.tools} /></div>
    </aside>
    <div className="admin-canvas" inert={rail.open}>
      <RailBar rail={rail} name={t('admin.siteAdmin') + sectionLabel}>
        <div className="admin-identity"><span>{user.name}{user.name !== siteRoleNames[user.role] && <small>{siteRoleNames[user.role]}</small>}</span>
          <button type="button" onClick={onLogout}><LogOutIcon />{t('admin.signOut')}</button></div>
      </RailBar>
      {content}
    </div>
  </div>;
}

function ManagementHeading({ children }: { children: ReactNode }) {
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => { heading.current?.focus(); }, [children]);
  return <h1 className="ds-title" ref={heading} tabIndex={-1}>{children}</h1>;
}

const stateLabels = { get all() { return t('admin.allStatuses'); }, get active() { return t('admin.active'); }, get archiving() { return t('admin.archiving'); }, get archived() { return t('common.archived'); } } satisfies Record<'all' | WorkspaceManagementState, string>;

function SiteWorkspaceList({ api, canCreate, onNavigate }: Pick<Props, 'onNavigate'> & {
  api: ManagedWorkspaceApi;
  canCreate: boolean;
}) {
  const createRoute = { page: 'create' } as const;
  const stateFilterId = useId();
  const [filter, setFilter] = useState<keyof typeof stateLabels>('all');
  const [cursors, setCursors] = useState<(string | null)[]>([null]);
  const after = cursors.at(-1) ?? null;
  const load = useCallback(async (signal: AbortSignal) => ({ ...await api.list(filter, after, signal), filter, after }), [api, filter, after]);
  const directory = useResource(load);
  const page = directory.data?.filter === filter && directory.data.after === after ? directory.data : undefined;
  const list = page?.items;
  const { error, retry } = directory;
  const loading = directory.loading || (!page && !error);
  const nextAfter = page?.nextAfter;

  return <section className="access-view">
    <header className="ds-head">
      <div><ManagementHeading>{t('admin.workspaces')}</ManagementHeading><p className="ds-lead">{t('admin.checkWorkspaceStatusAssignMembersAnd')}</p></div>
      <div className="ds-actions">
        <button type="button" className="button secondary" disabled={loading} onClick={retry}><RefreshIcon />{t('common.reload')}</button>
        {canCreate ? <a className="button primary" href={siteManagementHref(createRoute)} onClick={(event) => followLink(event, () => onNavigate(createRoute))}><PlusIcon />{t('common.createWorkspace')}</a> : null}
      </div>
    </header>
    <div className="admin-directory">
      <div className="admin-directory-tools">
        <div>
          <h2>{t('admin.workspaceList')}</h2>
          <span className="muted" role="status">{list ? t('admin.onThisPage', { count: list.length }) : null}</span>
        </div>
        <div className="settings-field access-search">
          <label htmlFor={stateFilterId}>{t('admin.workspaceStatus')}</label>
          <select id={stateFilterId} className="text-input" value={filter} onChange={(event) => {
            setFilter(event.target.value as keyof typeof stateLabels);
            setCursors([null]);
          }}>
            {Object.entries(stateLabels).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
          </select>
        </div>
      </div>
      {error ? <Notice message={error} retry={retry} /> : null}
      {loading && !list ? <Loading text={t('admin.loadingWorkspaces')} /> : null}
      {list?.length ? <ul className="access-list">
        {list.map((workspace) => {
          const workspaceRoute = { page: 'workspace', workspaceId: workspace.id } as const;
          const membersRoute = { page: 'members', workspaceId: workspace.id } as const;
          const state = workspace.management.state;
          return <li key={workspace.id}>
            <div className="access-person">
              <span className="admin-workspace-icon"><PanelIcon /></span><div className="access-person-label"><strong>{workspace.name}</strong><span className="identifier muted">{workspace.id}</span></div>
              <span className="ds-status" data-tone={state === 'archiving' ? 'warning' : state === 'archived' ? undefined : 'success'}>
                {stateLabels[state]}
              </span>
              {state === 'active' && workspace.lifecycle !== 'active' ? <span className="muted">{workspace.lifecycle === 'draft' ? t('admin.notSetUpYet') : t('common.toBeConfirmed')}</span> : null}
            </div>
            <div className="action-row site-workspace-actions">
              <a className="button secondary" href={siteManagementHref(workspaceRoute)}
                aria-label={t('admin.viewDetails', { name: workspace.name })} onClick={(event) => followLink(event, () => onNavigate(workspaceRoute))}>{t('admin.viewDetails2')}</a>
              {workspace.permissions.manageMembers ? <a className="button secondary" href={siteManagementHref(membersRoute)}
                aria-label={t('admin.manageMembers', { name: workspace.name })} onClick={(event) => followLink(event, () => onNavigate(membersRoute))}>{t('admin.manageMembers2')}</a> : null}
            </div>
          </li>;
        })}
      </ul> : list ? <p className="muted" role="status">{filter === 'all' ? t('admin.noWorkspacesYet') : t('admin.noWorkspacesWithThisStatus')}</p> : null}
      {cursors.length > 1 || nextAfter ? <div className="action-row site-workspace-actions site-workspace-pagination">
        <button type="button" className="button secondary" disabled={loading || cursors.length === 1} onClick={() => setCursors((current) => current.slice(0, -1))}>{t('admin.previous')}</button>
        <span className="muted" role="status">{t('admin.page', { count: cursors.length })}</span>
        <button type="button" className="button secondary" disabled={loading || !nextAfter} onClick={() => {
          if (nextAfter && nextAfter !== after) setCursors((current) => [...current, nextAfter]);
        }}>{t('admin.next')}</button>
      </div> : null}
    </div>
  </section>;
}

function SiteWorkspaceMembers({ api, adminApi, workspaceId, userId, onNavigate, onAccessChanged }: Pick<Props, 'api' | 'onNavigate' | 'onAccessChanged'> & {
  adminApi: ManagedWorkspaceApi;
  workspaceId: string;
  userId: string;
}) {
  const load = useCallback(async (signal: AbortSignal) => workspaceId ? (await adminApi.get(workspaceId, signal)).workspace : undefined, [adminApi, workspaceId]);
  const detail = useResource(load);
  const { data: workspace, error, loading, retry } = detail;
  const detailRoute = { page: 'workspace', workspaceId } as const;

  return workspace?.permissions.manageMembers ? <>
    <div className="site-management-breadcrumb"><a href={siteManagementHref(detailRoute)} onClick={(event) => followLink(event, () => onNavigate(detailRoute))}>{t('admin.backToWorkspaceDetails')}</a></div>
    <WorkspaceMembers api={api} workspace={workspace} userId={userId} onAccessChanged={onAccessChanged} />
  </> : <section className="access-view"><ManagementHeading>{t('admin.workspaceMembers')}</ManagementHeading>
    {error ? <Notice message={error} retry={retry} />
      : loading ? <Loading text={t('admin.loadingWorkspaces')} />
      : <Notice message={t('admin.workspaceNotFoundOrYourAccount')} />}
  </section>;
}
