import { t } from './i18n';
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
const conflictText = () => t('agents.someoneElseUpdatedTheSettingsThe');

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
      if (conflict(cause)) { retry(); setNotice(conflictText()); return conflictText(); }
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
    const err = await guarded('policy', async () => { await api.putPolicy(next); setNotice(t('agents.policySavedWithdrawnAccessTakesEffect')); });
    if (err && err !== conflictText()) setNotice(err);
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

  if (error && !data) return <section className="access-view"><h1>{t('agents.agentSources')}</h1><Notice message={error} retry={retry} /></section>;
  if (!data || !policyDraft) return <section className="access-view"><h1>{t('agents.agentSources')}</h1><Loading text={t('agents.loadingAgentSources')} /></section>;

  return <section className="access-view">
    <header className="ds-head">
      <div><h1 className="ds-title" tabIndex={-1}>{t('agents.agentSources')}</h1>
        <p className="ds-lead">{t('agents.theSourceDecidesWhoProvidesThe', { value: canManage ? '' : t('agents.readOnlySiteWideSourcesAnd') })}</p></div>
      {canManage ? <div className="ds-actions"><button type="button" className="button primary" disabled={creating || Boolean(busy)} onClick={() => { setCreating(true); setFormError(undefined); }}>{t('agents.addSource')}</button></div> : null}
    </header>
    <div role="status" aria-live="polite">{notice ? <Notice message={notice} /> : null}{error ? <Notice message={error} retry={retry} /> : null}{loading ? <span className="muted">{t('agents.updating')}</span> : null}</div>

    <div className="agent-section">
      <h2>{t('agents.siteWideSources')}</h2>
      {creating && canManage ? <AgentSourceForm kinds={['direct', 'external', 'corgi']} busy={busy === 'create'} error={formError} onCancel={() => setCreating(false)} onSubmit={(d) => void create(d)} /> : null}
      <AgentSourceList sources={sources} canManage={() => canManage} kindsFor={(s) => [s.kind]} busyId={busy} onEdit={edit} onToggle={toggle}
        renderExtra={(s) => s.kind === 'external' ? <AgentInstances api={api} source={s} workspaces={workspaces.map((w) => ({ id: w.id, name: w.name }))} canManage={canManage} /> : s.kind === 'corgi' ? <CorgiParentPanel key={s.version} api={api} source={s} canManage={canManage} /> : null}
        onProbe={(s) => api.probeSource(undefined, s.id, s.kind === 'direct' ? ['model', 'tool'] : ['handshake']).then((r) => { retry(); return r; })} />
    </div>

    <div className="agent-section">
      <h2>{t('agents.defaultsForTheTwoRoles')}</h2>
      <p className="hint">{t('agents.newWorkspacesCopyTheseDefaultsChanging')}</p>
      <div className="agent-form"><div className="row">
        {AGENT_ROLES.map((role) => <label key={role} className="settings-field">{t('agents.defaultSourceFor', { role: AGENT_ROLE_LABELS[role] })}
          <select className="text-input" disabled={!canManage || busy === 'policy'} value={policyDraft.defaults[role] ?? ''} onChange={(e) => setDefault(role, e.target.value)}>
            <option value="">{t('common.notSet')}</option>
            {sources.filter((s) => s.enabled && s.roles.includes(role)).map((s) => <option key={s.id} value={s.id}>{s.name}</option>)}
          </select></label>)}
      </div></div>
    </div>

    <div className="agent-section">
      <h2>{t('agents.sharedAccessAndPolicies')}</h2>
      <p className="hint">{t('agents.aSelectedBoxMeansTheSite')}</p>
      <div className="agent-grid-scroll"><table className="agent-grid">
        <caption className="sr-only">{t('agents.workspaceAccessForSiteWideSources')}</caption>
        <thead><tr><th scope="col">{t('agents.source')}</th>{workspaces.map((w) => <th scope="col" key={w.id}>{w.name}</th>)}</tr></thead>
        <tbody>{sources.length === 0 ? <tr><td colSpan={workspaces.length + 1}>{t('agents.noSiteWideSourcesYet')}</td></tr> : sources.map((s) => <tr key={s.id}>
          <th scope="row">{s.name}</th>
          {workspaces.map((w) => <td key={w.id}>{AGENT_ROLES.filter((r) => s.roles.includes(r)).map((role) =>
            <label key={role} className="agent-check"><input type="checkbox" disabled={!canManage || busy === 'policy'} checked={granted(s.id, w.id, role)} onChange={() => toggleGrant(s.id, w.id, role)} aria-label={t('agents.asIn', { name: s.name, name2: w.name, role: AGENT_ROLE_LABELS[role] })} />{AGENT_ROLE_LABELS[role]}</label>)}</td>)}
        </tr>)}</tbody>
      </table></div>
      <div className="agent-form">
        <label className="agent-check"><input type="checkbox" disabled={!canManage} checked={policyDraft.policy.allowWorkspaceDirect} onChange={(e) => setPolicyDraft({ ...policyDraft, policy: { ...policyDraft.policy, allowWorkspaceDirect: e.target.checked } })} />{t('agents.letWorkspaceAdminsCreatePrivateDirect')}</label>
        <label className="agent-check"><input type="checkbox" disabled={!canManage} checked={policyDraft.policy.allowWorkspaceExternal} onChange={(e) => setPolicyDraft({ ...policyDraft, policy: { ...policyDraft.policy, allowWorkspaceExternal: e.target.checked } })} />{t('agents.letWorkspaceAdminsCreatePrivateExternal')}</label>
        <label className="settings-field">{t('agents.allowedInternalAddressesOneOriginPer')}
          <textarea className="text-input" rows={3} disabled={!canManage} value={origins} onChange={(e) => setOrigins(e.target.value)} /></label>
      </div>
      {canManage ? <div className="action-row">
        <button type="button" className="button primary" disabled={!dirty || busy === 'policy'} onClick={() => void savePolicy()}>{busy === 'policy' ? t('common.saving') : t('agents.saveDefaultsAccessAndPolicies')}</button>
        <button type="button" className="button secondary" disabled={!dirty || busy === 'policy'} onClick={() => { setPolicyDraft(structuredClone(data.policy)); setOrigins(data.policy.policy.allowedOrigins.join('\n')); }}>{t('agents.reset')}</button>
        {dirty ? <span className="muted" role="status">{t('agents.unsavedChanges')}</span> : null}
      </div> : null}
    </div>
  </section>;
}
