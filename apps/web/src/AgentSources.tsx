import { t } from './i18n';
import { useId, useState } from 'react';
import type { ReactNode } from 'react';
import type { FormEvent } from 'react';
import { errorMessage } from './api';
import { AGENT_KIND_LABELS, AGENT_ROLES, AGENT_ROLE_LABELS } from './agentTypes';
import type { AgentKind, AgentProbeResult, AgentRole, AgentSource, AgentSourceDraft } from './agentTypes';
import { Notice, formatDate } from './components';

export const healthText = { get unchecked() { return t('agents.notTestedYet'); }, get ok() { return t('agents.testPassed'); }, get failed() { return t('agents.testFailed'); } } as const;
export const reasonText: Record<string, string> = {
  get not_configured() { return t('agents.setupNeededAddressModelParentProject'); },
  get grant_revoked() { return t('agents.accessWasWithdrawnSoThisRole'); },
  get forbidden() { return t('agents.noAccessToThisSource'); },
  get disabled() { return t('agents.sourceDisabled'); },
};
export function reasonLabel(reason?: string) { return reason ? reasonText[reason] ?? reason : ''; }

/** 執行位置與來源種類是兩件事：直連由 Whippet 代管，外部／Corgi 由外部端執行。 */
export function executionLabel(kind?: AgentKind) {
  if (kind === 'direct') return t('agents.runsOnWhippetManaged');
  if (kind === 'external' || kind === 'corgi') return t('agents.runsOnExternalDelegated');
  return t('agents.runsOn');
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
  return <form className="agent-form" onSubmit={submit} aria-label={source ? t('agents.editSource', { name: source.name }) : t('agents.addAgentSource')}>
    <div className="row">
      <label className="settings-field" htmlFor={`${uid}-name`}>{t('common.name')}
        <input id={`${uid}-name`} className="text-input" value={draft.name} maxLength={80} required onChange={(e) => set({ name: e.target.value })} /></label>
      <label className="settings-field" htmlFor={`${uid}-kind`}>{t('agents.sourceType')}
        <select id={`${uid}-kind`} className="text-input" value={draft.kind} disabled={Boolean(source) || kinds.length < 2} onChange={(e) => set({ kind: e.target.value as AgentKind })}>
          {kinds.map((k) => <option key={k} value={k}>{AGENT_KIND_LABELS[k]}</option>)}</select></label>
    </div>
    {direct ? <>
      <div className="row">
        <label className="settings-field" htmlFor={`${uid}-url`}>{t('agents.modelAddressBaseurl')}
          <input id={`${uid}-url`} className="text-input" type="url" inputMode="url" value={draft.config.baseURL} placeholder="https://api.example.com/v1" required onChange={(e) => setConfig({ baseURL: e.target.value })} /></label>
        <label className="settings-field" htmlFor={`${uid}-proto`}>{t('agents.protocol')}
          <select id={`${uid}-proto`} className="text-input" value={draft.config.protocol} onChange={(e) => setConfig({ protocol: e.target.value as 'responses' | 'chat_completions' })}>
            <option value="responses">responses</option><option value="chat_completions">chat_completions</option></select></label>
      </div>
      <div className="row">
        <label className="settings-field" htmlFor={`${uid}-model`}>{t('agents.model')}
          <input id={`${uid}-model`} className="text-input" value={draft.config.model} required onChange={(e) => setConfig({ model: e.target.value })} /></label>
        <label className="settings-field" htmlFor={`${uid}-engine`}>{t('agents.engineModelLoop')}
          <input id={`${uid}-engine`} className="text-input" value={draft.config.engine} placeholder="builtin" onChange={(e) => setConfig({ engine: e.target.value })} /></label>
      </div>
      {source ? <label className="settings-field" htmlFor={`${uid}-rotate`}>{t('agents.rotateKeyLeaveBlankToKeep')}
          <input id={`${uid}-rotate`} className="text-input" type="password" autoComplete="new-password" value={draft.config.rotateSecret ?? ''} onChange={(e) => setConfig({ rotateSecret: e.target.value })} />
          <span className="hint">{t('agents.keysAreWriteOnlyAndNever', { value: source.config.credentialConfigured ? t('agents.keySet') : t('agents.noKeySet') })}</span></label>
        : <label className="settings-field" htmlFor={`${uid}-secret`}>{t('agents.apiKey')}
          <input id={`${uid}-secret`} className="text-input" type="password" autoComplete="new-password" required value={draft.config.secret ?? ''} onChange={(e) => setConfig({ secret: e.target.value })} />
          <span className="hint">{t('agents.keysAreWriteOnlyAndNever2')}</span></label>}
    </> : corgi ? <>
      <div className="row">
        <label className="settings-field" htmlFor={`${uid}-gw`}>{t('agents.corgiGatewayAddressKeepTheDeployment')}
          <input id={`${uid}-gw`} className="text-input" type="url" inputMode="url" value={draft.config.baseURL} placeholder="https://corgi.example.com" required onChange={(e) => setConfig({ baseURL: e.target.value })} /></label>
        <label className="settings-field" htmlFor={`${uid}-proj`}>{t('agents.parentProjectProjectSlugOrPrj')}
          <input id={`${uid}-proj`} className="text-input" value={draft.config.project ?? ''} required onChange={(e) => setConfig({ project: e.target.value.trim() })} /></label>
      </div>
      <label className="settings-field" htmlFor={`${uid}-ac`}>{t('agents.accessClientIdOptionalForReference')}
        <input id={`${uid}-ac`} className="text-input" value={draft.config.accessClient ?? ''} onChange={(e) => setConfig({ accessClient: e.target.value.trim() })} /></label>
      <label className="settings-field" htmlFor={`${uid}-key`}>{source ? t('agents.rotateWorkspaceApiKeyLeaveBlank') : 'Workspace API Key'}
        <input id={`${uid}-key`} className="text-input" type="password" autoComplete="new-password" required={!source}
          value={(source ? draft.config.rotateSecret : draft.config.secret) ?? ''} onChange={(e) => setConfig(source ? { rotateSecret: e.target.value } : { secret: e.target.value })} />
        <span className="hint">{t('agents.keysAreWriteOnlyAndNever3', { value: source ? t('agents.valueFormat', { value: source.config.credentialConfigured ? t('agents.keySet') : t('agents.noKeySet') }) : '' })}</span></label>
    </> : <p className="hint">{t('agents.externalAgentsMustBePairedBefore')}</p>}
    <fieldset><legend>{t('agents.rolesItCanServe')}</legend>
      {AGENT_ROLES.map((role) => <label key={role} className="agent-check"><input type="checkbox" checked={draft.roles.includes(role)} onChange={() => toggleRole(role)} />{AGENT_ROLE_LABELS[role]}</label>)}
    </fieldset>
    <label className="agent-check"><input type="checkbox" checked={draft.enabled} onChange={(e) => set({ enabled: e.target.checked })} />{t('agents.enableThisSource')}</label>
    {error ? <div role="alert"><Notice message={error} /></div> : null}
    <div className="action-row">
      <button type="submit" className="button primary" disabled={busy || !valid}>{busy ? t('common.saving') : source ? t('agents.saveNewVersion') : t('agents.createSource')}</button>
      <button type="button" className="button secondary" disabled={busy} onClick={onCancel}>{t('common.cancel')}</button>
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
  if (!sources.length) return <p className="muted" role="status">{t('agents.noAgentSourcesYet')}</p>;
  return <ul className="agent-source-list">
    {sources.map((source) => {
      const manage = canManage(source);
      const state = probe[source.id];
      return <li key={source.id}>
        <div className="agent-source-head">
          <strong>{source.name}</strong>
          <span className="ds-status">{AGENT_KIND_LABELS[source.kind]}</span>
          {scopeLabel ? <span className="ds-status">{scopeLabel(source)}</span> : null}
          <span className="ds-status" data-tone={source.enabled ? 'success' : undefined}>{source.enabled ? t('agents.enabled') : t('agents.disabled')}</span>
          <span className="ds-status" data-tone={source.configured ? 'success' : 'warning'}>{source.configured ? t('agents.setUp') : t('agents.setupNeeded')}</span>
        </div>
        <dl className="agent-facts">
          <div><dt>{t('agents.model')}</dt><dd>{source.config.model ?? '—'}{source.config.protocol ? t('agents.protocolFormat', { protocol: source.config.protocol }) : ''}</dd></div>
          <div><dt>{t('agents.engine')}</dt><dd>{source.config.engine || '—'}</dd></div>
          <div><dt>{t('agents.address')}</dt><dd>{source.config.baseURL ?? '—'}</dd></div>
          {source.kind === 'corgi' ? <div><dt>{t('agents.parentProject')}</dt><dd>{source.config.project ?? '—'}</dd></div> : null}
          <div><dt>{t('agents.key')}</dt><dd>{source.kind === 'direct' || source.kind === 'corgi' ? source.config.credentialConfigured ? t('agents.setHidden') : t('common.notSet') : '—'}</dd></div>
          <div><dt>{t('agents.role')}</dt><dd>{source.roles.map((r) => AGENT_ROLE_LABELS[r]).join(t('common.format')) || '—'}</dd></div>
          <div><dt>{t('agents.version2')}</dt><dd>v{source.version} · rev {source.revision} · {formatDate(source.updatedAt)}</dd></div>
          <div><dt>{t('agents.health')}</dt><dd className={source.health === 'failed' ? 'agent-status-bad' : undefined}>{healthText[source.health]}{source.reason ? t('agents.reasonlabelFormat', { reasonLabel: reasonLabel(source.reason) }) : ''}</dd></div>
          <div><dt>{executionLabel(source.kind)}</dt><dd /></div>
        </dl>
        {manage ? <div className="action-row">
          {source.kind !== 'corgi' ? <button type="button" className="button secondary" disabled={Boolean(busyId) || state?.pending} onClick={() => void runProbe(source)} aria-label={t('agents.testCapabilities', { name: source.name })}>{state?.pending ? t('agents.testing') : t('agents.testCapabilities2')}</button> : null}
          <button type="button" className="button secondary" disabled={Boolean(busyId)} onClick={() => { setEditing(editing === source.id ? undefined : source.id); setEditError(undefined); }} aria-expanded={editing === source.id} aria-label={t('agents.edit', { name: source.name })}>{t('agents.edit2')}</button>
          <button type="button" className="button secondary" disabled={Boolean(busyId)} onClick={() => onToggle(source)} aria-label={t('agents.valueNameFormat', { value: source.enabled ? t('agents.disable') : t('agents.enable'), name: source.name })}>{source.enabled ? t('agents.disable') : t('agents.enable')}</button>
        </div> : null}
        <div role="status" aria-live="polite">
          {state?.error ? <p className="blocked-hint">{state.error}</p> : null}
          {state?.result ? <ul className="agent-probe" aria-label={t('agents.testResult')}>
            {state.result.items.map((item) => <li key={item.check}>{t('agents.checkValueValue2Value3Format', { check: item.check, value: item.status === 'ok' ? t('common.passed') : item.status === 'failed' ? t('common.failed2') : t('agents.notSupported'), value2: item.reason ? t('agents.reasonFormat', { reason: item.reason }) : '', value3: item.latencyMs ? ` · ${item.latencyMs} ms` : '' })}</li>)}
            <li>{t('agents.traceId', { traceId: state.result.traceId, date: formatDate(state.result.checkedAt) })}</li>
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
