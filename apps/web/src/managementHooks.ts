import { t } from './i18n';
import { useEffect, useRef, useState } from 'react';
import { ApiError, errorMessage } from './api';

export async function collectAiPages<T extends { id: string }>(load: (after: string | null) => Promise<{ items: T[]; nextAfter: string | null }>): Promise<T[]> {
  const items = new Map<string, T>();
  const seen = new Set<string>();
  let after: string | null = null;
  do {
    const page = await load(after);
    for (const item of page.items) items.set(item.id, item);
    after = page.nextAfter;
    if (after !== null) {
      if (!after || seen.has(after)) throw new ApiError(t('admin.theManagementListHasARepeated'), 'INVALID_RESPONSE');
      seen.add(after);
    }
  } while (after !== null);
  return [...items.values()];
}

export function useAiRefresh(retry: () => void, enabled: boolean, interval = 5000) {
  useEffect(() => {
    if (!enabled) return;
    const timer = window.setInterval(() => { if (!document.hidden) retry(); }, interval);
    return () => window.clearInterval(timer);
  }, [enabled, interval, retry]);
}

export function useAiMutation(onAccessChanged: () => void, refresh?: () => void) {
  const request = useRef<AbortController | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  useEffect(() => () => request.current?.abort(), []);

  async function submit(task: (signal: AbortSignal) => Promise<void>) {
    if (request.current) return;
    const controller = new AbortController();
    request.current = controller;
    setBusy(true);
    setError(undefined);
    try { await task(controller.signal); }
    catch (cause) {
      if (controller.signal.aborted) return;
      setError(errorMessage(cause));
      if (cause instanceof ApiError) {
        if (cause.status === 401 || cause.status === 403) onAccessChanged();
        if (cause.status === 409) refresh?.();
      }
    } finally {
      if (request.current === controller) {
        request.current = null;
        if (!controller.signal.aborted) setBusy(false);
      }
    }
  }

  function cancel() {
    request.current?.abort();
    request.current = null;
    setBusy(false);
    setError(undefined);
  }

  return { busy, error, setError, submit, cancel };
}
