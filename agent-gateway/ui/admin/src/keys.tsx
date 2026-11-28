import { useCallback, useState } from 'react';
import { Button, DataTable, EmptyState, Field, Notice, StatusBadge } from '@agent-gateway/ui';
import type { AdminClient, KeyEntry, Project, Workspace } from './api';
import { AdminForm, DateTime, field, IdentifierList, OneTimeToken, Panel, ReadFeedback, TextField, useAdminAction, useAdminRead } from './components';

const roles = { project: '消費端服務', project_admin: 'Project 管理者' } as const;

export function ProjectKeys({ client, project, platformAdmin }: { client: AdminClient; project: Project; platformAdmin: boolean }) {
  const projectId = project.id;
  const resource = useAdminRead(useCallback(signal => client.keys(projectId, signal), [client, projectId]));
  const workspaces = useAdminRead(useCallback(signal => client.workspaces(projectId, signal), [client, projectId]));
  const [issuing, setIssuing] = useState(false);
  const [confirmation, setConfirmation] = useState<{ key: KeyEntry; kind: 'rotate' | 'revoke' }>();
  const [issued, setIssued] = useState<{ key: KeyEntry; token: string }>();
  const [message, setMessage] = useState('');
  const { busy, error, run } = useAdminAction();
  const locked = Boolean(issued || confirmation || issuing || resource.loading || resource.error);

  return <Panel title="API Keys" flush actions={<Button compact variant="primary" disabled={locked}
    onClick={() => { setIssuing(true); setMessage(''); }}>核發 Key</Button>}>
    <div className="ag-panel-body ag-stack">
      <p className="ag-hint">消費端服務需在宿主後端配置 Project key。輪替會核發新 key，舊 key 可在完成切換後撤銷。</p>
      <ReadFeedback resource={resource} label="API Keys" />
      {issued ? <OneTimeToken key={issued.key.id} title="已核發 API Key" token={issued.token} onDismiss={() => setIssued(undefined)} /> : null}
      {message ? <p className="admin-success" role="status">{message}</p> : null}
      {issuing ? <>
        <ReadFeedback resource={workspaces} label="Workspace" />
        {workspaces.data && !workspaces.error ? <IssueKeyForm platformAdmin={platformAdmin}
          workspaces={workspaces.data.filter(item => item.enabled && project.limits.workspace_ids.includes(item.id))}
          onCancel={() => setIssuing(false)} onSave={async values => {
            setIssued(await client.issueKey(projectId, values));
            setIssuing(false);
            resource.reload();
          }} /> : <div><Button compact onClick={() => setIssuing(false)}>取消核發</Button></div>}
      </> : null}
      {confirmation ? <div className="admin-confirm ag-stack">
        <div>
          <h3>{confirmation.kind === 'rotate' ? '輪替 Key' : '撤銷 Key'}</h3>
          <p><strong>{confirmation.key.name}</strong> <code>{confirmation.key.id}</code></p>
          <p>{confirmation.kind === 'rotate' ? '核發新 Key 後，這支 Key 仍有效。' : '撤銷後，使用這支 Key 的服務會立即失去存取權。'}</p>
        </div>
        {error ? <Notice message={error} /> : null}
        <div className="ag-actions">
          <Button variant={confirmation.kind === 'rotate' ? 'primary' : 'danger-outline'} disabled={busy} onClick={() => { void run(async () => {
            const { key, kind } = confirmation;
            if (kind === 'rotate') setIssued(await client.rotateKey(projectId, key.id));
            else {
              await client.revokeKey(projectId, key.id);
              setMessage(`已撤銷「${key.name}」。`);
            }
            setConfirmation(undefined);
            resource.reload();
          }); }}>{busy ? '處理中…' : confirmation.kind === 'rotate' ? '確認輪替' : '確認撤銷'}</Button>
          <Button disabled={busy} onClick={() => setConfirmation(undefined)}>取消</Button>
        </div>
      </div> : null}
    </div>
    {resource.data?.length ? <DataTable caption="已核發的 API Keys">
      <thead><tr><th scope="col">Key</th><th scope="col">角色／範圍</th><th scope="col">建立時間</th><th scope="col">狀態</th><th scope="col">操作</th></tr></thead>
      <tbody>{resource.data.map(key => <tr key={key.id}>
        <td><strong>{key.name}</strong><code className="admin-subline">{key.id}</code></td>
        <td>{roles[key.role]}<IdentifierList values={key.workspace_ids} /></td>
        <td><DateTime value={key.created_at} /></td>
        <td><StatusBadge tone={key.revoked_at ? 'neutral' : 'success'}>{key.revoked_at ? '已撤銷' : '有效'}</StatusBadge>
          {key.revoked_at ? <span className="admin-subline"><DateTime value={key.revoked_at} /></span> : null}</td>
        <td>{key.revoked_at || (!platformAdmin && key.role === 'project_admin') ? <span className="ag-hint">—</span> : <div className="ag-actions">
          <Button compact disabled={locked} aria-label={`輪替 ${key.name}`} onClick={() => { setConfirmation({ key, kind: 'rotate' }); setMessage(''); }}>輪替</Button>
          <Button compact variant="danger-outline" disabled={locked} aria-label={`撤銷 ${key.name}`} onClick={() => { setConfirmation({ key, kind: 'revoke' }); setMessage(''); }}>撤銷</Button>
        </div>}</td>
      </tr>)}</tbody>
    </DataTable> : resource.data && !issuing && !issued ? <EmptyState title="尚無 API Keys" text="核發後，請將憑證存入對應服務的機密設定。" heading="h3" /> : null}
  </Panel>;
}

function IssueKeyForm({ workspaces, platformAdmin, onCancel, onSave }: {
  workspaces: Workspace[]; platformAdmin: boolean; onCancel: () => void;
  onSave: (data: Pick<KeyEntry, 'name' | 'role' | 'workspace_ids'>) => Promise<void>;
}) {
  const [role, setRole] = useState<KeyEntry['role']>('project');
  const [scopeError, setScopeError] = useState(false);
  return <AdminForm title="核發 API Key" submit="核發" onCancel={onCancel} onSave={async (data, form) => {
    const workspaceIds = role === 'project' ? data.getAll('workspace_ids').map(String) : [];
    if (role === 'project' && !workspaceIds.length) {
      setScopeError(true);
      form.querySelector<HTMLInputElement>('input[name="workspace_ids"]')?.focus();
      return;
    }
    await onSave({ name: field(data, 'name').trim(), role, workspace_ids: workspaceIds });
  }}>
    <TextField label="名稱" name="name" required />
    {platformAdmin ? <Field label="角色" required>{control => <select {...control} name="role" value={role} onChange={event => {
      setRole(event.currentTarget.value === 'project_admin' ? 'project_admin' : 'project');
      setScopeError(false);
    }}>
      {Object.entries(roles).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
    </select>}</Field> : null}
    {role === 'project' ? <fieldset className="admin-options" onChange={() => setScopeError(false)}>
      <legend>授權 Workspace</legend>
      {workspaces.length ? workspaces.map(workspace =>
        <label className="admin-check" key={workspace.id}><input name="workspace_ids" type="checkbox" value={workspace.id} />
          <span>{workspace.name} <code>{workspace.id}</code></span></label>)
        : <p className="ag-hint">請先綁定並啟用 Workspace，再將它加入平台上限。</p>}
      {scopeError ? <p className="ag-field-error" role="alert">消費端服務須選擇至少一個 Workspace。</p> : null}
    </fieldset> : <p className="ag-hint">此角色的管理權限適用於整個 Project。</p>}
  </AdminForm>;
}
