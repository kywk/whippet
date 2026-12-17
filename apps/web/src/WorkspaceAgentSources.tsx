import { useCallback, useEffect, useRef, useState } from 'react';
import { ApiError, errorMessage } from './api';
import { AGENT_ROLES, AGENT_ROLE_LABELS } from './agentTypes';
import type { AgentAdminApi, AgentRole, AgentSource, AgentSourceDraft } from './agentTypes';
import { AgentInstances } from './AgentInstances';
import { WorkspaceCorgiLink } from './CorgiLink';
import { AgentSourceForm, AgentSourceList, executionLabel, reasonLabel } from './AgentSources';
import { Loading, Notice } from './components';
import { useResource } from './hooks';
import './agent.css';

interface Props { api: AgentAdminApi; workspaceId: string; canManage: boolean; active: boolean }

const CONFLICT_TEXT = '指派已被其他人更新，已重新載入最新內容；你的選擇已清除，請重新確認後再儲存。';
const stateText = { assigned: '已指派', pending_setup: '待設定', unassigned: '未指派' } as const;

export function WorkspaceAgentSources({ api, workspaceId, canManage, active }: Props) {
  const load = useCallback(async (signal: AbortSignal) => {
    const assignments = await api.getAssignments(workspaceId, signal);
    const sources = canManage ? await api.listSources(workspaceId, signal) : [];
    return { assignments, sources };
  }, [api, workspaceId, canManage]);
  const { data, error, loading, retry } = useResource(load, true);
  const [draft, setDraft] = useState<Partial<Record<AgentRole, string | null>>>({});
  const [busy, setBusy] = useState<string>();
  const [notice, setNotice] = useState<string>();
  const [creating, setCreating] = useState(false);
  const [formError, setFormError] = useState<string>();
  const wasActive = useRef(active);
  useEffect(() => { if (active && !wasActive.current) retry(); wasActive.current = active; }, [active, retry]);
  useEffect(() => { setDraft({}); }, [data?.assignments.revision]);

  if (error && !data) return <section className="agent-section" aria-label="Agent 來源與角色指派"><h3>Agent 來源與角色指派</h3><Notice message={error} retry={retry} /></section>;
  if (!data) return <section className="agent-section" aria-label="Agent 來源與角色指派"><h3>Agent 來源與角色指派</h3><Loading text="正在載入 Agent 指派…" /></section>;

  const { assignments, sources } = data;
  const dirty = AGENT_ROLES.some((role) => role in draft && (draft[role] ?? null) !== (assignments.assignments.find((a) => a.role === role)?.sourceId ?? null));

  async function run(key: string, action: () => Promise<void>): Promise<string | undefined> {
    setBusy(key); setNotice(undefined);
    try { await action(); retry(); return undefined; }
    catch (cause) {
      if (cause instanceof ApiError && cause.code === 'revision_conflict') { setDraft({}); retry(); setNotice(CONFLICT_TEXT); return CONFLICT_TEXT; }
      return errorMessage(cause);
    } finally { setBusy(undefined); }
  }

  async function save() {
    const items = AGENT_ROLES.filter((role) => role in draft).map((role) => ({ role, sourceId: draft[role] ?? null }));
    const err = await run('assign', async () => { const saved = await api.putAssignments(workspaceId, assignments.revision, items); setNotice(saved.linkId ? '指派已儲存；已登記 Corgi 子案建立請求，系統會在背景建立，狀態見下方「Corgi 子案」。' : '指派已儲存。'); });
    if (err && err !== CONFLICT_TEXT) setNotice(err);
  }
  async function create(d: AgentSourceDraft) {
    setFormError(await run('create', async () => { await api.createSource(workspaceId, d); setCreating(false); }));
  }
  const edit = (source: AgentSource, d: AgentSourceDraft) => run(source.id, async () => {
    await api.updateSource(workspaceId, source.id, source.revision, { name: d.name, enabled: d.enabled, roles: d.roles, config: d.config });
  });
  const toggle = (source: AgentSource) => { void run(source.id, async () => { await api.updateSource(workspaceId, source.id, source.revision, { enabled: !source.enabled }); }).then((e) => e && setNotice(e)); };
  const owned = (s: AgentSource) => s.scope === 'workspace' && s.ownerWorkspaceId === workspaceId;

  return <section className="agent-section" aria-label="Agent 來源與角色指派">
    <h3>Agent 來源與角色指派</h3>
    <p className="hint">來源＝誰提供模型或 Agent；引擎＝模型迴圈 profile（見下方「Agent Runtime」）；執行位置＝Whippet 代管或外部端委派。{canManage ? '' : '你可檢視目前生效的來源，但不能變更。'}</p>
    <div role="status" aria-live="polite">{notice ? <Notice message={notice} /> : null}{error ? <Notice message={error} retry={retry} /> : null}{loading ? <span className="muted">更新中…</span> : null}</div>
    {AGENT_ROLES.map((role) => {
      const view = assignments.assignments.find((a) => a.role === role);
      const options = sources.filter((s) => s.roles.includes(role) && (s.enabled || s.id === view?.sourceId));
      const selected = role in draft ? draft[role] ?? '' : view?.sourceId ?? '';
      const problem = view && view.state !== 'unassigned' && !view.usable;
      return <div className="agent-role-card" key={role}>
        <strong>{AGENT_ROLE_LABELS[role]}</strong>
        <dl className="layers">
          <div><dt>有效來源</dt><dd>{view?.sourceName ?? '—'}{view?.sourceVersion ? `（v${view.sourceVersion}）` : ''}</dd></div>
          <div><dt>狀態</dt><dd className={problem ? 'agent-status-bad' : undefined}>{view ? stateText[view.state] : '—'}{problem ? `：${reasonLabel(view?.reason) || '目前不可用'}` : ''}</dd></div>
          <div><dt>{executionLabel(view?.sourceKind)}</dt><dd /></div>
        </dl>
        {view?.state === 'pending_setup' ? <p className="blocked-hint">此角色待設定：請完成來源的位址、模型或金鑰，或改選其他來源。</p> : null}
        {problem && view?.state !== 'pending_setup' ? <p className="blocked-hint">此角色目前缺件或授權已撤回；在重新指派前，該角色的新工作會被拒絕。</p> : null}
        {canManage ? <label className="settings-field">覆寫來源
          <select className="text-input" disabled={Boolean(busy)} value={selected} onChange={(e) => setDraft((d) => ({ ...d, [role]: e.target.value || null }))}>
            <option value="">未指派</option>
            {options.map((s) => <option key={s.id} value={s.id}>{s.name}（{s.scope === 'site' ? '全站' : '工作區私有'}）</option>)}
          </select></label> : null}
      </div>;
    })}
    {canManage ? <div className="action-row">
      <button type="button" className="button primary" disabled={!dirty || Boolean(busy)} onClick={() => void save()}>{busy === 'assign' ? '儲存中…' : '儲存指派'}</button>
      <button type="button" className="button secondary" disabled={!dirty || Boolean(busy)} onClick={() => setDraft({})}>還原</button>
      <button type="button" className="button secondary" disabled={Boolean(busy)} onClick={retry}>重新載入</button>
      {dirty ? <span className="muted" role="status">有未儲存的變更（基於版本 {assignments.revision}）</span> : null}
    </div> : null}

    <WorkspaceCorgiLink api={api} workspaceId={workspaceId} canManage={canManage} active={active} refreshKey={assignments.revision} />

    {canManage ? <>
      <h3>此工作區的私有來源</h3>
      <p className="hint">是否可自建由全站政策決定；全站共用來源只能由 Super Admin 修改。</p>
      <div className="action-row"><button type="button" className="button secondary" disabled={creating || Boolean(busy)} onClick={() => { setCreating(true); setFormError(undefined); }}>新增私有來源</button></div>
      {creating ? <AgentSourceForm kinds={['direct', 'external']} busy={busy === 'create'} error={formError} onCancel={() => setCreating(false)} onSubmit={(d) => void create(d)} /> : null}
      <AgentSourceList sources={sources} canManage={owned} kindsFor={(s) => [s.kind]} busyId={busy} onEdit={edit} onToggle={toggle}
        scopeLabel={(s) => s.scope === 'site' ? '全站共用' : '工作區私有'}
        renderExtra={(s) => s.kind === 'external' && owned(s) ? <AgentInstances api={api} source={s} workspaceId={workspaceId} canManage={canManage} /> : null}
        onProbe={(s) => api.probeSource(workspaceId, s.id, s.kind === 'direct' ? ['model', 'tool'] : ['handshake']).then((r) => { retry(); return r; })} />
    </> : null}
  </section>;
}
