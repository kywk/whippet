import { t } from './i18n';
import { sentence } from './notices';
import { useEffect, useState } from 'react';
import { formatDate } from './time';

const labels = {
  server: 'Server', get db() { return t('admin.database'); }, get flyway() { return t('admin.flywayBaseline'); }, get storage() { return t('admin.reportStorage'); }, get vault() { return t('admin.vault'); },
  get manager() { return t('admin.managerConnection'); }, get capacity() { return t('admin.runSlots'); }, worker: 'Worker', get site() { return t('admin.testSiteConnection'); },
};
const statuses = { get healthy() { return t('admin.healthy'); }, get warning() { return t('admin.warning'); }, get blocked() { return t('admin.blocked'); }, get unknown() { return t('common.unknown'); } };
const reasons: Record<string, string> = {
  ok: '', get busy() { return t('admin.busy'); }, get offline() { return t('admin.offline'); }, get expired() { return t('admin.expired'); }, get expiring() { return t('admin.expiresWithin14Days'); },
  get stale() { return t('admin.evidenceExpired'); }, get no_evidence() { return t('admin.evidenceMissing'); }, get timeout() { return t('admin.queryTimedOut'); }, get unavailable() { return t('admin.unavailable'); },
};

export type AdminHealthItem = {
  component: keyof typeof labels;
  status: keyof typeof statuses;
  checkedAt: string;
  reasonCode: string;
  action: string;
  actionCode?: string;
  affectedCapabilities: string[];
};

async function readHealth(signal: AbortSignal, apiBase: string): Promise<AdminHealthItem[]> {
  const response = await fetch(`${apiBase.replace(/\/+$/, '')}/admin/health`, { signal, cache: 'no-store', redirect: 'error' });
  if (!response.ok) throw new Error();
  const { items } = await response.json();
  if (!Array.isArray(items) || items.length !== Object.keys(labels).length ||
      new Set(items.map(item => item.component)).size !== items.length ||
      !items.every(item => Object.hasOwn(labels, item.component) && Object.hasOwn(statuses, item.status) &&
        Number.isFinite(Date.parse(item.checkedAt)) && Array.isArray(item.affectedCapabilities))) throw new Error();
  return items;
}

export function AdminHealth({ apiBase, load = readHealth }: {
  apiBase: string;
  load?: (signal: AbortSignal, apiBase: string) => Promise<AdminHealthItem[]>;
}) {
  const [items, setItems] = useState<AdminHealthItem[]>([]);
  const [failed, setFailed] = useState(false);
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    let pending = false;
    async function refresh() {
      if (pending) return;
      pending = true;
      try {
        const result = await load(signal, apiBase);
        if (!signal.aborted) { setItems(result); setFailed(false); }
      } catch {
        if (!signal.aborted) { setFailed(true); setItems([]); }
      } finally {
        pending = false;
      }
    }
    void refresh();
    const poll = window.setInterval(refresh, 30000);
    const clock = window.setInterval(() => setNow(Date.now()), 1000);
    return () => { controller.abort(); window.clearInterval(poll); window.clearInterval(clock); };
  }, [load, apiBase]);
  return <section className="access-view" aria-labelledby="health-title"><div className="ds-panel">
    <div className="ds-panel-head"><h2 id="health-title">{t('admin.systemHealth')}</h2></div>
    <p className="muted">{t('admin.updatesEvery30SecondsPublishedScripts')}</p>
    {failed ? <p role="alert">{t('admin.couldNotLoadTheStatusCheck')}</p> :
      items.length === 0 ? <p role="status">{t('admin.loadingCheckResults')}</p> :
      <div style={{ overflowX: 'auto', marginTop: 12 }} tabIndex={0} role="region" aria-labelledby="health-title">
        <table>
          <thead><tr>{[t('admin.component'), t('admin.status'), t('admin.checked'), t('admin.affectedFeatures'), t('admin.suggestedAction')].map(title =>
            <th key={title} scope="col">{title}</th>)}</tr></thead>
          <tbody>{items.map(item => {
            const stale = now - Date.parse(item.checkedAt) > 90000;
            const reason = reasons[stale ? 'stale' : item.reasonCode];
            return <tr key={item.component}>
              <th scope="row">{labels[item.component]}</th>
              <td>{statuses[stale ? 'unknown' : item.status]}{reason && ' · ' + reason}</td>
              <td><time dateTime={item.checkedAt}>{formatDate(item.checkedAt)}</time></td>
              <td>{stale ? t('common.toBeConfirmed') : item.affectedCapabilities.join(t('common.format')) || '—'}</td>
              <td>{stale ? t('admin.checkThatTheEvidenceSourceIs') : sentence(item.action, item.actionCode)}</td>
            </tr>;
          })}</tbody>
        </table>
      </div>}
  </div></section>;
}
