import { useCallback, useId, useState } from 'react';
import { Button, DataTable, EmptyState, Field, PageHeader, StatusBadge } from '@agent-gateway/ui';
import type { BadgeTone } from '@agent-gateway/ui';
import type { AdminClient, GatewayNode, NodeSettings } from './api';
import { AdminForm, DateTime, field, idHint, identifier, IdentifierList, ids, OneTimeToken, Panel, ReadFeedback, TextAreaField, TextField, useAdminRead } from './components';

const health: Record<GatewayNode['status'], { label: string; tone: BadgeTone }> = {
  online: { label: '在線', tone: 'success' },
  busy: { label: '忙碌', tone: 'active' },
  draining: { label: '排空中', tone: 'active' },
  offline: { label: '離線', tone: 'neutral' },
};

const seatRefreshMs = 5000;

export function NodesPage({ client }: { client: AdminClient }) {
  const resource = useAdminRead(client.nodes, seatRefreshMs);
  const [editing, setEditing] = useState<GatewayNode | 'new'>();
  const [issued, setIssued] = useState<{ node: GatewayNode; token: string }>();
  const [message, setMessage] = useState('');
  const locked = Boolean(issued || editing || resource.loading || resource.error);
  return <>
    <PageHeader title="執行節點" description="配置 Manager 與 Worker 的資源池、席位及 Project 授權。"
      actions={<Button variant="primary" disabled={locked} onClick={() => { setEditing('new'); setMessage(''); }}>登錄節點</Button>} />
    {issued ? <OneTimeToken key={issued.node.node_id} title={`節點「${issued.node.name}」的憑證`} token={issued.token} onDismiss={() => setIssued(undefined)} /> : null}
    {message ? <p className="admin-success" role="status">{message}</p> : null}
    {editing ? <Panel title={editing === 'new' ? '登錄節點' : editing.name}>
      <NodeForm key={editing === 'new' ? 'new' : editing.node_id} node={editing === 'new' ? undefined : editing}
        onCancel={() => setEditing(undefined)} onSave={async (id, settings, enabled) => {
          if (editing === 'new') setIssued(await client.createNode({ id, ...settings }));
          else {
            const saved = await client.updateNode(id, { ...settings, enabled });
            setMessage(`已儲存節點「${saved.name}」。`);
          }
          setEditing(undefined);
          resource.reload();
        }} />
    </Panel> : null}
    <ResourcePoolPanel client={client} poolIds={[...new Set(resource.data?.map(node => node.pool_id))].sort()} onSaved={resource.reload} />
    <ReadFeedback resource={resource} label="執行節點" />
    {resource.data ? <Panel title="節點清單" flush actions={<Button compact disabled={resource.loading} onClick={resource.reload}>重新整理</Button>}>
      {resource.data.length ? <DataTable caption="執行節點清單">
        <thead><tr><th scope="col">節點</th><th scope="col">資源池／Project</th><th scope="col">狀態</th><th scope="col">有效席位／節點上限</th>
          <th scope="col">最後心跳</th><th scope="col">操作</th></tr></thead>
        <tbody>{resource.data.map(node => {
          const state = node.enabled ? health[node.status] : { label: '已停用', tone: 'neutral' as const };
          return <tr key={node.node_id}>
            <td><strong>{node.name}</strong><code className="admin-subline">{node.node_id}</code>
              <span className="admin-subline ag-hint">{node.kind === 'manager' ? 'Manager' : 'Worker'} · {node.mode === 'managed' ? '受管' : '自管'}</span>
              {node.ready_model_ids?.length || node.capabilities?.length ? <details className="admin-details">
                <summary>能力與就緒模型</summary>
                <dl><div><dt>能力</dt><dd><IdentifierList values={node.capabilities} /></dd></div>
                  <div><dt>就緒模型</dt><dd><IdentifierList values={node.ready_model_ids} /></dd></div></dl>
              </details> : null}</td>
            <td><code>{node.pool_id}</code><IdentifierList values={node.project_ids} /></td>
            <td><StatusBadge tone={state.tone}>{state.label}</StatusBadge></td>
            <td>{node.available_slots}／{node.capacity}</td>
            <td><DateTime value={node.last_heartbeat_at} /></td>
            <td><Button compact disabled={locked} aria-label={`編輯節點 ${node.node_id}`} onClick={() => { setEditing(node); setMessage(''); }}>編輯</Button></td>
          </tr>;
        })}</tbody>
      </DataTable> : <EmptyState title="尚無執行節點" text="登錄節點後，將憑證部署到執行環境完成報到。" heading="h3" />}
    </Panel> : null}
  </>;
}

function ResourcePoolPanel({ client, poolIds, onSaved }: {
  client: AdminClient; poolIds: string[]; onSaved: () => void;
}) {
  const listId = useId();
  const [lookup, setLookup] = useState<{ id: string }>();
  return <Panel title="實體資源池">
    <div className="ag-stack">
      <search>
        <form className="admin-pool-lookup" aria-label="查詢資源池" method="get" onSubmit={event => {
          event.preventDefault();
          setLookup({ id: field(new FormData(event.currentTarget), 'pool_id') });
        }}>
          <TextField label="資源池 ID" name="pool_id" required {...identifier} list={listId}
            hint="可選擇現有節點的資源池，或輸入新資源池的 ID。" />
          <datalist id={listId}>{poolIds.map(id => <option key={id} value={id} />)}</datalist>
          <Button type="submit">查詢資源池</Button>
        </form>
      </search>
      {lookup ? <ResourcePoolEditor key={lookup.id} client={client} lookup={lookup} onSaved={onSaved} /> : null}
    </div>
  </Panel>;
}

function ResourcePoolEditor({ client, lookup, onSaved }: {
  client: AdminClient; lookup: { id: string }; onSaved: () => void;
}) {
  const resource = useAdminRead(useCallback(signal => client.resourcePool(lookup.id, signal), [client, lookup]), seatRefreshMs);
  const [success, setSuccess] = useState('');
  const pool = resource.data;
  return <>
    <ReadFeedback resource={resource} label="資源池" />
    {pool ? <>
      <div className="ag-actions">
        <code>{pool.pool_id}</code>
        {pool.capacity === 0 ? <StatusBadge tone="active">暫停新派工</StatusBadge> : null}
      </div>
      <dl className="admin-pool-stats">
        <div><dt>池總容量</dt><dd>{pool.capacity ?? '未設上限'}</dd></div>
        <div><dt>已用席位</dt><dd>{pool.occupied_slots}</dd></div>
        <div><dt>池內可用席位</dt><dd>{pool.available_slots ?? '依節點及 Project 限制'}</dd></div>
      </dl>
      <AdminForm title="設定池總容量" submit="儲存容量" success={success} onSave={async data => {
        setSuccess('');
        const value = field(data, 'capacity');
        const saved = await client.saveResourcePool(pool.pool_id, value === '' ? null : Number(value));
        resource.replace(saved);
        resource.reload();
        onSaved();
        setSuccess(saved.capacity === null ? '已取消池容量上限。' : `已儲存池總容量 ${saved.capacity}。`);
      }}>
        <TextField label="池總容量" name="capacity" type="number" min={0} max={2_147_483_647} step={1}
          defaultValue={pool.capacity ?? ''} hint="同池節點共用席位。留空可取消上限。輸入 0 會暫停新派工，已保留的席位仍計入使用量。" />
      </AdminForm>
    </> : null}
  </>;
}

function NodeForm({ node, onCancel, onSave }: {
  node?: GatewayNode; onCancel: () => void; onSave: (id: string, values: NodeSettings, enabled: boolean) => Promise<void>;
}) {
  return <AdminForm title={node ? '編輯節點設定' : '新增節點設定'} submit={node ? '儲存節點' : '登錄並核發憑證'} onCancel={onCancel}
    onSave={data => onSave(node?.node_id ?? field(data, 'id'), {
      name: field(data, 'name').trim(),
      kind: field(data, 'kind') === 'manager' ? 'manager' : 'worker',
      mode: field(data, 'mode') === 'self_managed' ? 'self_managed' : 'managed',
      pool_id: field(data, 'pool_id'),
      capacity: Number(field(data, 'capacity')),
      project_ids: ids(data, 'project_ids'),
    }, data.has('enabled'))}>
    {node ? null : <TextField label="節點 ID" name="id" required hint={idHint} {...identifier} />}
    <TextField label="名稱" name="name" required defaultValue={node?.name} />
    <div className="admin-numeric">
      <Field label="節點類型" required>{control => <select {...control} name="kind" defaultValue={node?.kind ?? 'worker'}>
        <option value="worker">Worker</option><option value="manager">Manager</option>
      </select>}</Field>
      <Field label="管理模式" required>{control => <select {...control} name="mode" defaultValue={node?.mode ?? 'managed'}>
        <option value="managed">受管</option><option value="self_managed">自管</option>
      </select>}</Field>
    </div>
    <TextField label="資源池 ID" name="pool_id" required {...identifier} defaultValue={node?.pool_id} />
    <TextField label="席位總數" name="capacity" type="number" min={1} step={1} required defaultValue={node?.capacity ?? 1} />
    <TextAreaField label="授權 Project ID" name="project_ids" rows={3} hint="每行填一個識別碼，也可用逗號分隔。" defaultValue={node?.project_ids?.join('\n')} />
    {node ? <label className="admin-check"><input type="checkbox" name="enabled" defaultChecked={node.enabled} />啟用節點</label> : null}
  </AdminForm>;
}
