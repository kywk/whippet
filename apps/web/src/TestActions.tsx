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
      <input type="checkbox" checked={customReport} disabled={disabled || busy} onChange={(event) => setCustomReport(event.target.checked)} />產出客製報告
    </label> : null}
    <button type="button" className="button primary" disabled={disabled || busy} aria-describedby={reasonId} onClick={() => { void submit(); }}>
      <PlayIcon />{busy ? '送出中…' : label}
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
    } catch (cause) { if (!request.signal.aborted) setError(`${errorMessage(cause)} 請重新整理紀錄確認取消狀態。`); }
    finally { if (!request.signal.aborted) setBusy(false); lock.current = false; }
  }
  return <><button className="button secondary compact" disabled={busy || run.status === 'cancelling'} onClick={cancel} aria-label={`取消 Run ${run.id}`}>{busy || run.status === 'cancelling' ? '取消中…' : '取消執行'}</button>
    {error ? <Notice message={error} /> : null}</>;
}
