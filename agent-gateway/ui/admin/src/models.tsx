import { useCallback, useState } from 'react';
import { Button, DataTable, EmptyState, Field, StatusBadge } from '@agent-gateway/ui';
import { AdminError } from './api';
import type { AdminClient, Model, ModelSettings } from './api';
import { AdminForm, field, idHint, identifier, Panel, ReadFeedback, TextField, useAdminRead } from './components';

export function ProjectModels({ client, projectId }: { client: AdminClient; projectId: string }) {
  const resource = useAdminRead(useCallback(signal => client.models(projectId, signal), [client, projectId]));
  const [editing, setEditing] = useState<Model | 'new'>();
  const [message, setMessage] = useState('');
  const locked = Boolean(editing || resource.loading || resource.error);
  return <Panel title="模型與憑證" flush actions={<Button compact variant="primary" disabled={locked}
    onClick={() => { setEditing('new'); setMessage(''); }}>新增模型</Button>}>
    <div className="ag-panel-body ag-stack">
      <p className="ag-hint">設定 Chat Completions 端點及模型憑證，再把模型加入 Project 的啟用政策。</p>
      <ReadFeedback resource={resource} label="模型" />
      {message ? <p className="admin-success" role="status">{message}</p> : null}
      {editing ? <ModelForm key={editing === 'new' ? 'new' : editing.id} model={editing === 'new' ? undefined : editing}
        onCancel={() => setEditing(undefined)} onSave={async (id, settings) => {
          if (editing === 'new' && resource.data?.some(item => item.id === id)) throw new AdminError(409);
          const saved = await client.saveModel(projectId, id, settings);
          const models = resource.data ?? [];
          resource.replace(editing === 'new' ? [...models, saved] : models.map(item => item.id === id ? saved : item));
          setEditing(undefined);
          setMessage(`已儲存模型「${saved.name}」。`);
        }} /> : null}
    </div>
    {resource.data?.length ? <DataTable caption="Project 模型">
      <thead><tr><th scope="col">模型</th><th scope="col">Chat Completions 端點</th><th scope="col">狀態</th><th scope="col">憑證</th><th scope="col">操作</th></tr></thead>
      <tbody>{resource.data.map(model => <tr key={model.id}>
        <td><strong>{model.name}</strong><code className="admin-subline">{model.id}</code><code className="admin-subline">{model.model}</code></td>
        <td><code>{model.endpoint}</code></td>
        <td><StatusBadge tone={model.enabled ? 'success' : 'neutral'}>{model.enabled ? '已啟用' : '已停用'}</StatusBadge></td>
        <td><StatusBadge tone={model.credential_configured ? 'success' : 'neutral'}>{model.credential_configured ? '已設定' : '尚未設定'}</StatusBadge></td>
        <td><Button compact aria-label={`編輯模型 ${model.id}`} disabled={locked} onClick={() => { setEditing(model); setMessage(''); }}>編輯</Button></td>
      </tr>)}</tbody>
    </DataTable> : resource.data && !editing ? <EmptyState title="尚無模型" text="新增模型後可設定憑證與作業政策。" heading="h3" /> : null}
  </Panel>;
}

function ModelForm({ model, onCancel, onSave }: { model?: Model; onCancel: () => void; onSave: (id: string, values: ModelSettings) => Promise<void> }) {
  const [credentialMode, setCredentialMode] = useState('keep');
  return <AdminForm title={model ? `編輯 ${model.id}` : '新增模型設定'} submit="儲存模型" onCancel={onCancel}
    onSave={async (data, form) => {
      const settings: ModelSettings = {
        name: field(data, 'name').trim(), endpoint: field(data, 'endpoint'), model: field(data, 'model').trim(), enabled: data.has('enabled'),
      };
      const credential = field(data, 'credential');
      if (model && credentialMode === 'clear') settings.credential = '';
      else if (credential) settings.credential = credential;
      const input = form.elements.namedItem('credential');
      if (input instanceof HTMLInputElement) input.value = '';
      await onSave(model?.id ?? field(data, 'id'), settings);
    }}>
    {model ? null : <TextField label="模型 ID" name="id" required hint={idHint} {...identifier} />}
    <TextField label="名稱" name="name" required defaultValue={model?.name} />
    <TextField label="供應商模型名稱" name="model" required spellCheck={false} defaultValue={model?.model} />
    <TextField label="Chat Completions URL" name="endpoint" type="url" required spellCheck={false} defaultValue={model?.endpoint} />
    <label className="admin-check"><input type="checkbox" name="enabled" defaultChecked={model?.enabled ?? true} />啟用模型</label>
    {model ? <Field label="模型憑證">{control => <select {...control} name="credential_mode" value={credentialMode}
      onChange={event => setCredentialMode(event.currentTarget.value)}>
      <option value="keep">沿用目前設定</option>
      <option value="replace">設定新憑證</option>
      {model.credential_configured ? <option value="clear">清除現有憑證</option> : null}
    </select>}</Field> : null}
    {!model || credentialMode === 'replace' ? <TextField label="供應商憑證" name="credential" type="password"
      autoComplete="new-password" required={credentialMode === 'replace'} /> : null}
  </AdminForm>;
}
