import { useCallback, useState } from 'react';
import { Button, DataTable, EmptyState, Field, PageHeader, TaskProgress, TaskStatusBadge } from '@agent-gateway/ui';
import type { AdminClient, GatewayTask, Project } from './api';
import { DateTime, Panel, ReadFeedback, useAdminRead } from './components';
import { projectHref } from './routes';

const reasons: Record<string, string> = {
  no_eligible_node: '等候符合 Project 授權和能力需求的節點。',
  capacity_exhausted: '可用節點的席位皆已用完。',
  project_concurrency_exhausted: 'Project 已達併行上限。',
  model_not_ready: '等待模型憑證與節點就緒。',
  model_budget_exhausted: 'Project 模型請求額度已用完。',
  cancelled: '任務已取消。',
  policy_revoked: 'Project 政策已撤銷此任務的授權。',
  lease_expired: '執行租約已逾時。',
  execution_failed: '節點回報執行失敗。',
  input_required: '等候宿主提供補充輸入。',
};

function describeReason(task: GatewayTask) {
  return task.reason_code ? reasons[task.reason_code] ?? task.reason_code : undefined;
}

function ProjectFilter({ projects, value, onChange }: {
  projects: Project[]; value: string; onChange: (project: string) => void;
}) {
  return <Field label="篩選 Project">{control => <select {...control} name="project_id" value={value}
    onChange={event => onChange(event.currentTarget.value)}>
    <option value="">所有 Projects</option>
    {projects.map(project => <option key={project.id} value={project.id}>{project.name === project.id ? project.name : `${project.name} · ${project.id}`}</option>)}
  </select>}</Field>;
}

export function TasksPage({ client, id }: { client: AdminClient; id: string }) {
  const [project, setProject] = useState('');
  const projects = useAdminRead(client.projects);
  const resource = useAdminRead(useCallback(signal => client.tasks(project, signal), [client, project]), 3000);
  const selected = id ? resource.data?.find(task => task.task_id === id) : undefined;
  return <>
    <PageHeader title="Agent 任務" description="查看任務進度、等待原因及派工紀錄。"
      actions={<Button disabled={resource.loading} onClick={resource.reload}>重新整理任務</Button>} />
    <div className="admin-filter"><ProjectFilter projects={projects.data ?? []} value={project} onChange={value => {
      setProject(value);
      if (id) window.location.hash = 'tasks';
    }} /></div>
    {projects.error ? <ReadFeedback resource={projects} label="Project 篩選選項" /> : null}
    <ReadFeedback resource={resource} label="任務" />
    {selected ? <TaskProgress task={{
      id: selected.task_id, status: selected.status, reason: describeReason(selected),
      attempt: selected.attempt?.attempt_id, updatedAt: selected.updated_at,
    }} actions={<><a href={projectHref(selected.project_id, 'policy')}>查看 Project 政策</a><a href="#tasks">關閉進度</a></>} /> : null}
    {id && resource.data && !selected ? <EmptyState title="此清單找不到該任務" text="確認篩選條件，或重新整理清單。" heading="h2" /> : null}
    {resource.data ? <Panel title="任務清單" flush>
      {resource.data.length ? <DataTable caption="Agent 任務清單" className="admin-task-list">
        <thead><tr><th scope="col">任務</th><th scope="col">狀態</th><th scope="col">Project／Workspace</th><th scope="col">最後更新</th></tr></thead>
        <tbody>{resource.data.map(task => <tr key={task.task_id} className={id === task.task_id ? 'admin-row-selected' : undefined}>
          <td><a className="admin-row-link" href={`#tasks/${encodeURIComponent(task.task_id)}`} aria-current={task.task_id === id ? 'true' : undefined}>{task.capability}</a>
            <code className="admin-subline">{task.task_id}</code></td>
          <td><TaskStatusBadge status={task.status} />{task.reason_code ? <span className="admin-subline ag-hint">{describeReason(task)}</span> : null}</td>
          <td><code>{task.project_id}</code><code className="admin-subline">{task.workspace_id}</code></td>
          <td><DateTime value={task.updated_at} /></td>
        </tr>)}</tbody>
      </DataTable> : <EmptyState title="尚無任務" text="宿主服務送出任務後，進度會在此更新。" heading="h3" />}
    </Panel> : null}
  </>;
}

const auditPageSize = 50;

export function AuditPage({ client }: { client: AdminClient }) {
  const projects = useAdminRead(client.projects);
  const [project, setProject] = useState('');
  const [cursors, setCursors] = useState([0]);
  const cursor = cursors[cursors.length - 1];
  const resource = useAdminRead(useCallback(signal => client.audit(project, cursor, auditPageSize, signal), [client, project, cursor]));
  const events = resource.data;
  return <>
    <PageHeader title="稽核紀錄" description="查詢 Gateway 操作、授權判定與執行結果代碼。"
      actions={<Button disabled={resource.loading} onClick={resource.reload}>重新整理稽核</Button>} />
    <div className="admin-filter"><ProjectFilter projects={projects.data ?? []} value={project} onChange={value => { setProject(value); setCursors([0]); }} /></div>
    {projects.error ? <ReadFeedback resource={projects} label="Project 篩選選項" /> : null}
    <ReadFeedback resource={resource} label="稽核紀錄" />
    {events ? <Panel title="事件清單" flush>
      {events.length ? <DataTable caption="Gateway 稽核事件">
        <thead><tr><th scope="col">事件時間</th><th scope="col">操作／結果</th><th scope="col">Project／Workspace</th><th scope="col">關聯資料</th></tr></thead>
        <tbody>{events.map(event => <tr key={event.id}>
          <td><DateTime value={event.at} /><code className="admin-subline">#{event.id}</code></td>
          <td><code>{event.action}</code><code className="admin-subline">{event.outcome}</code></td>
          <td><code>{event.project_id ?? '—'}</code>{event.workspace_id ? <code className="admin-subline">{event.workspace_id}</code> : null}</td>
          <td>{event.user_id || event.task_id || event.attempt_id || event.node_id || event.tool_id || event.policy_version != null ? <details className="admin-details">
            <summary>查看識別碼</summary>
            <dl>{([
              ['使用者', event.user_id], ['任務', event.task_id], ['Attempt', event.attempt_id],
              ['節點', event.node_id], ['工具', event.tool_id], ['政策版本', event.policy_version],
            ] as const).map(([name, value]) => value != null ? <div key={name}><dt>{name}</dt><dd><code>{value}</code></dd></div> : null)}</dl>
          </details> : <span className="ag-hint">—</span>}</td>
        </tr>)}</tbody>
      </DataTable> : <EmptyState title="此頁沒有稽核事件" heading="h3" />}
      <div className="ag-panel-body admin-pagination">
        <p className="ag-hint" role="status">第 {cursors.length} 頁 · {events.length} 筆</p>
        <div className="ag-actions">
          <Button compact disabled={cursors.length === 1 || resource.loading} onClick={() => setCursors(cursors.slice(0, -1))}>上一頁</Button>
          <Button compact disabled={events.length < auditPageSize || resource.loading}
            onClick={() => setCursors([...cursors, events[events.length - 1].id])}>下一頁</Button>
        </div>
      </div>
    </Panel> : null}
  </>;
}
