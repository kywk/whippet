import { useCallback, useState } from 'react';
import { formatDate, Loading, Notice } from './components';
import { useResource } from './hooks';
import { collectAiPages, useAiMutation, useAiRefresh } from './managementHooks';
import type { ManagerApi, ManagerStatus } from './managerTypes';

type Workspace = { id: string; name: string };
const labels = { pause_dispatch: '暫停派工', resume_dispatch: '恢復派工', drain_remove: '排空並移出' };
const connection = { online: '已連線', offline: '離線', waiting_connection: '等待連線' };
const control = { enabled: '啟用', paused: '已暫停', draining: '排空中', removed: '已移出' };

export function ManagerList({ api, workspaces, onAccessChanged }: { api: ManagerApi; workspaces: Workspace[]; onAccessChanged: () => void }) {
  const load = useCallback((signal: AbortSignal) => collectAiPages(after => api.listResources(after, signal)), [api]);
  const list = useResource(load, true);
  useAiRefresh(list.retry, !list.loading, 10000);
  return <section className="access-view"><header className="ds-head"><h1 className="ds-title">受管 Manager</h1></header>
    {list.loading && !list.data && <Loading text="正在載入執行節點…" />}
    {list.error && <Notice message={list.error} retry={list.retry} />}
    {list.data?.length === 0 && <p>目前沒有已登錄的 Manager。</p>}
    <ul className="access-list">{list.data?.map(node => <ManagerRow key={node.id + node.revision} node={node} api={api} workspaces={workspaces} refresh={list.retry} onAccessChanged={onAccessChanged} />)}</ul>
  </section>;
}

function ManagerRow({ node, api, workspaces, refresh, onAccessChanged }: { node: ManagerStatus; api: ManagerApi; workspaces: Workspace[]; refresh: () => void; onAccessChanged: () => void }) {
  const [scope, setScope] = useState(node.workspaceIds);
  const mutation = useAiMutation(onAccessChanged, refresh);
  return <li><div className="manager-row"><strong>{node.name}</strong><p>{connection[node.connection]} · {control[node.control]}</p>
    <p>最近心跳 {node.lastActivityAt ? formatDate(node.lastActivityAt) : '尚無紀錄'} · 容量 {node.capacity.total ?? '未知'} · 占用 {node.capacity.occupied} · 可用 {node.capacity.available ?? '未知'}</p>
    {node.allowedActions.includes('assign') && <fieldset disabled={mutation.busy}><legend>工作區指派</legend>
      <label><input type="checkbox" checked={scope === null} onChange={e => setScope(e.target.checked ? null : [])} />所有使用中的工作區</label>
      {scope !== null && workspaces.map(w => <label key={w.id}><input type="checkbox" checked={scope.includes(w.id)} onChange={e => setScope(e.target.checked ? [...scope, w.id] : scope.filter(id => id !== w.id))} />{w.name}</label>)}
      <button type="button" className="button secondary" disabled={scope?.length === 0} onClick={() => mutation.submit(async signal => { await api.changeResource(node.id, { action: 'assign', revision: node.revision, workspaceIds: scope }, signal); refresh(); })}>儲存指派</button>
    </fieldset>}
    <div className="ds-actions">{node.allowedActions.map(action => action !== 'assign' && <button type="button" className="button secondary" key={action} disabled={mutation.busy} onClick={() => mutation.submit(async signal => { await api.changeResource(node.id, { action, revision: node.revision }, signal); refresh(); })}>{labels[action]}</button>)}</div>
    {mutation.error && <Notice message={mutation.error} />}
  </div></li>;
}
