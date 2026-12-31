import { t } from './i18n';
import { useCallback, useId, useState } from 'react';
import { ApiError, errorMessage } from './api';
import type { AgentExecutionApi, AgentLoginSite, ExecAccount, ExecCredentialMode, ExecutionView } from './agentExecutionTypes';
import { CREDENTIAL_OUTCOME_TEXT, CREDENTIAL_REASON_TEXT } from './agentExecutionText';
import { Notice, formatDate } from './components';
import { useResource } from './hooks';

interface Props { api: AgentExecutionApi; workspaceId: string; instanceId: string; instanceName: string; canManage: boolean }

const MODE_TEXT: Record<ExecCredentialMode, string> = {
  get managed() { return t('agents.managedSignInDefaultWhippetSigns'); },
  get agent_tool() { return t('agents.signInComponentAgentToolOnly'); },
  get agent_direct() { return t('agents.directAgentAccessAgentDirectCredentials'); },
};
const RECIPIENT_TEXT: Record<string, string> = { get login_tool() { return t('agents.signInComponent'); }, get agent_private_channel() { return t('agents.privateChannel'); } };
const key = (accountId: string, origin: string) => `${accountId}|${origin}`;

/** 「帳號登入模式」：逐帳號、逐站台選擇登入模式，並列出交付稽核。頁面不顯示也不取得任何帳密值。 */
export function AgentAccountModes({ api, workspaceId, instanceId, instanceName, canManage }: Props) {
  const load = useCallback(async (signal: AbortSignal) => {
    const [view, creds] = await Promise.all([api.getExecution(workspaceId, instanceId, signal), api.getCredentials(workspaceId, instanceId, signal)]);
    return { view, creds };
  }, [api, workspaceId, instanceId]);
  const { data, error, loading, retry } = useResource(load, true);
  return <section className="agent-exec" aria-label={t('agents.accountSignInModesFor', { instanceName })}>
    <h4>{t('agents.accountSignInModes')}</h4>
    {loading && !data ? <p className="muted">{t('agents.loading')}</p> : null}
    {error ? <div role="alert"><Notice message={errorMessage(error)} /></div> : null}
    {data ? <ModeForm key={data.view.policy.revision} api={api} workspaceId={workspaceId} instanceId={instanceId} view={data.view} sites={data.creds.sites} canManage={canManage} onSaved={retry} /> : null}
    {data ? <AuditTable rows={data.creds.audit} /> : null}
  </section>;
}

function ModeForm({ api, workspaceId, instanceId, view, sites, canManage, onSaved }: { api: AgentExecutionApi; workspaceId: string; instanceId: string; view: ExecutionView; sites: AgentLoginSite[]; canManage: boolean; onSaved: () => void }) {
  const uid = useId();
  const p = view.policy;
  const current = new Map(p.accounts.map((a) => [key(a.accountId, a.origin), a]));
  const [modes, setModes] = useState<Record<string, ExecCredentialMode>>(() => Object.fromEntries(sites.map((s) => [key(s.accountId, s.targetOrigin), current.get(key(s.accountId, s.targetOrigin))?.credentialMode ?? 'managed'])));
  const [confirm, setConfirm] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [saved, setSaved] = useState(false);
  const inPolicy = (s: AgentLoginSite) => p.origins.includes(s.targetOrigin) && (s.loginOrigin === '' || p.origins.includes(s.loginOrigin));
  const newDirect = sites.filter((s) => modes[key(s.accountId, s.targetOrigin)] === 'agent_direct' && !current.get(key(s.accountId, s.targetOrigin))?.disclosure);
  const dirty = sites.some((s) => (modes[key(s.accountId, s.targetOrigin)] ?? 'managed') !== (current.get(key(s.accountId, s.targetOrigin))?.credentialMode ?? 'managed'));
  const valid = dirty && (newDirect.length === 0 || confirm) && view.configured;

  async function save() {
    setBusy(true); setError(undefined); setSaved(false);
    const accounts: ExecAccount[] = sites.filter((s) => (modes[key(s.accountId, s.targetOrigin)] ?? 'managed') !== 'managed')
      .map((s) => ({ accountId: s.accountId, origin: s.targetOrigin, credentialMode: modes[key(s.accountId, s.targetOrigin)]! }));
    try {
      await api.putExecution(workspaceId, instanceId, {
        expectedRevision: p.revision, directory: p.directory.mode === 'isolated' ? { mode: 'isolated', access: 'read_write' } : { mode: 'existing', rootId: p.directory.rootId, relativePath: p.directory.relativePath, access: p.directory.access },
        origins: p.origins, siteChecks: p.siteChecks, stages: p.stages, accounts, requireManagedRecheck: p.requireManagedRecheck, confirmDirectDisclosure: confirm,
      });
      setSaved(true); onSaved();
    } catch (cause) {
      setError(cause instanceof ApiError && cause.code === 'revision_conflict' ? t('agents.someoneElseUpdatedThePolicyThe') : errorMessage(cause));
      if (cause instanceof ApiError && cause.code === 'revision_conflict') onSaved();
    } finally { setBusy(false); }
  }

  if (!view.configured) return <p className="muted">{t('agents.saveTheRunPolicyDirectorySites')}</p>;
  if (sites.length === 0) return <p className="muted">{t('agents.thisWorkspaceHasNoSiteAccounts')}</p>;
  return <form className="agent-form" onSubmit={(e) => { e.preventDefault(); if (valid && !busy) void save(); }}>
    <p className="muted">{t('agents.accountsWithoutASettingAlwaysUse')}</p>
    {sites.map((s) => {
      const k = key(s.accountId, s.targetOrigin), id = `${uid}-${k.replace(/[^a-z0-9]/gi, '')}`, mode = modes[k] ?? 'managed', disc = current.get(k)?.disclosure;
      const usable = canManage && s.verified && inPolicy(s);
      return <fieldset key={k}>
        <legend>{s.name || s.accountId} · {s.role || t('agents.noRoleSet')} · {s.targetOrigin}</legend>
        {s.purpose ? <p className="muted">{s.purpose}</p> : null}
        <label className="settings-field" htmlFor={id}>{t('agents.signInMode')}
          <select id={id} className="text-input" value={mode} disabled={!canManage || busy} onChange={(e) => { setModes({ ...modes, [k]: e.target.value as ExecCredentialMode }); setSaved(false); }}>
            {(Object.keys(MODE_TEXT) as ExecCredentialMode[]).map((m) => <option key={m} value={m} disabled={m !== 'managed' && !usable && mode !== m}>{MODE_TEXT[m]}</option>)}
          </select></label>
        {!s.verified ? <p className="hint">{t('agents.thisAccountHasNoValidSuccessful')}</p> : null}
        {s.verified && !inPolicy(s) ? <p className="hint">{t('agents.theSiteOrItsSignIn')}</p> : null}
        {mode === 'agent_direct' ? <p role="note" className="agent-status-bad">{t('agents.warningAgentDirectHandsThisTest', { value: disc ? t('agents.approvedByOnEnvironment', { approvedBy: disc.approvedBy, date: formatDate(disc.approvedAt), value: disc.environmentHash.slice(0, 14) }) : '' })}</p> : null}
      </fieldset>;
    })}
    {newDirect.length > 0 ? <label className="agent-check agent-status-bad"><input type="checkbox" checked={confirm} onChange={(e) => setConfirm(e.target.checked)} />{t('agents.iUnderstandThatAgentDirectHands')}</label> : null}
    {error ? <div role="alert"><Notice message={error} /></div> : null}
    {saved ? <p role="status" className="muted">{t('agents.saved')}</p> : null}
    {canManage ? <div className="action-row"><button type="submit" className="button primary" disabled={!valid || busy}>{busy ? t('common.saving') : t('agents.saveAccountModes')}</button>
      {!valid && dirty && newDirect.length > 0 && !confirm ? <span className="muted">{t('agents.selectTheDisclosureConfirmation')}</span> : null}</div> : <p className="muted">{t('agents.onlyWorkspaceAdminsCanChangeThis')}</p>}
  </form>;
}

function AuditTable({ rows }: { rows: AgentAccountAudit[] }) {
  if (rows.length === 0) return <p className="muted">{t('agents.noHandoversYet')}</p>;
  return <details><summary>{t('agents.handoverAuditLatestWithoutCredentials', { count: rows.length })}</summary>
    <table className="data-table"><thead><tr><th scope="col">{t('agents.time')}</th><th scope="col">{t('agents.result')}</th><th scope="col">{t('agents.accountSite')}</th><th scope="col">{t('agents.mode')}</th><th scope="col">{t('agents.recipient')}</th><th scope="col">{t('agents.stage')}</th><th scope="col">{t('agents.reason')}</th></tr></thead>
      <tbody>{rows.map((r) => <tr key={r.id}>
        <td>{formatDate(r.createdAt)}</td><td>{CREDENTIAL_OUTCOME_TEXT[r.outcome]}</td><td>{r.accountId?.slice(0, 8)} · {r.origin}</td><td>{r.mode ?? ''}</td>
        <td>{r.recipient ? RECIPIENT_TEXT[r.recipient] ?? r.recipient : ''}</td><td>{r.stage ?? ''}</td><td>{r.reason ? CREDENTIAL_REASON_TEXT[r.reason] ?? r.reason : ''}</td></tr>)}</tbody></table></details>;
}
type AgentAccountAudit = import('./agentExecutionTypes').CredentialAuditRow;
