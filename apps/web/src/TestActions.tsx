import { t } from './i18n';
import { useEffect, useRef, useState } from 'react';
import { errorMessage } from './api';
import { Notice } from './components';
import { PlayIcon } from './icons';
import { isActiveRun } from './types';
import type { Run, WhippetApi } from './types';

export function ManualRunControls({ label, hasCustomReport, disabled, busy, reasonId, onRun }: {
  label: string; hasCustomReport?: boolean; disabled: boolean; busy: boolean; reasonId?: string;
  onRun: (customReport?: boolean) => Promise<boolean>;
}) {
  const [customReport, setCustomReport] = useState(true);
  async function submit() {
    if (await onRun(hasCustomReport ? customReport : undefined)) setCustomReport(true);
  }
  return <div className="manual-run-controls">
    {hasCustomReport ? <label className="checkbox-label manual-report-checkbox">
      <input type="checkbox" checked={customReport} disabled={disabled || busy} onChange={(event) => setCustomReport(event.target.checked)} />{t('test.createCustomReport')}
    </label> : null}
    <button type="button" className="button primary" disabled={disabled || busy} aria-describedby={reasonId} onClick={() => { void submit(); }}>
      <PlayIcon />{busy ? t('common.sending') : label}
    </button>
  </div>;
}

export function CancelRunButton({ api, run, onUpdated }: { api: WhippetApi; run: Run; onUpdated: (run: Run) => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const lock = useRef(false);
  const controller = useRef<AbortController | null>(null);
  useEffect(() => () => controller.current?.abort(), []);
  if (!isActiveRun(run)) return null;
  async function cancel() {
    if (lock.current) return;
    lock.current = true; setBusy(true); setError(undefined);
    const request = new AbortController(); controller.current = request;
    try {
      const updated = await api.cancelRun(run.id, request.signal);
      if (!request.signal.aborted) onUpdated(updated);
    } catch (cause) { if (!request.signal.aborted) setError(t('test.refreshTheHistoryToCheckWhether', { errorMessage: errorMessage(cause) })); }
    finally { if (!request.signal.aborted) setBusy(false); lock.current = false; }
  }
  return <><button className="button secondary compact" disabled={busy || run.status === 'cancelling'} onClick={cancel} aria-label={t('test.cancelTask', { id: run.id })}>{busy || run.status === 'cancelling' ? t('test.canceling') : t('test.cancelRun')}</button>
    {error ? <Notice message={error} /> : null}</>;
}
