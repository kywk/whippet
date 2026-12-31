import { t } from './i18n';
import { useState } from 'react';
import { errorMessage } from './api';
import type { AgentAdminApi, AgentSource, CorgiParentReport } from './agentTypes';
import { Notice, formatDate } from './components';

const STATUS_TEXT = { get ok() { return t('common.passed'); }, get failed() { return t('common.failed2'); } } as const;
const reasons: Record<string, string> = {
  get discovery_failed() { return t('agents.couldNotReadTheParentProject'); },
  get alias_not_published() { return t('agents.notPublishedOrTheCurrentKey'); },
  get alias_paused() { return t('agents.theAliasIsPausedCheckThe'); },
  get alias_status_unknown() { return t('agents.couldNotConfirmTheAliasStatus'); },
  get verification_key_unavailable() { return t('agents.couldNotGetTheEd25519Public'); },
  get not_configured() { return t('agents.theConnectionIsNotFullySet'); },
};

export function CorgiParentPanel({ api, source, canManage }: { api: AgentAdminApi; source: AgentSource; canManage: boolean }) {
  const [busy, setBusy] = useState(false);
  const [report, setReport] = useState<CorgiParentReport>();
  const [error, setError] = useState<string>();
  if (!canManage) return null;
  async function run() {
    setBusy(true); setError(undefined); setReport(undefined);
    try { setReport(await api.corgiParent(source.id)); }
    catch (cause) { setError(errorMessage(cause)); }
    finally { setBusy(false); }
  }
  return <div className="agent-section" aria-label={t('agents.parentProjectDiagnostics', { name: source.name })}>
    <h4>{t('agents.parentProjectConnection')}</h4>
    <p>{t('agents.checksTheA2aAliasesWorkspaceSetup')}</p>
    <button type="button" className="button secondary" disabled={busy || !source.configured}
      onClick={() => void run()} aria-label={t('agents.checkConnection', { name: source.name })}>{busy ? t('agents.checking2') : t('agents.checkConnection2')}</button>
    {!source.configured ? <p className="hint">{t('agents.setTheGatewayAddressParentProject')}</p> : null}
    <div role="status" aria-live="polite">
      {error ? <Notice message={error} /> : null}
      {report ? <>
        <p><strong>{report.ok ? t('agents.allChecksPassed') : t('agents.someChecksDidNotPass')}</strong>{t('agents.projectidDateFormat', { projectId: report.projectId, date: formatDate(report.checkedAt) })}</p>
        <ul className="agent-probe" aria-label={t('agents.checkDetails')}>
          {report.checks.map((c, i) => <li key={`${c.check}-${i}`} className={c.status === 'failed' ? 'agent-status-bad' : undefined}>
            {t('agents.checkValueValue2Value3Format', { check: c.check, value: STATUS_TEXT[c.status], value2: c.reason ? t('agents.valueFormat2', { value: reasons[c.reason] ?? c.reason }) : '', value3: c.detail ? ` — ${c.detail}` : '' })}</li>)}
        </ul>
      </> : null}
    </div>
  </div>;
}
