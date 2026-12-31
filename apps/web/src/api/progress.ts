import { t } from '../i18n';
import { ApiError } from './errors';
import type { Request } from './transport';

export async function progressEvent(request: Request, path: string, type: 'receipt' | 'workflow',
  id: string, after: number, signal: AbortSignal) {
  const data = await request(`${path}/events?after=${after}`, 'GET', signal, undefined, false, [200, 204]);
  if (data === null) return;
  if (!data || typeof data !== 'object' || !('type' in data) || data.type !== type ||
      !('id' in data) || data.id !== id || !('sequence' in data) || typeof data.sequence !== 'number' ||
      !Number.isSafeInteger(data.sequence) || data.sequence <= after) {
    throw new ApiError(t('api.theProgressEventDoesNotMatch'), 'INVALID_RESPONSE');
  }
  return data.sequence;
}

function wait(ms: number, signal: AbortSignal) {
  return new Promise<void>(resolve => {
    const timer = setTimeout(done, ms);
    function done() {
      clearTimeout(timer);
      signal.removeEventListener('abort', done);
      resolve();
    }
    signal.addEventListener('abort', done);
    if (signal.aborted) done();
  });
}

// One reader owns the cursor. Notifications only invalidate the last snapshot.
export async function trackProgress(options: {
  signal: AbortSignal;
  cursor: () => number | undefined;
  done: () => boolean;
  read: (signal: AbortSignal) => Promise<void>;
  events: (after: number, signal: AbortSignal) => Promise<number | undefined>;
  wake?: EventTarget;
  minimum?: number;
}) {
  const { signal, cursor, done, read, events, wake } = options;
  let operation = new AbortController();
  let refresh = cursor() == null;
  let delay = 1000;
  let target = 0;
  let catchUp = false;
  const hidden = () => typeof document !== 'undefined' && document.hidden;
  function restart() {
    operation.abort();
    operation = new AbortController();
    refresh = true;
  }
  signal.addEventListener('abort', restart);
  wake?.addEventListener('change', restart);
  if (typeof document !== 'undefined') document.addEventListener('visibilitychange', restart);
  if (typeof window !== 'undefined') window.addEventListener?.('online', restart);
  try {
    if (options.minimum) await wait(options.minimum, signal);
    while (!signal.aborted && !done()) {
      const active = operation.signal;
      if (hidden()) {
        await new Promise<void>(resolve => active.addEventListener('abort', () => resolve(), { once: true }));
        continue;
      }
      try {
        if (refresh) {
          await read(active);
          if (active.aborted || done()) continue;
          if ((cursor() ?? -1) < target) {
            // A shared GET may have started before the event committed.
            if (!catchUp) throw new Error(t('api.waitingForProgressToSync'));
            catchUp = false;
            continue;
          }
          refresh = false;
        }
        const next = await events(cursor()!, active);
        if (active.aborted) continue;
        delay = 1000;
        if (next !== undefined) {
          target = next;
          catchUp = true;
          refresh = true;
        }
      } catch (error) {
        if (active.aborted) continue;
        if (error instanceof ApiError && ([401, 403, 404].includes(error.status) || error.code === 'gateway_unavailable')) throw error;
        refresh = true;
        await wait(Math.max(delay, error instanceof ApiError ? error.retryAfter : 0), active);
        delay = Math.min(15000, delay * 2);
      }
    }
    signal.throwIfAborted();
  } finally {
    signal.removeEventListener('abort', restart);
    wake?.removeEventListener('change', restart);
    if (typeof document !== 'undefined') document.removeEventListener('visibilitychange', restart);
    if (typeof window !== 'undefined') window.removeEventListener?.('online', restart);
  }
}
