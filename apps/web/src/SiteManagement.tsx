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
    content = <section className="access-view"><ManagementHeading>無法開啟管理頁面</ManagementHeading>
      <Notice message={(route.page === 'managers') ? '受管 Manager 由 Super Admin 管理。' : route.page === 'roles' ? '全站角色由 Super Admin 管理。'
        : route.page === 'create' && workspaceAccess ? '目前登入的身分無法建立 Workspace。' : '目前登入的身分沒有全站 Workspace 管理權限。'} />
    </section>;
  } else if (route.page === 'managers') {
    content = api.managers ? <><ManagerList api={api.managers} workspaces={workspaces.data ?? []} onAccessChanged={onAccessChanged} /><AdminHealth apiBase={apiBase} /></> : <Notice message="無法載入受管 Manager。" />;
  } else if (route.page === 'agents') {
    content = api.agents ? <SiteAgentSources api={api.agents} workspaces={workspaces.data ?? []} canManage={aiAccess} /> : <Notice message="無法載入 Agent 來源。" />;
  } else if (route.page === 'roles') {
    content = <SiteUsers api={api} user={user} onAccessChanged={onAccessChanged} />;
  } else if (route.page === 'create') {
    content = <section className="access-view">
      <ManagementHeading>建立 Workspace</ManagementHeading>
      <p>建立後可指派成員，再到 Workspace 設定確認驗測範圍。</p>
      <WorkspaceNameForm action="create" onCancel={() => onNavigate(workspaceListRoute)} onAccessChanged={onAccessChanged} onSave={async (name, signal) => {
        const created = await api.createWorkspace(name, signal);
        if (signal.aborted) return;
        onCreated(created);
        onNavigate({ page: 'members', workspaceId: created.id });
      }} />
    </section>;
  } else if (route.page === 'workspace') {
    const { workspaceId } = route;
    content = workspaceId ? <SiteWorkspaceDetail key={workspaceId} api={adminApi} workspaceId={workspaceId}
      onMembers={() => onNavigate({ page: 'members', workspaceId })} onOpenWorkspace={() => onOpenWorkspace(workspaceId)}
      onAccessChanged={onAccessChanged} /> : <section className="access-view"><ManagementHeading>Workspace 詳情</ManagementHeading>
      <Notice message="找不到此 Workspace。" />
    </section>;
  } else if (route.page === 'members') {
    const { workspaceId } = route;
    content = <SiteWorkspaceMembers key={workspaceId} api={api} adminApi={adminApi} workspaceId={workspaceId} userId={user.id}
      onNavigate={onNavigate} onAccessChanged={onAccessChanged} />;
  } else {
    content = <SiteWorkspaceList api={adminApi} canCreate={user.permissions.createWorkspace} onNavigate={onNavigate} />;
  }

  const workspaceSection = route.page !== 'roles' && route.page !== 'managers' && route.page !== 'agents';
  const sectionLabel = workspaceSection ? 'Workspace 管理' : route.page === 'roles' ? '全站角色' : route.page === 'agents' ? 'Agent 來源' : '受管 Manager';
  return <div className={rail.shell + ' admin-shell'}>
    {rail.open && <div className="rail-backdrop" aria-hidden="true" onClick={rail.close} />}
    <aside id="app-rail" className="rail" onKeyDown={rail.onKeyDown}>
      <RailHead rail={rail} name="Whippet" onHome={() => { rail.close(); onNavigate(); }} />
      <nav aria-label="全站管理導覽" className="admin-nav">
        {workspaceAccess && <a aria-label="Workspace 管理" href={siteManagementHref(workspaceListRoute)} aria-current={workspaceSection ? route.page === 'workspaces' ? 'page' : 'location' : undefined}
          onClick={(event) => followLink(event, () => { rail.close(); onNavigate(workspaceListRoute); })}><PanelIcon /><span>Workspace 管理</span></a>}
        {rolesAccess && <a aria-label="全站角色" href={siteManagementHref(rolesRoute)} aria-current={route.page === 'roles' ? 'page' : undefined}
          onClick={(event) => followLink(event, () => { rail.close(); onNavigate(rolesRoute); })}><UsersIcon /><span>全站角色</span></a>}
        {workspaceAccess && <a aria-label="Agent 來源" href={siteManagementHref(agentsRoute)} aria-current={route.page === 'agents' ? 'page' : undefined}
          onClick={(event) => followLink(event, () => { rail.close(); onNavigate(agentsRoute); })}><GearIcon /><span>Agent 來源</span></a>}
        {aiAccess && <a aria-label="受管 Manager" href={siteManagementHref(aiRoute)} aria-current={(route.page === 'managers') ? 'location' : undefined}
          onClick={(event) => followLink(event, () => { rail.close(); onNavigate(aiRoute); })}><GearIcon /><span>受管 Manager</span></a>}
      </nav>
      <a aria-label="返回測試工作台" className="admin-return" href={siteManagementHref()} onClick={(event) => followLink(event, () => { rail.close(); onNavigate(); })}><ExternalIcon /><span>返回測試工作台</span></a>
      <div className="rail-foot"><RailTools user={user} onLogout={onLogout} panel={rail.tools} /></div>
    </aside>
    <div className="admin-canvas" inert={rail.open}>
      <RailBar rail={rail} name={'全站管理 ／ ' + sectionLabel}>
        <div className="admin-identity"><span>{user.name}{user.name !== siteRoleNames[user.role] && <small>{siteRoleNames[user.role]}</small>}</span>
          <button type="button" onClick={onLogout}><LogOutIcon />登出</button></div>
      </RailBar>
      {content}
    </div>
  </div>;
}

function ManagementHeading({ children }: { children: ReactNode }) {
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => { heading.current?.focus(); }, [children]);
  return <h1 ref={heading} tabIndex={-1}>{children}</h1>;
}

const stateLabels = { all: '所有狀態', active: '使用中', archiving: '封存中', archived: '已封存' } satisfies Record<'all' | WorkspaceManagementState, string>;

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
    <header className="access-view-header">
      <div><ManagementHeading>Workspace 管理</ManagementHeading><p className="muted">查看工作區狀態、指派成員與管理封存。</p></div>
      <div className="action-row site-workspace-actions">
        <button type="button" className="button secondary" disabled={loading} onClick={retry}><RefreshIcon />重新載入</button>
        {canCreate ? <a className="button primary" href={siteManagementHref(createRoute)} onClick={(event) => followLink(event, () => onNavigate(createRoute))}><PlusIcon />建立 Workspace</a> : null}
      </div>
    </header>
    <div className="admin-directory">
      <div className="admin-directory-tools">
        <div>
          <h2>工作區清單</h2>
          <span className="muted" role="status">{list ? `本頁 ${list.length} 個工作區` : null}</span>
        </div>
        <div className="settings-field access-search">
          <label htmlFor={stateFilterId}>Workspace 狀態</label>
          <select id={stateFilterId} className="text-input" value={filter} onChange={(event) => {
            setFilter(event.target.value as keyof typeof stateLabels);
            setCursors([null]);
          }}>
            {Object.entries(stateLabels).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
          </select>
        </div>
      </div>
      {error ? <Notice message={error} retry={retry} /> : null}
      {loading && !list ? <Loading text="正在載入 Workspace…" /> : null}
      {list?.length ? <ul className="access-list">
        {list.map((workspace) => {
          const workspaceRoute = { page: 'workspace', workspaceId: workspace.id } as const;
          const membersRoute = { page: 'members', workspaceId: workspace.id } as const;
          const state = workspace.management.state;
          return <li key={workspace.id}>
            <div className="access-person">
              <span className="admin-workspace-icon"><PanelIcon /></span><div className="access-person-label"><strong>{workspace.name}</strong><span className="identifier muted">{workspace.id}</span></div>
              <span className={`chip ${state === 'archiving' ? 'warm' : state === 'archived' ? 'neutral' : 'ok'}`}>
                {stateLabels[state]}
              </span>
              {state === 'active' && workspace.lifecycle !== 'active' ? <span className="muted">{workspace.lifecycle === 'draft' ? '尚待設定' : '待確認'}</span> : null}
            </div>
            <div className="action-row site-workspace-actions">
              <a className="button secondary" href={siteManagementHref(workspaceRoute)}
                aria-label={`查看詳情（${workspace.name}）`} onClick={(event) => followLink(event, () => onNavigate(workspaceRoute))}>查看詳情</a>
              {workspace.permissions.manageMembers ? <a className="button secondary" href={siteManagementHref(membersRoute)}
                aria-label={`管理成員（${workspace.name}）`} onClick={(event) => followLink(event, () => onNavigate(membersRoute))}>管理成員</a> : null}
            </div>
          </li>;
        })}
      </ul> : list ? <p className="muted" role="status">{filter === 'all' ? '尚無 Workspace。' : '沒有符合目前狀態的 Workspace。'}</p> : null}
      {cursors.length > 1 || nextAfter ? <div className="action-row site-workspace-actions site-workspace-pagination">
        <button type="button" className="button secondary" disabled={loading || cursors.length === 1} onClick={() => setCursors((current) => current.slice(0, -1))}>上一頁</button>
        <span className="muted" role="status">第 {cursors.length} 頁</span>
        <button type="button" className="button secondary" disabled={loading || !nextAfter} onClick={() => {
          if (nextAfter && nextAfter !== after) setCursors((current) => [...current, nextAfter]);
        }}>下一頁</button>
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
    <div className="site-management-breadcrumb"><a href={siteManagementHref(detailRoute)} onClick={(event) => followLink(event, () => onNavigate(detailRoute))}>返回 Workspace 詳情</a></div>
    <WorkspaceMembers api={api} workspace={workspace} userId={userId} onAccessChanged={onAccessChanged} />
  </> : <section className="access-view"><ManagementHeading>Workspace 成員管理</ManagementHeading>
    {error ? <Notice message={error} retry={retry} />
      : loading ? <Loading text="正在載入 Workspace…" />
      : <Notice message="找不到此 Workspace，或目前登入的身分沒有成員管理權限。" />}
  </section>;
}
