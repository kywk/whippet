import { useId, useState } from 'react';
import type { ReactNode } from 'react';
import type { FormEvent } from 'react';
import { errorMessage } from './api';
import { AGENT_KIND_LABELS, AGENT_ROLES, AGENT_ROLE_LABELS } from './agentTypes';
import type { AgentKind, AgentProbeResult, AgentRole, AgentSource, AgentSourceDraft } from './agentTypes';
import { Notice, formatDate } from './components';

export const healthText = { unchecked: '尚未測試', ok: '測試通過', failed: '測試失敗' } as const;
export const reasonText: Record<string, string> = {
  not_configured: '待設定：缺少位址、模型、母案或金鑰',
  grant_revoked: '授權已撤回，此角色目前無法使用',
  forbidden: '無權使用此來源',
  disabled: '來源已停用',
};
export function reasonLabel(reason?: string) { return reason ? reasonText[reason] ?? reason : ''; }

/** 執行位置與來源種類是兩件事：直連由 Whippet 代管，外部／Corgi 由外部端執行。 */
export function executionLabel(kind?: AgentKind) {
  if (kind === 'direct') return '執行位置：Whippet 代管（managed）';
  if (kind === 'external' || kind === 'corgi') return '執行位置：外部端委派（delegated）';
  return '執行位置：—';
}

const emptyDraft = (kind: AgentKind): AgentSourceDraft => ({
  name: '', kind, enabled: true, roles: [...AGENT_ROLES],
  config: { baseURL: '', protocol: 'responses', model: '', engine: 'builtin', secret: '', ...(kind === 'corgi' ? { project: '', accessClient: '' } : {}) },
});

interface FormProps {
  kinds: AgentKind[];
  source?: AgentSource;
  busy: boolean;
  error?: string;
  onSubmit: (draft: AgentSourceDraft) => void;
  onCancel: () => void;
}

export function AgentSourceForm({ kinds, source, busy, error, onSubmit, onCancel }: FormProps) {
  const uid = useId();
  const [draft, setDraft] = useState<AgentSourceDraft>(() => source ? {
    name: source.name, kind: source.kind, enabled: source.enabled, roles: source.roles,
    config: { baseURL: source.config.baseURL ?? '', protocol: source.config.protocol ?? 'responses', model: source.config.model ?? '', engine: source.config.engine ?? '', rotateSecret: '',
      ...(source.kind === 'corgi' ? { project: source.config.project ?? '', accessClient: source.config.accessClient ?? '' } : {}) },
  } : emptyDraft(kinds[0] ?? 'direct'));
  const direct = draft.kind === 'direct';
  const corgi = draft.kind === 'corgi';
  const set = (patch: Partial<AgentSourceDraft>) => setDraft((d) => ({ ...d, ...patch }));
  const setConfig = (patch: Partial<AgentSourceDraft['config']>) => setDraft((d) => ({ ...d, config: { ...d.config, ...patch } }));
  const toggleRole = (role: AgentRole) => set({ roles: draft.roles.includes(role) ? draft.roles.filter((r) => r !== role) : [...draft.roles, role] });
  const valid = draft.name.trim() !== '' && draft.roles.length > 0 && (!direct || (draft.config.baseURL.trim() !== '' && draft.config.model.trim() !== '' && (source ? true : Boolean(draft.config.secret))))
    && (!corgi || (draft.config.baseURL.trim() !== '' && (draft.config.project ?? '').trim() !== '' && (source ? true : Boolean(draft.config.secret))));
  function submit(event: FormEvent) {
    event.preventDefault();
    if (busy || !valid) return;
    onSubmit({ ...draft, name: draft.name.trim() });
  }
  return <form className="agent-form" onSubmit={submit} aria-label={source ? `編輯來源 ${source.name}` : '新增 Agent 來源'}>
    <div className="row">
      <label className="settings-field" htmlFor={`${uid}-name`}>名稱
        <input id={`${uid}-name`} className="text-input" value={draft.name} maxLength={80} required onChange={(e) => set({ name: e.target.value })} /></label>
      <label className="settings-field" htmlFor={`${uid}-kind`}>來源種類
        <select id={`${uid}-kind`} className="text-input" value={draft.kind} disabled={Boolean(source) || kinds.length < 2} onChange={(e) => set({ kind: e.target.value as AgentKind })}>
          {kinds.map((k) => <option key={k} value={k}>{AGENT_KIND_LABELS[k]}</option>)}</select></label>
    </div>
    {direct ? <>
      <div className="row">
        <label className="settings-field" htmlFor={`${uid}-url`}>模型位址（baseURL）
          <input id={`${uid}-url`} className="text-input" type="url" inputMode="url" value={draft.config.baseURL} placeholder="https://api.example.com/v1" required onChange={(e) => setConfig({ baseURL: e.target.value })} /></label>
        <label className="settings-field" htmlFor={`${uid}-proto`}>協定
          <select id={`${uid}-proto`} className="text-input" value={draft.config.protocol} onChange={(e) => setConfig({ protocol: e.target.value as 'responses' | 'chat_completions' })}>
            <option value="responses">responses</option><option value="chat_completions">chat_completions</option></select></label>
      </div>
      <div className="row">
        <label className="settings-field" htmlFor={`${uid}-model`}>模型
          <input id={`${uid}-model`} className="text-input" value={draft.config.model} required onChange={(e) => setConfig({ model: e.target.value })} /></label>
        <label className="settings-field" htmlFor={`${uid}-engine`}>引擎（模型迴圈）
          <input id={`${uid}-engine`} className="text-input" value={draft.config.engine} placeholder="builtin" onChange={(e) => setConfig({ engine: e.target.value })} /></label>
      </div>
      {source ? <label className="settings-field" htmlFor={`${uid}-rotate`}>輪替金鑰（留空沿用現有金鑰）
          <input id={`${uid}-rotate`} className="text-input" type="password" autoComplete="new-password" value={draft.config.rotateSecret ?? ''} onChange={(e) => setConfig({ rotateSecret: e.target.value })} />
          <span className="hint">目前{source.config.credentialConfigured ? '已設定金鑰' : '尚未設定金鑰'}；金鑰只寫入，不會再顯示。</span></label>
        : <label className="settings-field" htmlFor={`${uid}-secret`}>API 金鑰
          <input id={`${uid}-secret`} className="text-input" type="password" autoComplete="new-password" required value={draft.config.secret ?? ''} onChange={(e) => setConfig({ secret: e.target.value })} />
          <span className="hint">金鑰只寫入，不會再顯示。</span></label>}
    </> : corgi ? <>
      <div className="row">
        <label className="settings-field" htmlFor={`${uid}-gw`}>Corgi Gateway 位址（保留部署前綴，省略 /v1）
          <input id={`${uid}-gw`} className="text-input" type="url" inputMode="url" value={draft.config.baseURL} placeholder="https://corgi.example.com" required onChange={(e) => setConfig({ baseURL: e.target.value })} /></label>
        <label className="settings-field" htmlFor={`${uid}-proj`}>母案（專案代稱或 prj_ ID）
          <input id={`${uid}-proj`} className="text-input" value={draft.config.project ?? ''} required onChange={(e) => setConfig({ project: e.target.value.trim() })} /></label>
      </div>
      <label className="settings-field" htmlFor={`${uid}-ac`}>Access Client 識別碼（選填，僅供記錄）
        <input id={`${uid}-ac`} className="text-input" value={draft.config.accessClient ?? ''} onChange={(e) => setConfig({ accessClient: e.target.value.trim() })} /></label>
      <label className="settings-field" htmlFor={`${uid}-key`}>{source ? 'Workspace API Key 輪替（留空沿用現有）' : 'Workspace API Key'}
        <input id={`${uid}-key`} className="text-input" type="password" autoComplete="new-password" required={!source}
          value={(source ? draft.config.rotateSecret : draft.config.secret) ?? ''} onChange={(e) => setConfig(source ? { rotateSecret: e.target.value } : { secret: e.target.value })} />
        <span className="hint">{source ? `目前${source.config.credentialConfigured ? '已設定金鑰' : '尚未設定金鑰'}；` : ''}金鑰只寫入，不會再顯示。母案改變 Gateway、專案或 Access Client 時，若已有工作區子案映射會被拒絕並列出影響清單。</span></label>
    </> : <p className="hint">外部 Agent 需配對後才能領件。這裡只登記來源與可服務的角色；建立後在來源卡片簽發一次性配對碼。</p>}
    <fieldset><legend>可服務的角色</legend>
      {AGENT_ROLES.map((role) => <label key={role} className="agent-check"><input type="checkbox" checked={draft.roles.includes(role)} onChange={() => toggleRole(role)} />{AGENT_ROLE_LABELS[role]}</label>)}
    </fieldset>
    <label className="agent-check"><input type="checkbox" checked={draft.enabled} onChange={(e) => set({ enabled: e.target.checked })} />啟用此來源</label>
    {error ? <div role="alert"><Notice message={error} /></div> : null}
    <div className="action-row">
      <button type="submit" className="button primary" disabled={busy || !valid}>{busy ? '儲存中…' : source ? '儲存新版本' : '建立來源'}</button>
      <button type="button" className="button secondary" disabled={busy} onClick={onCancel}>取消</button>
    </div>
  </form>;
}

interface ListProps {
  sources: AgentSource[];
  canManage: (source: AgentSource) => boolean;
  kindsFor: (source: AgentSource) => AgentKind[];
  busyId?: string;
  onEdit: (source: AgentSource, draft: AgentSourceDraft) => Promise<string | undefined>;
  onToggle: (source: AgentSource) => void;
  onProbe: (source: AgentSource) => Promise<AgentProbeResult>;
  scopeLabel?: (source: AgentSource) => string;
  /** 來源卡片底部的擴充區（外部 Agent 的配對與個體）。 */
  renderExtra?: (source: AgentSource) => ReactNode;
}

export function AgentSourceList({ sources, canManage, kindsFor, busyId, onEdit, onToggle, onProbe, scopeLabel, renderExtra }: ListProps) {
  const [editing, setEditing] = useState<string>();
  const [editError, setEditError] = useState<string>();
  const [probe, setProbe] = useState<Record<string, { pending?: boolean; result?: AgentProbeResult; error?: string }>>({});
  async function runProbe(source: AgentSource) {
    setProbe((p) => ({ ...p, [source.id]: { pending: true } }));
    try { const result = await onProbe(source); setProbe((p) => ({ ...p, [source.id]: { result } })); }
    catch (cause) { setProbe((p) => ({ ...p, [source.id]: { error: errorMessage(cause) } })); }
  }
  if (!sources.length) return <p className="muted" role="status">尚無 Agent 來源。</p>;
  return <ul className="agent-source-list">
    {sources.map((source) => {
      const manage = canManage(source);
      const state = probe[source.id];
      return <li key={source.id}>
        <div className="agent-source-head">
          <strong>{source.name}</strong>
          <span className="ds-status">{AGENT_KIND_LABELS[source.kind]}</span>
          {scopeLabel ? <span className="ds-status">{scopeLabel(source)}</span> : null}
          <span className="ds-status" data-tone={source.enabled ? 'success' : undefined}>{source.enabled ? '啟用' : '停用'}</span>
          <span className="ds-status" data-tone={source.configured ? 'success' : 'warning'}>{source.configured ? '已設定' : '待設定'}</span>
        </div>
        <dl className="agent-facts">
          <div><dt>模型</dt><dd>{source.config.model ?? '—'}{source.config.protocol ? `（${source.config.protocol}）` : ''}</dd></div>
          <div><dt>引擎</dt><dd>{source.config.engine || '—'}</dd></div>
          <div><dt>位址</dt><dd>{source.config.baseURL ?? '—'}</dd></div>
          {source.kind === 'corgi' ? <div><dt>母案</dt><dd>{source.config.project ?? '—'}</dd></div> : null}
          <div><dt>金鑰</dt><dd>{source.kind === 'direct' || source.kind === 'corgi' ? source.config.credentialConfigured ? '已設定（不顯示）' : '未設定' : '—'}</dd></div>
          <div><dt>角色</dt><dd>{source.roles.map((r) => AGENT_ROLE_LABELS[r]).join('、') || '—'}</dd></div>
          <div><dt>版本</dt><dd>v{source.version} · rev {source.revision} · {formatDate(source.updatedAt)}</dd></div>
          <div><dt>健康</dt><dd className={source.health === 'failed' ? 'agent-status-bad' : undefined}>{healthText[source.health]}{source.reason ? `（${reasonLabel(source.reason)}）` : ''}</dd></div>
          <div><dt>{executionLabel(source.kind)}</dt><dd /></div>
        </dl>
        {manage ? <div className="action-row">
          {source.kind !== 'corgi' ? <button type="button" className="button secondary" disabled={Boolean(busyId) || state?.pending} onClick={() => void runProbe(source)} aria-label={`測試能力（${source.name}）`}>{state?.pending ? '測試中…' : '測試能力'}</button> : null}
          <button type="button" className="button secondary" disabled={Boolean(busyId)} onClick={() => { setEditing(editing === source.id ? undefined : source.id); setEditError(undefined); }} aria-expanded={editing === source.id} aria-label={`編輯（${source.name}）`}>編輯</button>
          <button type="button" className="button secondary" disabled={Boolean(busyId)} onClick={() => onToggle(source)} aria-label={`${source.enabled ? '停用' : '啟用'}（${source.name}）`}>{source.enabled ? '停用' : '啟用'}</button>
        </div> : null}
        <div role="status" aria-live="polite">
          {state?.error ? <p className="blocked-hint">{state.error}</p> : null}
          {state?.result ? <ul className="agent-probe" aria-label="測試結果">
            {state.result.items.map((item) => <li key={item.check}>{item.check}：{item.status === 'ok' ? '通過' : item.status === 'failed' ? '失敗' : '不支援'}{item.reason ? `（${item.reason}）` : ''}{item.latencyMs ? ` · ${item.latencyMs} ms` : ''}</li>)}
            <li>追蹤碼 {state.result.traceId} · {formatDate(state.result.checkedAt)}</li>
          </ul> : null}
        </div>
        {manage && editing === source.id ? <AgentSourceForm kinds={kindsFor(source)} source={source} busy={busyId === source.id} error={editError}
          onCancel={() => setEditing(undefined)}
          onSubmit={(draft) => { void onEdit(source, draft).then((err) => { setEditError(err); if (!err) setEditing(undefined); }); }} /> : null}
        {renderExtra?.(source)}
      </li>;
    })}
  </ul>;
}
