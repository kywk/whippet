import { useCallback, useState } from 'react';
import { Button, DataTable, EmptyState, PageHeader, StatusBadge } from '@agent-gateway/ui';
import { AdminError } from './api';
import type { AdminClient, Policy, Project, Workspace } from './api';
import { AdminForm, field, idHint, identifier, ids, Panel, ReadFeedback, TextAreaField, TextField, useAdminRead } from './components';
import { ProjectKeys } from './keys';
import { ProjectModels } from './models';
import { projectHref } from './routes';

export function ProjectsPage({ client, platformAdmin }: { client: AdminClient; platformAdmin: boolean }) {
  const resource = useAdminRead(client.projects);
  const [creating, setCreating] = useState(false);
  return <>
    <PageHeader title="Projects" description="管理各產品的 Workspace、任務政策與服務憑證。"
      actions={platformAdmin ? <Button variant="primary" onClick={() => setCreating(!creating)} aria-expanded={creating}>新增 Project</Button> : undefined} />
    {creating ? <Panel title="新增 Project">
      <AdminForm title="Project 基本資料" submit="建立 Project" onCancel={() => setCreating(false)} onSave={async data => {
        const project = await client.createProject({ id: field(data, 'id'), name: field(data, 'name').trim(), background: field(data, 'background') });
        window.location.hash = projectHref(project.id);
      }}>
        <TextField label="Project ID" name="id" required hint={idHint} {...identifier} />
        <TextField label="名稱" name="name" required />
        <TextAreaField label="背景" name="background" rows={4} hint="提供給 Agent 的工作背景。授權範圍另由任務政策設定。" />
      </AdminForm>
    </Panel> : null}
    <ReadFeedback resource={resource} label="Projects" />
    {resource.data ? <Panel title="Project 清單" flush actions={<Button compact disabled={resource.loading} onClick={resource.reload}>重新整理</Button>}>
      {resource.data.length ? <DataTable caption="Project 清單">
        <thead><tr><th scope="col">Project</th><th scope="col">政策版本</th><th scope="col">派工上限</th><th scope="col">模型請求</th></tr></thead>
        <tbody>{resource.data.map(project => <tr key={project.id}>
          <td><a className="admin-row-link" href={projectHref(project.id)}>{project.name}</a><code className="admin-subline">{project.id}</code></td>
          <td>{project.policy_version}</td>
          <td>{project.policy.max_concurrency || <StatusBadge>暫停派工</StatusBadge>}</td>
          <td>{project.model_requests_used}／{project.policy.model_request_budget}</td>
        </tr>)}</tbody>
      </DataTable> : <EmptyState title="尚無 Project" text={platformAdmin ? '新增 Project 後即可綁定 Workspace 並設定任務政策。' : '請向平台管理者確認 Project 授權。'} heading="h3" />}
    </Panel> : null}
  </>;
}

const projectTabs = [
  ['workspaces', '基本資料與 Workspace'],
  ['policy', '政策與配額'],
  ['keys', 'API Keys'],
  ['models', '模型'],
] as const;

export function ProjectPage({ client, id, detail, platformAdmin }: { client: AdminClient; id: string; detail?: string; platformAdmin: boolean }) {
  const resource = useAdminRead(useCallback(signal => client.project(id, signal), [client, id]));
  const tabs = projectTabs.filter(([tab]) => platformAdmin || tab !== 'models');
  const active = tabs.find(([tab]) => tab === detail)?.[0] ?? 'workspaces';
  const project = resource.data;
  return <>
    <a className="admin-back" href="#projects">返回 Project 清單</a>
    <ReadFeedback resource={resource} label="Project" />
    {project ? <>
      <PageHeader title={project.name} description={`Project ID · ${project.id}`} />
      <nav className="admin-tabs" aria-label="Project 設定分頁">
        {tabs.map(([tab, label]) => <a key={tab} href={projectHref(project.id, tab)}
          aria-current={active === tab ? 'page' : undefined}>{label}</a>)}
      </nav>
      {active === 'workspaces' ? <ProjectSettings client={client} project={project} onSaved={resource.replace} platformAdmin={platformAdmin} /> : null}
      {active === 'policy' ? <ProjectPolicy client={client} project={project} onSaved={resource.replace} onReload={resource.reload} reloading={resource.loading} platformAdmin={platformAdmin} /> : null}
      {active === 'keys' ? <ProjectKeys client={client} project={project} platformAdmin={platformAdmin} /> : null}
      {active === 'models' ? <ProjectModels client={client} projectId={id} /> : null}
    </> : null}
  </>;
}

function ProjectSettings({ client, project, onSaved, platformAdmin }: {
  client: AdminClient; project: Project; onSaved: (project: Project) => void; platformAdmin: boolean;
}) {
  const resource = useAdminRead(useCallback(signal => client.workspaces(project.id, signal), [client, project.id]));
  const [editing, setEditing] = useState<Workspace | 'new'>();
  const [message, setMessage] = useState('');
  const [projectMessage, setProjectMessage] = useState('');
  return <div className="admin-split">
    <Panel title="Workspace" flush actions={<Button compact variant="primary" disabled={Boolean(editing || resource.loading || resource.error || (!platformAdmin && !project.limits.workspace_ids.length))}
      onClick={() => { setEditing('new'); setMessage(''); }}>綁定 Workspace</Button>}>
      {editing ? <div className="ag-panel-body admin-inline-editor">
        <WorkspaceForm key={editing === 'new' ? 'new' : editing.id} workspace={editing === 'new' ? undefined : editing}
          onCancel={() => setEditing(undefined)} onSave={async (id, values) => {
            if (editing === 'new' && resource.data?.some(item => item.id === id)) throw new AdminError(409);
            const saved = await client.saveWorkspace(project.id, id, values);
            const workspaces = resource.data ?? [];
            resource.replace(editing === 'new' ? [...workspaces, saved] : workspaces.map(item => item.id === saved.id ? saved : item));
            setEditing(undefined);
            setMessage(`已儲存 Workspace「${saved.name}」。`);
          }} />
      </div> : null}
      {message ? <p className="admin-table-feedback admin-success" role="status">{message}</p> : null}
      {resource.error || (resource.loading && !resource.data) ? <div className="ag-panel-body"><ReadFeedback resource={resource} label="Workspace" /></div> : null}
      {resource.data?.length ? <DataTable caption="綁定的 Workspace">
        <thead><tr><th scope="col">Workspace</th><th scope="col">狀態</th><th scope="col">操作</th></tr></thead>
        <tbody>{resource.data.map(workspace => <tr key={workspace.id}>
          <td><strong>{workspace.name}</strong><code className="admin-subline">{workspace.id}</code></td>
          <td><StatusBadge tone={workspace.enabled ? 'success' : 'neutral'}>{workspace.enabled ? '已啟用' : '已停用'}</StatusBadge></td>
          <td>{platformAdmin || project.limits.workspace_ids.includes(workspace.id) ? <Button compact disabled={Boolean(editing || resource.error)} aria-label={`編輯 Workspace ${workspace.id}`} onClick={() => { setEditing(workspace); setMessage(''); }}>編輯</Button> : null}</td>
        </tr>)}</tbody>
      </DataTable> : resource.data && !editing ? <EmptyState title="尚未綁定 Workspace" text="綁定後可在任務政策中啟用該 Workspace。" heading="h3" /> : null}
    </Panel>
    <Panel title="Project 資訊">
      <AdminForm title="編輯基本資料" submit="儲存基本資料" success={projectMessage}
        onSave={async data => {
          setProjectMessage('');
          onSaved(await client.updateProject(project.id, { name: field(data, 'name').trim(), background: field(data, 'background') }));
          setProjectMessage('已儲存基本資料。');
        }}>
        <TextField label="名稱" name="name" defaultValue={project.name} required />
        <TextAreaField label="背景" name="background" defaultValue={project.background} rows={5} />
      </AdminForm>
    </Panel>
  </div>;
}

function WorkspaceForm({ workspace, onCancel, onSave }: {
  workspace?: Workspace;
  onCancel: () => void;
  onSave: (id: string, values: Pick<Workspace, 'name' | 'enabled'>) => Promise<void>;
}) {
  return <AdminForm title={workspace ? `編輯 ${workspace.id}` : '綁定新 Workspace'} submit="儲存 Workspace" onCancel={onCancel}
    onSave={data => onSave(workspace?.id ?? field(data, 'id'), {
      name: field(data, 'name').trim(), enabled: data.has('enabled'),
    })}>
    {workspace ? null : <TextField label="Workspace ID" name="id" required hint={idHint} {...identifier} />}
    <TextField label="名稱" name="name" required defaultValue={workspace?.name} />
    <label className="admin-check"><input type="checkbox" name="enabled" defaultChecked={workspace?.enabled ?? true} />啟用 Workspace</label>
  </AdminForm>;
}

const policyFields = [
  ['workspace_ids', 'Workspace ID'],
  ['capabilities', '能力'],
  ['tools', '工具'],
  ['resource_pools', '資源池 ID'],
  ['model_ids', '模型 ID'],
] as const;

function readPolicy(data: FormData, prefix: string): Policy {
  return {
    workspace_ids: ids(data, `${prefix}workspace_ids`),
    capabilities: ids(data, `${prefix}capabilities`),
    tools: ids(data, `${prefix}tools`),
    resource_pools: ids(data, `${prefix}resource_pools`),
    model_ids: ids(data, `${prefix}model_ids`),
    max_concurrency: Number(field(data, `${prefix}max_concurrency`)),
    model_request_budget: Number(field(data, `${prefix}model_request_budget`)),
  };
}

function PolicyFields({ title, value, prefix, disabled }: { title: string; value: Policy; prefix: string; disabled?: boolean }) {
  return <fieldset className="admin-policy-side ag-stack" disabled={disabled}>
    <legend>{title}</legend>
    <p className="ag-hint">每行填一個識別碼，也可用逗號分隔。</p>
    {policyFields.map(([key, label]) => <TextAreaField key={key} label={`${title} · ${label}`} name={`${prefix}${key}`} rows={2}
      spellCheck={false} autoCapitalize="none" defaultValue={value[key]?.join('\n')} />)}
    <div className="admin-numeric">
      <TextField label={`${title} · 併行上限`} name={`${prefix}max_concurrency`} type="number" min={0} step={1} required defaultValue={value.max_concurrency} />
      <TextField label={`${title} · 模型請求額度`} name={`${prefix}model_request_budget`} type="number" min={0} step={1} required defaultValue={value.model_request_budget} />
    </div>
  </fieldset>;
}

function ProjectPolicy({ client, project, onSaved, onReload, reloading, platformAdmin }: {
  client: AdminClient; project: Project; onSaved: (project: Project) => void; onReload: () => void; reloading: boolean; platformAdmin: boolean;
}) {
  const [success, setSuccess] = useState('');
  const [saving, setSaving] = useState(false);
  return <Panel title="政策與配額" actions={<Button compact disabled={reloading || saving} onClick={() => { setSuccess(''); onReload(); }}>載入目前政策</Button>}>
    <div className="admin-policy-info">
      <dl><div><dt>政策版本</dt><dd>{project.policy_version}</dd></div>
        <div><dt>已使用／已保留請求</dt><dd>{project.model_requests_used}／{project.model_requests_reserved}</dd></div></dl>
      <p className="ag-hint">啟用政策須在平台上限內。併行上限為 0 時暫停派工。載入目前政策會重新讀取已儲存的版本。</p>
    </div>
    {reloading ? <p role="status">正在載入目前政策…</p> :
      <AdminForm key={project.policy_version} title="編輯任務政策" submit="儲存政策" success={success} className="admin-form-wide"
        onSave={async data => {
          setSuccess('');
          setSaving(true);
          try {
            const saved = await client.savePolicy(project.id, {
              expected_version: project.policy_version, limits: platformAdmin ? readPolicy(data, 'limit_') : undefined,
              policy: readPolicy(data, 'policy_'),
            });
            onSaved(saved);
            setSuccess(`已儲存政策版本 ${saved.policy_version}。`);
          } finally {
            setSaving(false);
          }
        }}>
        <div className="admin-policy-grid">
          <PolicyFields title="平台上限" prefix="limit_" value={project.limits} disabled={!platformAdmin} />
          <PolicyFields title="啟用政策" prefix="policy_" value={project.policy} />
        </div>
      </AdminForm>}
  </Panel>;
}
