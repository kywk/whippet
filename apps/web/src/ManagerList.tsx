import { t } from './i18n';
import { useCallback, useState } from 'react';
import { formatDate, Loading, Notice } from './components';
import { useResource } from './hooks';
import { collectAiPages, useAiMutation, useAiRefresh } from './managementHooks';
import type { ManagerApi, ManagerStatus } from './managerTypes';

type Workspace = { id: string; name: string };
const labels = { get pause_dispatch() { return t('admin.pauseDispatch'); }, get resume_dispatch() { return t('admin.resumeDispatch'); }, get drain_remove() { return t('admin.drainAndRemove'); } };
const connection = { get online() { return t('admin.connected'); }, get offline() { return t('admin.offline'); }, get waiting_connection() { return t('admin.waitingToConnect'); } };
const control = { get enabled() { return t('admin.enabled'); }, get paused() { return t('admin.paused'); }, get draining() { return t('admin.draining'); }, get removed() { return t('admin.removed'); } };

export function ManagerList({ api, workspaces, onAccessChanged }: { api: ManagerApi; workspaces: Workspace[]; onAccessChanged: () => void }) {
  const load = useCallback((signal: AbortSignal) => collectAiPages(after => api.listResources(after, signal)), [api]);
  const list = useResource(load, true);
  useAiRefresh(list.retry, !list.loading, 10000);
  return <section className="access-view"><header className="ds-head"><h1 className="ds-title">{t('admin.managedManagers')}</h1></header>
    {list.loading && !list.data && <Loading text={t('admin.loadingRunNodes')} />}
    {list.error && <Notice message={list.error} retry={list.retry} />}
    {list.data?.length === 0 && <p>{t('admin.noManagersRegistered')}</p>}
    <ul className="access-list">{list.data?.map(node => <ManagerRow key={node.id + node.revision} node={node} api={api} workspaces={workspaces} refresh={list.retry} onAccessChanged={onAccessChanged} />)}</ul>
  </section>;
}

function ManagerRow({ node, api, workspaces, refresh, onAccessChanged }: { node: ManagerStatus; api: ManagerApi; workspaces: Workspace[]; refresh: () => void; onAccessChanged: () => void }) {
  const [scope, setScope] = useState(node.workspaceIds);
  const mutation = useAiMutation(onAccessChanged, refresh);
  return <li><div className="manager-row"><strong>{node.name}</strong><p>{connection[node.connection]} · {control[node.control]}</p>
    <p>{t('admin.lastHeartbeatCapacityInUseAvailable', { value: node.lastActivityAt ? formatDate(node.lastActivityAt) : t('admin.noRecordYet'), value2: node.capacity.total ?? t('common.unknown'), occupied: node.capacity.occupied, value3: node.capacity.available ?? t('common.unknown') })}</p>
    {node.allowedActions.includes('assign') && <fieldset disabled={mutation.busy}><legend>{t('admin.workspaceAssignment')}</legend>
      <label><input type="checkbox" checked={scope === null} onChange={e => setScope(e.target.checked ? null : [])} />{t('admin.allActiveWorkspaces')}</label>
      {scope !== null && workspaces.map(w => <label key={w.id}><input type="checkbox" checked={scope.includes(w.id)} onChange={e => setScope(e.target.checked ? [...scope, w.id] : scope.filter(id => id !== w.id))} />{w.name}</label>)}
      <button type="button" className="button secondary" disabled={scope?.length === 0} onClick={() => mutation.submit(async signal => { await api.changeResource(node.id, { action: 'assign', revision: node.revision, workspaceIds: scope }, signal); refresh(); })}>{t('admin.saveAssignment')}</button>
    </fieldset>}
    <div className="ds-actions">{node.allowedActions.map(action => action !== 'assign' && <button type="button" className="button secondary" key={action} disabled={mutation.busy} onClick={() => mutation.submit(async signal => { await api.changeResource(node.id, { action, revision: node.revision }, signal); refresh(); })}>{labels[action]}</button>)}</div>
    {mutation.error && <Notice message={mutation.error} />}
  </div></li>;
}
