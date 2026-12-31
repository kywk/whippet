import { t } from './i18n';
import { useCallback, useEffect, useId, useState } from 'react';
import { ApiError, errorMessage } from './api';
import { EXEC_STAGES, EXEC_STAGE_LABELS } from './agentExecutionTypes';
import type { AgentExecutionApi, ExecDirectory, ExecProbe, ExecStage, ExecutionView } from './agentExecutionTypes';
import { CHECK_TEXT, reasonText } from './agentExecutionText';
import { Notice, formatDate } from './components';
import { useResource } from './hooks';

interface Props { api: AgentExecutionApi; workspaceId: string; instanceId: string; instanceName: string; canManage: boolean }

const PROBE_STATUS: Record<ExecProbe['status'], string> = { get pending() { return t('agents.waitingForTheInstanceToRun'); }, get passed() { return t('agents.passed'); }, get failed() { return t('common.failed'); }, get expired() { return t('agents.voidedOrExpired'); } };

/** 「執行環境」：政策、逐階段資格、最近一次檢查結果。檢查只會看到事實，不顯示目錄清單或頁面內容。 */
export function AgentExecution({ api, workspaceId, instanceId, instanceName, canManage }: Props) {
  const load = useCallback((signal: AbortSignal) => api.getExecution(workspaceId, instanceId, signal), [api, workspaceId, instanceId]);
  const { data, error, loading, retry } = useResource(load, true);
  const pending = data?.latestProbe?.status === 'pending';
  useEffect(() => {
    if (!pending) return;
    const t = window.setInterval(() => { if (!document.hidden) retry(); }, 4_000);
    return () => window.clearInterval(t);
  }, [pending, retry]);
  const [notice, setNotice] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [dirty, setDirty] = useState(false);

  async function recheck() {
    setBusy(true); setNotice(undefined);
    try { await api.startProbe(workspaceId, instanceId); setNotice(t('agents.checkIssuedValidFor5Minutes')); retry(); }
    catch (cause) { setNotice(cause instanceof ApiError && cause.code === 'not_configured' ? t('agents.saveTheRunPolicyFirstThe') : errorMessage(cause)); }
    finally { setBusy(false); }
  }

  return <section className="agent-exec" aria-label={t('agents.runEnvironmentFor', { instanceName })}>
    <h5>{t('agents.runEnvironment')}</h5>
    <p className="hint">{t('agents.delegationRequiresAllOfAssignmentStage')}</p>
    <div role="status" aria-live="polite">
      {notice ? <Notice message={notice} /> : null}
      {error ? <Notice message={error} retry={retry} /> : null}
      {loading && !data ? <span className="muted">{t('agents.loadingRunEnvironment')}</span> : null}
    </div>
    {data ? <>
      <Eligibility view={data} />
      <ProbeResult probe={data.latestProbe} />
      {canManage ? <div className="action-row">
        <button type="button" className="button secondary" disabled={busy || !data.configured || dirty || pending} onClick={() => void recheck()}
          aria-label={t('agents.checkRunEnvironmentAgain', { instanceName })}>{busy ? t('agents.issuing') : pending ? t('agents.waitingForTheInstanceToReport') : t('agents.checkAgain')}</button>
        {!data.configured ? <span className="muted">{t('agents.saveThePolicyBeforeRunningA')}</span> : dirty ? <span className="muted">{t('agents.thePolicyHasUnsavedChanges')}</span> : null}
      </div> : null}
      {canManage ? <PolicyForm key={data.policy.revision} api={api} workspaceId={workspaceId} instanceId={instanceId} view={data} onDirty={setDirty}
        onSaved={(scopeChanged) => { setNotice(scopeChanged ? t('agents.policySavedTheDirectoryOrSite') : t('agents.policySaved')); retry(); }} /> : <p className="hint">{t('agents.onlyPeopleWithAdminAccessCan')}</p>}
    </> : null}
  </section>;
}

function Eligibility({ view }: { view: ExecutionView }) {
  return <div className="agent-grid-scroll"><table className="agent-grid">
    <caption className="muted">{t('agents.delegationEligibilityByStage')}</caption>
    <thead><tr><th scope="col">{t('agents.stage')}</th><th scope="col">{t('agents.eligibility')}</th><th scope="col">{t('agents.description')}</th></tr></thead>
    <tbody>{EXEC_STAGES.map((stage) => {
      const e = view.eligibility.find((x) => x.stage === stage);
      const ok = e?.eligible === true;
      return <tr key={stage}>
        <th scope="row">{EXEC_STAGE_LABELS[stage]}</th>
        <td><span className="ds-status" data-tone={ok ? 'success' : 'warning'}>{ok ? t('agents.canBeDelegated') : t('agents.cannotBeDelegated')}</span></td>
        <td>{ok ? (e!.requireManagedRecheck ? t('agents.canBeDelegatedResultsNeedA') : t('agents.eligible'))
          : <>{(e?.reasons ?? ['probe_missing']).map((r) => reasonText(r)).join(t('agents.format'))}
            <span className="hint agent-work-note">{e?.managedAlternative.available ? t('agents.youCanSwitchToAManaged') : ''}</span></>}</td>
      </tr>;
    })}</tbody>
  </table></div>;
}

function ProbeResult({ probe }: { probe?: ExecProbe }) {
  if (!probe) return <p className="muted">{t('agents.noEnvironmentCheckYet')}</p>;
  return <div className="agent-probe-result">
    <strong>{t('agents.latestCheck')}</strong>{' '}
    <span className="ds-status" data-tone={probe.status === 'passed' ? 'success' : probe.status === 'pending' ? undefined : 'warning'}>{PROBE_STATUS[probe.status]}</span>
    <span className="muted"> {probe.completedAt ? formatDate(probe.completedAt) : t('agents.checkExpires', { date: formatDate(probe.expiresAt) })}{probe.browser ? ` · ${probe.browser}` : ''}</span>
    {probe.items.length ? <ul className="agent-probe">{probe.items.map((i, n) => <li key={n}>
      {t('agents.valueValue2Format', { value: CHECK_TEXT[i.check] ?? i.check, value2: i.target ? t('agents.targetFormat', { target: i.target }) : '' })}<strong>{i.status === 'ok' ? t('common.passed') : t('common.failed')}</strong>{i.reason ? ` — ${reasonText(i.reason)}` : ''}
    </li>)}</ul> : null}
  </div>;
}

function PolicyForm({ api, workspaceId, instanceId, view, onSaved, onDirty }: { api: AgentExecutionApi; workspaceId: string; instanceId: string; view: ExecutionView; onSaved: (scopeChanged: boolean) => void; onDirty: (d: boolean) => void }) {
  const uid = useId();
  const p = view.policy;
  const [dir, setDir] = useState<ExecDirectory>(p.directory);
  const [origins, setOrigins] = useState(p.origins.join('\n'));
  const [checks, setChecks] = useState<Record<string, { path: string; marker: string }>>(() => Object.fromEntries(p.siteChecks.map((c) => [c.origin, { path: c.path ?? '', marker: c.marker ?? '' }])));
  const [stages, setStages] = useState<ExecStage[]>(p.stages);
  const [recheck, setRecheck] = useState(p.requireManagedRecheck);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const originList = origins.split('\n').map((s) => s.trim()).filter(Boolean);
  const valid = stages.length > 0 && (dir.mode === 'isolated' || (dir.rootId ?? '') !== '');
  const toggle = (s: ExecStage) => { setStages((x) => x.includes(s) ? x.filter((y) => y !== s) : [...x, s]); onDirty(true); };
  const touch = <T,>(set: (v: T) => void) => (v: T) => { set(v); onDirty(true); };

  async function save() {
    setBusy(true); setError(undefined);
    try {
      const saved = await api.putExecution(workspaceId, instanceId, {
        expectedRevision: p.revision, directory: dir.mode === 'isolated' ? { mode: 'isolated', access: 'read_write' } : { mode: 'existing', rootId: dir.rootId, relativePath: dir.relativePath || undefined, access: dir.access },
        origins: originList, siteChecks: originList.filter((o) => checks[o]?.path || checks[o]?.marker).map((o) => ({ origin: o, path: checks[o]?.path || undefined, marker: checks[o]?.marker || undefined })),
        stages, accounts: p.accounts.map(({ accountId, origin, credentialMode }) => ({ accountId, origin, credentialMode })), requireManagedRecheck: recheck, confirmDirectDisclosure: false, // 帳號模式由「帳號登入模式」面板維護（AA-09）
      });
      onDirty(false); onSaved(saved.scopeRevision !== p.scopeRevision);
    } catch (cause) {
      setError(cause instanceof ApiError && cause.code === 'revision_conflict' ? t('agents.someoneElseUpdatedThePolicyThe') : errorMessage(cause));
      if (cause instanceof ApiError && cause.code === 'revision_conflict') onSaved(false);
    } finally { setBusy(false); }
  }

  return <details className="agent-exec-policy" open={!view.configured}>
    <summary>{t('agents.runPolicy', { value: view.configured ? t('agents.version', { revision: p.revision }) : t('agents.notSet') })}</summary>
    <form className="agent-form" onSubmit={(e) => { e.preventDefault(); if (valid && !busy) void save(); }}>
      <fieldset><legend>{t('agents.directory')}</legend>
        <label className="agent-check"><input type="radio" name={`${uid}-mode`} checked={dir.mode === 'existing'} onChange={() => touch(setDir)({ mode: 'existing', rootId: dir.rootId, relativePath: dir.relativePath, access: 'read' })} />{t('agents.existingDirectoryUnderARootThe')}</label>
        <label className="agent-check"><input type="radio" name={`${uid}-mode`} checked={dir.mode === 'isolated'} onChange={() => touch(setDir)({ mode: 'isolated', access: 'read_write' })} />{t('agents.isolatedDirectoryTemporaryForEachAttempt')}</label>
      </fieldset>
      {dir.mode === 'existing' ? <div className="row">
        <label className="settings-field">{t('agents.rootDirectoryCodeRootid')}<input className="text-input" value={dir.rootId ?? ''} maxLength={32} onChange={(e) => touch(setDir)({ ...dir, rootId: e.target.value.trim() })} /></label>
        <label className="settings-field">{t('agents.relativePath')}<input className="text-input" value={dir.relativePath ?? ''} placeholder={t('agents.eGShop')} onChange={(e) => touch(setDir)({ ...dir, relativePath: e.target.value.trim() })} /></label>
        <label className="settings-field">{t('agents.access')}<select className="text-input" value={dir.access} onChange={(e) => touch(setDir)({ ...dir, access: e.target.value as ExecDirectory['access'] })}><option value="read">{t('agents.readOnlyChecksDoNotWrite')}</option><option value="read_write">{t('agents.writableChecksOnlyCreateAndRemove')}</option></select></label>
      </div> : null}
      <p className="hint">{t('agents.onlyRootDirectoryCodesRegisteredWhen')}</p>
      <label className="settings-field">{t('agents.approvedSitesOneOriginPerLine')}
        <textarea className="text-input" rows={3} value={origins} placeholder="https://shop.example.test" onChange={(e) => touch(setOrigins)(e.target.value)} /></label>
      {originList.length ? <fieldset><legend>{t('agents.pageToCheckOptionalOpensBy')}</legend>
        {originList.map((o) => <div className="row" key={o}>
          <span className="agent-instance-id">{o}</span>
          <label className="settings-field">{t('agents.pathOfAPageWithoutSide')}<input className="text-input" value={checks[o]?.path ?? ''} placeholder="/health" onChange={(e) => { setChecks({ ...checks, [o]: { path: e.target.value.trim(), marker: checks[o]?.marker ?? '' } }); onDirty(true); }} /></label>
          <label className="settings-field">{t('agents.expectedPageMarker')}<input className="text-input" value={checks[o]?.marker ?? ''} maxLength={128} onChange={(e) => { setChecks({ ...checks, [o]: { path: checks[o]?.path ?? '', marker: e.target.value } }); onDirty(true); }} /></label>
        </div>)}
      </fieldset> : null}
      <fieldset><legend>{t('agents.delegatedStagesUnselectedStagesAreNot')}</legend>
        {EXEC_STAGES.map((s) => <label key={s} className="agent-check"><input type="checkbox" checked={stages.includes(s)} onChange={() => toggle(s)} />{EXEC_STAGE_LABELS[s]}</label>)}
      </fieldset>
      <label className="agent-check"><input type="checkbox" checked={recheck} onChange={(e) => touch(setRecheck)(e.target.checked)} />{t('agents.requireAManagedReCheckFor')}</label>
      {error ? <div role="alert"><Notice message={error} /></div> : null}
      <div className="action-row"><button type="submit" className="button primary" disabled={!valid || busy}>{busy ? t('common.saving') : t('agents.savePolicy')}</button>
        {!valid ? <span className="muted">{t('agents.selectAtLeastOneStageAnd')}</span> : null}</div>
    </form>
  </details>;
}
