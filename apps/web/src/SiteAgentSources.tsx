import { useCallback, useEffect, useState } from 'react';
import { ApiError, errorMessage } from './api';
import { AGENT_ROLES, AGENT_ROLE_LABELS } from './agentTypes';
import type { AgentAdminApi, AgentPolicyView, AgentRole, AgentSource, AgentSourceDraft } from './agentTypes';
import { AgentInstances } from './AgentInstances';
import { CorgiParentPanel } from './CorgiParent';
import { AgentSourceForm, AgentSourceList } from './AgentSources';
import { Loading, Notice } from './components';
import { useResource } from './hooks';
import type { WorkspaceDetail } from './types';
import './agent.css';

interface Props { api: AgentAdminApi; workspaces: WorkspaceDetail[]; canManage: boolean }

const conflict = (cause: unknown) => cause instanceof ApiError && cause.code === 'revision_conflict';
const CONFLICT_TEXT = '設定已被其他人更新，已重新載入最新內容。請確認後再儲存。';

export function SiteAgentSources({ api, workspaces, canManage }: Props) {
  const load = useCallback(async (signal: AbortSignal) => {
    const [sources, policy] = await Promise.all([api.listSources(undefined, signal), api.getPolicy(signal)]);
    return { sources, policy };
  }, [api]);
  const resource = useResource(load, true);
  const { data, loading, error, retry } = resource;
  const [creating, setCreating] = useState(false);
  const [busy, setBusy] = useState<string>();
  const [formError, setFormError] = useState<string>();
  const [notice, setNotice] = useState<string>();
  const [policyDraft, setPolicyDraft] = useState<AgentPolicyView>();
  const [origins, setOrigins] = useState('');
  useEffect(() => {
    if (data?.policy) { setPolicyDraft(structuredClone(data.policy)); setOrigins(data.policy.policy.allowedOrigins.join('\n')); }
  }, [data?.policy]);

  const sources = data?.sources ?? [];
  const dirty = Boolean(data && policyDraft && JSON.stringify({ ...policyDraft, policy: { ...policyDraft.policy, allowedOrigins: origins.split('\n').map((s) => s.trim()).filter(Boolean) } }) !== JSON.stringify(data.policy));

  async function guarded(key: string, action: () => Promise<void>): Promise<string | undefined> {
    setBusy(key); setNotice(undefined);
    try { await action(); retry(); return undefined; }
    catch (cause) {
      if (conflict(cause)) { retry(); setNotice(CONFLICT_TEXT); return CONFLICT_TEXT; }
      return errorMessage(cause);
    } finally { setBusy(undefined); }
  }

  async function create(draft: AgentSourceDraft) {
    setFormError(await guarded('create', async () => { await api.createSource(undefined, draft); setCreating(false); }));
  }
  const edit = (source: AgentSource, draft: AgentSourceDraft) => guarded(source.id, async () => {
    await api.updateSource(undefined, source.id, source.revision, { name: draft.name, enabled: draft.enabled, roles: draft.roles, config: draft.config });
  });
  const toggle = (source: AgentSource) => { void guarded(source.id, async () => { await api.updateSource(undefined, source.id, source.revision, { enabled: !source.enabled }); }).then((err) => err && setNotice(err)); };

  async function savePolicy() {
    if (!policyDraft || !dirty) return;
    const next: AgentPolicyView = { ...policyDraft, policy: { ...policyDraft.policy, allowedOrigins: origins.split('\n').map((s) => s.trim()).filter(Boolean) } };
    const err = await guarded('policy', async () => { await api.putPolicy(next); setNotice('政策已儲存；撤回的授權已立即生效。'); });
    if (err && err !== CONFLICT_TEXT) setNotice(err);
  }

  function setDefault(role: AgentRole, value: string) {
    setPolicyDraft((p) => p && { ...p, defaults: { ...p.defaults, [role]: value || null } });
  }
  function toggleGrant(sourceId: string, workspaceId: string, role: AgentRole) {
    setPolicyDraft((p) => {
      if (!p) return p;
      const grants = p.grants.map((g) => ({ ...g, workspaces: g.workspaces.map((w) => ({ ...w })) }));
      let entry = grants.find((g) => g.sourceId === sourceId);
      if (!entry) { entry = { sourceId, workspaces: [] }; grants.push(entry); }
      let ws = entry.workspaces.find((w) => w.workspaceId === workspaceId);
      if (!ws) { ws = { workspaceId, roles: [] }; entry.workspaces.push(ws); }
      ws.roles = ws.roles.includes(role) ? ws.roles.filter((r) => r !== role) : [...ws.roles, role];
      entry.workspaces = entry.workspaces.filter((w) => w.roles.length > 0);
      return { ...p, grants };
    });
  }
  const granted = (sourceId: string, workspaceId: string, role: AgentRole) =>
    Boolean(policyDraft?.grants.find((g) => g.sourceId === sourceId)?.workspaces.find((w) => w.workspaceId === workspaceId)?.roles.includes(role));

  if (error && !data) return <section className="access-view"><h1>Agent 來源</h1><Notice message={error} retry={retry} /></section>;
  if (!data || !policyDraft) return <section className="access-view"><h1>Agent 來源</h1><Loading text="正在載入 Agent 來源…" /></section>;

  return <section className="access-view">
    <header className="access-view-header">
      <div><h1 tabIndex={-1}>Agent 來源</h1>
        <p className="muted">來源決定誰提供模型或 Agent；引擎是模型迴圈設定；執行位置是 Whippet 代管或外部端委派。三者分開設定。{canManage ? '' : '（唯讀：全站來源與憑證由 Super Admin 管理。）'}</p></div>
      {canManage ? <div className="action-row"><button type="button" className="button primary" disabled={creating || Boolean(busy)} onClick={() => { setCreating(true); setFormError(undefined); }}>新增來源</button></div> : null}
    </header>
    <div role="status" aria-live="polite">{notice ? <Notice message={notice} /> : null}{error ? <Notice message={error} retry={retry} /> : null}{loading ? <span className="muted">更新中…</span> : null}</div>

    <div className="agent-section">
      <h2>全站來源</h2>
      {creating && canManage ? <AgentSourceForm kinds={['direct', 'external', 'corgi']} busy={busy === 'create'} error={formError} onCancel={() => setCreating(false)} onSubmit={(d) => void create(d)} /> : null}
      <AgentSourceList sources={sources} canManage={() => canManage} kindsFor={(s) => [s.kind]} busyId={busy} onEdit={edit} onToggle={toggle}
        renderExtra={(s) => s.kind === 'external' ? <AgentInstances api={api} source={s} workspaces={workspaces.map((w) => ({ id: w.id, name: w.name }))} canManage={canManage} /> : s.kind === 'corgi' ? <CorgiParentPanel api={api} source={s} canManage={canManage} /> : null}
        onProbe={(s) => api.probeSource(undefined, s.id, s.kind === 'direct' ? ['model', 'tool'] : s.kind === 'corgi' ? [] : ['handshake']).then((r) => { retry(); return r; })} />
    </div>

    <div className="agent-section">
      <h2>兩角色預設</h2>
      <p className="hint">新建的 Workspace 會複製這裡的預設；修改預設不會改動既有 Workspace 的指派。</p>
      <div className="agent-form"><div className="row">
        {AGENT_ROLES.map((role) => <label key={role} className="settings-field">{AGENT_ROLE_LABELS[role]}預設來源
          <select className="text-input" disabled={!canManage || busy === 'policy'} value={policyDraft.defaults[role] ?? ''} onChange={(e) => setDefault(role, e.target.value)}>
            <option value="">未設定</option>
            {sources.filter((s) => s.enabled && s.roles.includes(role)).map((s) => <option key={s.id} value={s.id}>{s.name}</option>)}
          </select></label>)}
      </div></div>
    </div>

    <div className="agent-section">
      <h2>共用範圍與政策</h2>
      <p className="hint">勾選代表該全站來源可在該 Workspace 擔任該角色。取消勾選並儲存後立即生效，進行中的工作會重新驗證。</p>
      <div className="agent-grid-scroll"><table className="agent-grid">
        <caption className="sr-only">全站來源的 Workspace 授權</caption>
        <thead><tr><th scope="col">來源</th>{workspaces.map((w) => <th scope="col" key={w.id}>{w.name}</th>)}</tr></thead>
        <tbody>{sources.length === 0 ? <tr><td colSpan={workspaces.length + 1}>尚無全站來源。</td></tr> : sources.map((s) => <tr key={s.id}>
          <th scope="row">{s.name}</th>
          {workspaces.map((w) => <td key={w.id}>{AGENT_ROLES.filter((r) => s.roles.includes(r)).map((role) =>
            <label key={role} className="agent-check"><input type="checkbox" disabled={!canManage || busy === 'policy'} checked={granted(s.id, w.id, role)} onChange={() => toggleGrant(s.id, w.id, role)} aria-label={`${s.name} 在 ${w.name} 擔任${AGENT_ROLE_LABELS[role]}`} />{AGENT_ROLE_LABELS[role]}</label>)}</td>)}
        </tr>)}</tbody>
      </table></div>
      <div className="agent-form">
        <label className="agent-check"><input type="checkbox" disabled={!canManage} checked={policyDraft.policy.allowWorkspaceDirect} onChange={(e) => setPolicyDraft({ ...policyDraft, policy: { ...policyDraft.policy, allowWorkspaceDirect: e.target.checked } })} />允許工作區管理員自建私有直連模型</label>
        <label className="agent-check"><input type="checkbox" disabled={!canManage} checked={policyDraft.policy.allowWorkspaceExternal} onChange={(e) => setPolicyDraft({ ...policyDraft, policy: { ...policyDraft.policy, allowWorkspaceExternal: e.target.checked } })} />允許工作區管理員自建私有外部 Agent</label>
        <label className="settings-field">允許的內網位置（每行一個 origin）
          <textarea className="text-input" rows={3} disabled={!canManage} value={origins} onChange={(e) => setOrigins(e.target.value)} /></label>
      </div>
      {canManage ? <div className="action-row">
        <button type="button" className="button primary" disabled={!dirty || busy === 'policy'} onClick={() => void savePolicy()}>{busy === 'policy' ? '儲存中…' : '儲存預設、授權與政策'}</button>
        <button type="button" className="button secondary" disabled={!dirty || busy === 'policy'} onClick={() => { setPolicyDraft(structuredClone(data.policy)); setOrigins(data.policy.policy.allowedOrigins.join('\n')); }}>還原</button>
        {dirty ? <span className="muted" role="status">有未儲存的變更</span> : null}
      </div> : null}
    </div>
  </section>;
}
