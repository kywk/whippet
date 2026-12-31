import { t } from './i18n';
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

const conflictText = () => t('agents.someoneElseUpdatedTheAssignmentsThe');
const stateText = { get assigned() { return t('agents.assigned'); }, get pending_setup() { return t('agents.setupNeeded'); }, get unassigned() { return t('agents.notAssigned'); } } as const;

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

  if (error && !data) return <section className="agent-section" aria-label={t('agents.agentSourcesAndRoleAssignments')}><h3>{t('agents.agentSourcesAndRoleAssignments')}</h3><Notice message={error} retry={retry} /></section>;
  if (!data) return <section className="agent-section" aria-label={t('agents.agentSourcesAndRoleAssignments')}><h3>{t('agents.agentSourcesAndRoleAssignments')}</h3><Loading text={t('agents.loadingAgentAssignments')} /></section>;

  const { assignments, sources } = data;
  const dirty = AGENT_ROLES.some((role) => role in draft && (draft[role] ?? null) !== (assignments.assignments.find((a) => a.role === role)?.sourceId ?? null));

  async function run(key: string, action: () => Promise<void>): Promise<string | undefined> {
    setBusy(key); setNotice(undefined);
    try { await action(); retry(); return undefined; }
    catch (cause) {
      if (cause instanceof ApiError && cause.code === 'revision_conflict') { setDraft({}); retry(); setNotice(conflictText()); return conflictText(); }
      return errorMessage(cause);
    } finally { setBusy(undefined); }
  }

  async function save() {
    const items = AGENT_ROLES.filter((role) => role in draft).map((role) => ({ role, sourceId: draft[role] ?? null }));
    const err = await run('assign', async () => { const saved = await api.putAssignments(workspaceId, assignments.revision, items); setNotice(saved.linkId ? t('agents.assignmentSavedTheCorgiSubprojectRequest') : t('agents.assignmentSaved')); });
    if (err && err !== conflictText()) setNotice(err);
  }
  async function create(d: AgentSourceDraft) {
    setFormError(await run('create', async () => { await api.createSource(workspaceId, d); setCreating(false); }));
  }
  const edit = (source: AgentSource, d: AgentSourceDraft) => run(source.id, async () => {
    await api.updateSource(workspaceId, source.id, source.revision, { name: d.name, enabled: d.enabled, roles: d.roles, config: d.config });
  });
  const toggle = (source: AgentSource) => { void run(source.id, async () => { await api.updateSource(workspaceId, source.id, source.revision, { enabled: !source.enabled }); }).then((e) => e && setNotice(e)); };
  const owned = (s: AgentSource) => s.scope === 'workspace' && s.ownerWorkspaceId === workspaceId;

  return <section className="agent-section" aria-label={t('agents.agentSourcesAndRoleAssignments')}>
    <h3>{t('agents.agentSourcesAndRoleAssignments')}</h3>
    <p className="hint">{t('agents.sourceWhoProvidesTheModelOr', { value: canManage ? '' : t('agents.youCanViewTheActiveSources') })}</p>
    <div role="status" aria-live="polite">{notice ? <Notice message={notice} /> : null}{error ? <Notice message={error} retry={retry} /> : null}{loading ? <span className="muted">{t('agents.updating')}</span> : null}</div>
    {AGENT_ROLES.map((role) => {
      const view = assignments.assignments.find((a) => a.role === role);
      const options = sources.filter((s) => s.roles.includes(role) && (s.enabled || s.id === view?.sourceId));
      const selected = role in draft ? draft[role] ?? '' : view?.sourceId ?? '';
      const problem = view && view.state !== 'unassigned' && !view.usable;
      return <div className="agent-role-card" key={role}>
        <strong>{AGENT_ROLE_LABELS[role]}</strong>
        <dl className="layers">
          <div><dt>{t('agents.activeSource')}</dt><dd>{view?.sourceName ?? '—'}{view?.sourceVersion ? t('agents.v', { sourceVersion: view.sourceVersion }) : ''}</dd></div>
          <div><dt>{t('agents.status')}</dt><dd className={problem ? 'agent-status-bad' : undefined}>{view ? stateText[view.state] : '—'}{problem ? t('agents.valueFormat3', { value: reasonLabel(view?.reason) || t('agents.unavailableRightNow') }) : ''}</dd></div>
          <div><dt>{executionLabel(view?.sourceKind)}</dt><dd /></div>
        </dl>
        {view?.state === 'pending_setup' ? <p className="blocked-hint">{t('agents.thisRoleNeedsSetupCompleteThe')}</p> : null}
        {problem && view?.state !== 'pending_setup' ? <p className="blocked-hint">{t('agents.thisRoleIsMissingSomethingOr')}</p> : null}
        {canManage ? <label className="settings-field">{t('agents.overrideSource')}
          <select className="text-input" disabled={Boolean(busy)} value={selected} onChange={(e) => setDraft((d) => ({ ...d, [role]: e.target.value || null }))}>
            <option value="">{t('agents.notAssigned')}</option>
            {options.map((s) => <option key={s.id} value={s.id}>{t('agents.nameValueFormat2', { name: s.name, value: s.scope === 'site' ? t('agents.siteWide') : t('agents.workspacePrivate') })}</option>)}
          </select></label> : null}
      </div>;
    })}
    {canManage ? <div className="action-row">
      <button type="button" className="button primary" disabled={!dirty || Boolean(busy)} onClick={() => void save()}>{busy === 'assign' ? t('common.saving') : t('agents.saveAssignment')}</button>
      <button type="button" className="button secondary" disabled={!dirty || Boolean(busy)} onClick={() => setDraft({})}>{t('agents.reset')}</button>
      <button type="button" className="button secondary" disabled={Boolean(busy)} onClick={retry}>{t('common.reload')}</button>
      {dirty ? <span className="muted" role="status">{t('agents.unsavedChangesBasedOnVersion', { revision: assignments.revision })}</span> : null}
    </div> : null}

    <WorkspaceCorgiLink api={api} workspaceId={workspaceId} canManage={canManage} active={active} refreshKey={assignments.revision} />

    {canManage ? <>
      <h3>{t('agents.privateSourcesInThisWorkspace')}</h3>
      <p className="hint">{t('agents.theSitePolicyDecidesWhetherYou')}</p>
      <div className="action-row"><button type="button" className="button secondary" disabled={creating || Boolean(busy)} onClick={() => { setCreating(true); setFormError(undefined); }}>{t('agents.addPrivateSource')}</button></div>
      {creating ? <AgentSourceForm kinds={['direct', 'external']} busy={busy === 'create'} error={formError} onCancel={() => setCreating(false)} onSubmit={(d) => void create(d)} /> : null}
      <AgentSourceList sources={sources} canManage={owned} kindsFor={(s) => [s.kind]} busyId={busy} onEdit={edit} onToggle={toggle}
        scopeLabel={(s) => s.scope === 'site' ? t('agents.sharedSiteWide') : t('agents.workspacePrivate')}
        renderExtra={(s) => s.kind === 'external' && owned(s) ? <AgentInstances api={api} source={s} workspaceId={workspaceId} canManage={canManage} /> : null}
        onProbe={(s) => api.probeSource(workspaceId, s.id, s.kind === 'direct' ? ['model', 'tool'] : ['handshake']).then((r) => { retry(); return r; })} />
    </> : null}
  </section>;
}
