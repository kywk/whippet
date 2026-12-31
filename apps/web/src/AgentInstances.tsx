import { t } from './i18n';
import { sentence } from './notices';
import { useCallback, useEffect, useId, useRef, useState } from 'react';
import { ApiError, errorMessage } from './api';
import { AGENT_ROLE_LABELS } from './agentTypes';
import type { AgentBridgeApi, AgentRole, AgentSource } from './agentTypes';
import type { AgentInstance, AgentPairing } from './agentBridgeTypes';
import { instanceStatus, phaseText, redispatchText, statusText } from './agentBridgeStatus';
import { Notice, formatDate } from './components';
import { useResource } from './hooks';
import { AgentExecution } from './AgentExecution';
import { AgentAccountModes } from './AgentAccountModes';

const instanceTitle = (instance: AgentInstance) => instance.name ? sentence(instance.name, instance.nameCode) : instance.id;

const REFRESH_MS = 15_000;

interface Props {
  api: AgentBridgeApi;
  source: AgentSource;
  /** 工作區來源面板傳入；全站面板省略並以 workspaces 供選。 */
  workspaceId?: string;
  workspaces?: { id: string; name: string }[];
  canManage: boolean;
}

function useNow(ms: number) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => { const t = window.setInterval(() => setNow(Date.now()), ms); return () => window.clearInterval(t); }, [ms]);
  return now;
}

const statusTones = { ok: 'success', warm: 'warning', bad: 'danger', neutral: undefined } as const;

export function AgentInstances({ api, source, workspaceId, workspaces, canManage }: Props) {
  const load = useCallback((signal: AbortSignal) => api.listInstances(workspaceId, source.id, signal), [api, workspaceId, source.id]);
  const { data, error, loading, retry } = useResource(load, true);
  const now = useNow(5_000);
  const [notice, setNotice] = useState<string>();
  const [revoking, setRevoking] = useState<AgentInstance>();
  const [revokeBusy, setRevokeBusy] = useState(false);
  const [revokeError, setRevokeError] = useState<string>();

  // 輪詢不阻塞：分頁隱藏時暫停，回到前景立即重查。
  useEffect(() => {
    const tick = () => { if (!document.hidden) retry(); };
    const t = window.setInterval(tick, REFRESH_MS);
    document.addEventListener('visibilitychange', tick);
    return () => { window.clearInterval(t); document.removeEventListener('visibilitychange', tick); };
  }, [retry]);

  async function confirmRevoke() {
    if (!revoking) return;
    setRevokeBusy(true); setRevokeError(undefined);
    try {
      await api.revokeInstance(workspaceId, source.id, revoking.id);
      setNotice(t('agents.revokedItCanNoLongerClaim', { value: instanceTitle(revoking) }));
      setRevoking(undefined); retry();
    } catch (cause) { setRevokeError(cause instanceof ApiError && cause.status === 404 ? t('agents.instanceNotFoundItMayHave') : errorMessage(cause)); }
    finally { setRevokeBusy(false); }
  }

  const list = data ?? [];
  return <section className="agent-instances" aria-label={t('agents.pairingAndInstancesFor', { name: source.name })}>
    <h4>{t('agents.pairingAndInstances')}</h4>
    {canManage ? <PairingPanel api={api} source={source} workspaceId={workspaceId} workspaces={workspaces} onIssued={retry} /> : <p className="hint">{t('agents.onlyPeopleWithAdminAccessCan2')}</p>}
    <div role="status" aria-live="polite">
      {notice ? <Notice message={notice} /> : null}
      {error ? <Notice message={error} retry={retry} /> : null}
      {loading && !data ? <span className="muted">{t('agents.loadingInstances')}</span> : null}
    </div>
    <div className="action-row">
      <button type="button" className="button secondary" disabled={loading} onClick={retry} aria-label={t('agents.refreshInstances', { name: source.name })}>{loading ? t('agents.updating') : t('agents.refresh')}</button>
      <span className="muted">{t('agents.updatesEverySeconds', { value: REFRESH_MS / 1000 })}</span>
    </div>
    {data && list.length === 0 ? <p className="muted">{t('agents.noPairedInstancesYetIssueA')}</p> : null}
    <ul className="agent-instance-list">
      {list.map((instance) => <InstanceCard key={instance.id} api={api} workspaceId={workspaceId} instance={instance} now={now} canManage={canManage} onRevoke={() => { setRevoking(instance); setRevokeError(undefined); }} />)}
    </ul>
    <details className="agent-rotation">
      <summary>{t('agents.credentialRotationAndLostInstances')}</summary>
      <p className="hint">{t('agents.theBridgeRotatesWithItsCurrent')}</p>
    </details>
    {revoking ? <RevokeDialog instance={revoking} busy={revokeBusy} error={revokeError} onCancel={() => setRevoking(undefined)} onConfirm={() => void confirmRevoke()} /> : null}
  </section>;
}

function InstanceCard({ api, workspaceId, instance, now, canManage, onRevoke }: { api: AgentBridgeApi; workspaceId?: string; instance: AgentInstance; now: number; canManage: boolean; onRevoke: () => void }) {
  const status = instanceStatus(instance, now);
  const text = statusText[status];
  const title = instanceTitle(instance);
  return <li className="agent-instance">
    <div className="agent-source-head">
      <strong>{title}</strong>
      <span className="ds-status" data-tone={statusTones[text.tone]}>{text.label}</span>
      {instance.name ? <span className="muted agent-instance-id">{instance.id}</span> : null}
    </div>
    <p className={`hint${status === 'offline' ? ' agent-status-bad' : ''}`}>{text.hint}</p>
    <dl className="agent-facts">
      <div><dt>{t('agents.version2')}</dt><dd>{instance.version ?? '—'}{instance.generation !== undefined ? t('agents.credentialGeneration', { generation: instance.generation }) : ''}</dd></div>
      <div><dt>{t('agents.capacity')}</dt><dd>{t('agents.ofSlotsInUse', { activeAttempts: instance.activeAttempts, capacity: instance.capacity })}</dd></div>
      <div><dt>{t('agents.lastHeartbeat')}</dt><dd>{instance.lastSeenAt ? formatDate(instance.lastSeenAt) : t('agents.notReportedYet')}</dd></div>
      <div><dt>{t('agents.paired')}</dt><dd>{instance.pairedAt ? formatDate(instance.pairedAt) : '—'}{instance.revokedAt ? t('agents.revoked', { date: formatDate(instance.revokedAt) }) : ''}</dd></div>
      <div><dt>{t('agents.capabilities')}</dt><dd>
        {instance.playwright ? `Playwright ${instance.playwright}` : t('agents.playwrightNotReported')}
        {instance.browsers.length ? t('agents.browsers', { value: instance.browsers.join(t('common.format')) }) : ''}
        {instance.skills.length ? t('agents.skills', { value: instance.skills.join(t('common.format')) }) : ''}
      </dd></div>
    </dl>
    <div>
      <strong className="agent-work-title">{t('agents.currentWork')}</strong>
      {instance.work.length === 0 ? <p className="muted">{t('agents.noWorkRightNow')}</p> : <ul className="agent-work">
        {instance.work.map((w) => <li key={w.attemptId}>
          <span className="ds-status" data-tone={w.phase === 'reconciling' ? 'warning' : undefined}>{phaseText[w.phase]}</span>
          {t('agents.attempt', { value: ' ', attemptId: w.attemptId, value2: w.runId ? t('agents.run', { runId: w.runId }) : '', value3: w.stage ? t('agents.stage2', { stage: w.stage }) : '' })}
          {w.leaseExpiresAt && w.phase !== 'closed' ? t('agents.leasedUntil', { date: formatDate(w.leaseExpiresAt) }) : ''}
          <span className="hint agent-work-note">{w.phase === 'reconciling' ? t('agents.reconcilingWorkIsNotReassignedAnd') : ''}{redispatchText(w.phase, w.reclaimed)}</span>
        </li>)}
      </ul>}
    </div>
    {workspaceId && instance.state === 'connected' ? <AgentExecution api={api} workspaceId={workspaceId} instanceId={instance.id} instanceName={title} canManage={canManage} /> : null}
    {workspaceId && instance.state === 'connected' ? <AgentAccountModes api={api} workspaceId={workspaceId} instanceId={instance.id} instanceName={title} canManage={canManage} /> : null}
    {canManage && instance.state !== 'revoked' ? <div className="action-row">
      <button type="button" className="button danger-button" onClick={onRevoke} aria-label={t('agents.revokeInstance', { title })}>{t('agents.revoke')}</button>
    </div> : null}
  </li>;
}

function RevokeDialog({ instance, busy, error, onCancel, onConfirm }: { instance: AgentInstance; busy: boolean; error?: string; onCancel: () => void; onConfirm: () => void }) {
  const dialog = useRef<HTMLDialogElement>(null);
  const cancelButton = useRef<HTMLButtonElement>(null);
  useEffect(() => { const el = dialog.current; el?.showModal(); cancelButton.current?.focus(); return () => el?.close(); }, []);
  const active = instance.work.filter((w) => w.phase !== 'closed').length;
  return <dialog ref={dialog} className="discard-dialog" aria-labelledby="revoke-title" onCancel={(e) => { if (busy) e.preventDefault(); else onCancel(); }}>
    <h2 id="revoke-title">{t('agents.revoke2', { value: instanceTitle(instance) })}</h2>
    <p>{t('agents.theInstanceImmediatelyStopsClaimingWork')}</p>
    <p>{active > 0 ? t('agents.inProgressAndWillMoveTo', { count: active }) : t('agents.noWorkInProgress')}</p>
    {error ? <div role="alert"><Notice message={error} /></div> : null}
    <div className="action-row">
      <button type="button" className="button danger-button" disabled={busy} onClick={onConfirm}>{busy ? t('agents.revoking') : t('agents.revokeInstance2')}</button>
      <button ref={cancelButton} type="button" className="button secondary" disabled={busy} onClick={onCancel}>{t('common.cancel')}</button>
    </div>
  </dialog>;
}

interface PairingProps { api: AgentBridgeApi; source: AgentSource; workspaceId?: string; workspaces?: { id: string; name: string }[]; onIssued: () => void }

/** 一次性碼只存在於這個元件的 state：不寫入 storage／URL，關閉、過期或卸載即清除，重新整理不會重發。 */
function PairingPanel({ api, source, workspaceId, workspaces, onIssued }: PairingProps) {
  const uid = useId();
  const [roles, setRoles] = useState<AgentRole[]>(source.roles);
  const [picked, setPicked] = useState<string[]>(workspaceId ? [workspaceId] : []);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [pairing, setPairing] = useState<AgentPairing>();
  const [copied, setCopied] = useState<string>();
  const now = useNow(1_000);
  const expired = pairing ? Date.parse(pairing.expiresAt) <= now : false;
  const remaining = pairing ? Math.max(0, Math.ceil((Date.parse(pairing.expiresAt) - now) / 1000)) : 0;
  useEffect(() => { if (expired) setPairing(undefined); }, [expired]);

  const toggle = <T extends string>(list: T[], v: T) => list.includes(v) ? list.filter((x) => x !== v) : [...list, v];
  const valid = roles.length > 0 && picked.length > 0;

  async function issue() {
    setBusy(true); setError(undefined); setCopied(undefined);
    try { setPairing(await api.createPairing(workspaceId, source.id, { roles, workspaceIds: picked })); onIssued(); }
    catch (cause) { setError(errorMessage(cause)); }
    finally { setBusy(false); }
  }
  async function copy(label: string, value: string) {
    try { await navigator.clipboard.writeText(value); setCopied(t('agents.copied', { label })); } catch { setCopied(t('agents.couldNotCopyAutomaticallySelectThe')); }
  }

  return <div className="agent-pairing">
    <form className="agent-form" onSubmit={(e) => { e.preventDefault(); if (valid && !busy) void issue(); }}>
      <fieldset><legend>{t('agents.rolesThisPairingCodeCanServe')}</legend>
        {source.roles.map((role) => <label key={role} className="agent-check"><input type="checkbox" checked={roles.includes(role)} onChange={() => setRoles((r) => toggle(r, role))} />{AGENT_ROLE_LABELS[role]}</label>)}
      </fieldset>
      {workspaceId ? <p className="hint">{t('agents.instancesFromAWorkspaceSourceOnly')}</p> : <fieldset><legend>{t('agents.workspacesItCanServe')}</legend>
        {(workspaces ?? []).length === 0 ? <span className="muted">{t('agents.noWorkspacesToChooseFrom')}</span> : workspaces!.map((w) => <label key={w.id} className="agent-check"><input type="checkbox" checked={picked.includes(w.id)} onChange={() => setPicked((p) => toggle(p, w.id))} />{w.name}</label>)}
      </fieldset>}
      <div className="action-row">
        <button type="submit" className="button primary" disabled={!valid || busy} aria-describedby={`${uid}-once`}>{busy ? t('agents.issuing2') : pairing ? t('agents.issueAnotherCode') : t('agents.issueOneTimePairingCode')}</button>
      </div>
      <p id={`${uid}-once`} className="hint">{t('agents.thePairingCodeIsShownOnly')}</p>
    </form>
    {error ? <div role="alert"><Notice message={error} /></div> : null}
    {pairing ? <div className="agent-secret" role="group" aria-label={t('agents.oneTimePairingCode')}>
      <p className="agent-status-bad"><strong>{t('agents.copyItNow')}</strong>{t('agents.thisCodeWillNotBeShown', { value: expired ? '' : t('agents.minSLeftExpires', { floor: Math.floor(remaining / 60), padStart: String(remaining % 60).padStart(2, '0'), date: formatDate(pairing.expiresAt) }) })}</p>
      <label className="settings-field">{t('agents.oneTimeCode')}
        <input className="text-input agent-code" readOnly value={pairing.code} onFocus={(e) => e.currentTarget.select()} autoComplete="off" /></label>
      <label className="settings-field">{t('agents.installCommand')}
        <textarea className="text-input agent-code" readOnly rows={3} value={pairing.installCommand} onFocus={(e) => e.currentTarget.select()} /></label>
      {pairing.installSteps.length ? <ol className="agent-steps">{pairing.installSteps.map((s, i) => <li key={i}>{sentence(s, pairing.installStepCodes?.[i])}</li>)}</ol> : null}
      <div className="action-row">
        <button type="button" className="button secondary" onClick={() => void copy(t('agents.oneTimeCode'), pairing.code)}>{t('agents.copyCode')}</button>
        <button type="button" className="button secondary" onClick={() => void copy(t('agents.installCommand'), pairing.installCommand)}>{t('agents.copyInstallCommand')}</button>
        <button type="button" className="button secondary" onClick={() => { setPairing(undefined); setCopied(undefined); }}>{t('agents.iSavedItCloseAndClear')}</button>
      </div>
      <div role="status" aria-live="polite">{copied ? <span className="muted">{copied}</span> : null}</div>
    </div> : null}
  </div>;
}
