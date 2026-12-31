import { t } from './i18n';
import { useEffect, useState } from 'react';
import { ApiError } from './api';
import { formatDate } from './components';
import { SessionLiveView } from './LiveView';
import type { BrowserSession, WhippetApi } from './types';

export function WorkspaceBrowserSessions({ api, apiBase, workspaceId, active }: { api: WhippetApi; apiBase: string; workspaceId: string; active: boolean }) {
  const [items, setItems] = useState<BrowserSession[]>([]);
  const [selected, setSelected] = useState<string>();
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string>();
  const [refresh, setRefresh] = useState(0);

  useEffect(() => {
    if (!active) {
      setItems([]); setSelected(undefined); setLoading(false);
      return;
    }
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout> | undefined;
    async function load() {
      setLoading(true);
      try {
        const next = await api.listBrowserSessions(workspaceId, controller.signal);
        if (controller.signal.aborted) return;
        setItems(next);
        setSelected((id) => next.some((item) => item.sessionId === id && item.state === 'ready') ? id : undefined);
        setError(undefined);
      } catch (cause) {
        if (controller.signal.aborted) return;
        setItems([]); setSelected(undefined);
        setError(cause instanceof ApiError && cause.status === 401 ? t('live.theAdminSessionHasExpiredSign') : t('live.couldNotLoadTheBrowserSessions'));
      } finally {
        if (!controller.signal.aborted) {
          setLoading(false);
          timer = setTimeout(load, 10_000);
        }
      }
    }
    void load();
    return () => { controller.abort(); clearTimeout(timer); };
  }, [api, workspaceId, active, refresh]);

  const viewed = items.find((item) => item.sessionId === selected && item.state === 'ready');
  return <section className="workspace-browser-sessions" aria-labelledby="browser-sessions-title">
    <div className="section-heading"><h3 id="browser-sessions-title">{t('live.browserSessions')}</h3><button className="button quiet compact" disabled={!active || loading} onClick={() => setRefresh((value) => value + 1)}>{t('common.reload')}</button></div>
    {error ? <p className="blocked-hint" role="alert">{error}</p> : null}
    {active && !error && !loading && items.length === 0 ? <p className="inline-hint">{t('live.noBrowserSessionsToList')}</p> : null}
    {items.length ? <ul className="browser-session-list">{items.map((item) => <li key={item.sessionId}>
      <div><strong>Session <span className="identifier">{item.sessionId.slice(0, 8)}</span></strong><p className="settings-meta">{t('live.createdEnds', { value: item.state === 'ready' ? t('live.canBeWatched') : t('live.starting'), date: formatDate(item.createdAt), date2: formatDate(item.deadlineAt) })}</p></div>
      {item.state === 'ready' ? <button className="button secondary compact" disabled={!active || selected === item.sessionId} onClick={() => setSelected(item.sessionId)}>{t('common.watchLive')}</button> : null}
    </li>)}</ul> : null}
    {active && viewed ? <SessionLiveView key={`${viewed.sessionId}:${viewed.leaseId}`} sessionId={viewed.sessionId} leaseId={viewed.leaseId} apiBase={apiBase} onClose={() => setSelected(undefined)} /> : null}
    <p className="inline-hint">{t('live.onlyLeasesThatCanBeListed')}</p>
  </section>;
}
