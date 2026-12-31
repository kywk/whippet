import { t } from '../i18n';
import { sentence } from '../notices';
import { progressEvent, trackProgress } from './progress';
import type { WhippetApi } from '../types';
import { ApiError, errorMessage } from './errors';
import { optionalString, record, string } from './parse';
import type { Request } from './transport';

export interface MessageProgress {
  text: string;
  cancel?: () => Promise<void>;
  refresh?: boolean;
  /** 收據尚未查到，仍可能已受理。 */
  pending?: boolean;
}

declare module '../types' {
  interface WhippetApi {
    watchMessage?(target: string, listener: (progress?: MessageProgress) => void): () => void;
  }
}

export function createMessages(request: Request) {
  const id = encodeURIComponent;
  const listeners = new Map<string, { notify: (progress?: MessageProgress) => void; controller: AbortController; denied?: string }>();
  const following = new Map<string, AbortSignal>();
  const storageKey = (target: string) => `whippet.message.${target}`;
  function saved(target: string) {
    try { return sessionStorage.getItem(storageKey(target)); } catch { return null; }
  }
  function remember(target: string, key?: string) {
    try {
      if (key) sessionStorage.setItem(storageKey(target), key);
      else sessionStorage.removeItem(storageKey(target));
    } catch { /* Server 仍可從對話還原。 */ }
  }

  async function follow(target: string, workspace: string, key: string, signal?: AbortSignal,
    submission?: { path: string; body: unknown }, initial?: Record<string, unknown>) {
    const path = `/workspaces/${id(workspace)}/message-requests/${id(key)}`;
    const listener = listeners.get(target);
    const lifetime = listener && signal ? AbortSignal.any([listener.controller.signal, signal])
      : listener?.controller.signal ?? signal ?? new AbortController().signal;
    const notify = (value?: MessageProgress) => {
      if (!lifetime.aborted) listener?.notify(value);
    };
    const post = () => request(submission!.path, 'POST', lifetime, submission!.body, false, [200, 202], undefined, undefined, key);
    const wake = new EventTarget();
    let sequence = 0, minimum = 0, replay = false;
    let current: Record<string, unknown> | undefined;
    const merge = (value: unknown) => {
      const data = record(value);
      if (data.requestId !== key || !Number.isSafeInteger(data.sequence) || Number(data.sequence) < 1) throw new ApiError(t('api.theMessageReceiptDoesNotMatch'), 'INVALID_RESPONSE');
      if (Number(data.sequence) > sequence) { sequence = Number(data.sequence); current = data; }
    };
    const cancel = async () => {
      try { merge(await request(path + '/cancel', 'POST', lifetime)); wake.dispatchEvent(new Event('change')); }
      catch (error) { notify({ text: errorMessage(error), cancel }); }
    };
    if (initial) merge(initial);
    following.set(target, lifetime);
    remember(target, key);
    try {
      if (submission) {
        try { merge(await post()); }
        catch (error) {
          if (lifetime.aborted) throw error;
          if (error instanceof ApiError && error.status && (error.status < 500 || error.code === 'gateway_unavailable')) {
            remember(target);
            throw error;
          }
          minimum = error instanceof ApiError ? error.retryAfter : 0;
          replay = true;
        }
      }
      const done = () => !!current && !['accepted', 'classifying'].includes(string(current.state));
      function show() {
        if (done()) return;
        if (current) notify({ text: current.state === 'classifying' ? t('api.workingOutTheTestRequest') : t('api.acceptedWaitingToBeSorted'), cancel });
        else notify({ text: t('api.checkingWhetherTheMessageWasAccepted'), pending: true });
      }
      lifetime.throwIfAborted();
      show();
      await trackProgress({
        signal: lifetime, wake, minimum, done, cursor: () => sequence || undefined,
        events: (after, active) => progressEvent(request, path, 'receipt', key, after, active),
        async read(active) {
          try {
            const value = await request(path, 'GET', active);
            active.throwIfAborted();
            merge(value);
          } catch (lookup) {
            active.throwIfAborted();
            if (!replay || !(lookup instanceof ApiError) || lookup.status !== 404) throw lookup;
            replay = false;
            merge(await post());
          }
          replay = false;
          show();
        },
      });
      lifetime.throwIfAborted();
      remember(target);
      notify(undefined);
      return current!;
    } catch (error) {
      if (!lifetime.aborted && error instanceof ApiError) {
        if ([401, 403, 404].includes(error.status)) {
          if (listener) listener.denied = key;
          remember(target);
        } else if (error.code === 'gateway_unavailable') remember(target);
      }
      notify(undefined);
      throw error;
    } finally { if (following.get(target) === lifetime) following.delete(target); }
  }

  function resultError(data: Record<string, unknown>) {
    return new ApiError(t('api.traceId', { string: data.message == null ? t('api.messageCanceled') : sentence(String(data.message), optionalString(data.messageCode)), string2: String(data.requestId) }), String(data.reasonCode ?? data.state));
  }

  function recover(target: string, workspace: string, raw: unknown) {
    const listener = listeners.get(target);
    if (!listener || (following.has(target) && !following.get(target)?.aborted)) return;
    const receipt = raw == null ? undefined : record(raw);
    const pending = receipt && ['accepted', 'classifying'].includes(string(receipt.state));
    const key = pending ? string(receipt.requestId) : saved(target);
    if (key && listener.denied === key) return;
    if (!key) {
      if (receipt?.message) listener.notify({ text: resultError(receipt).message });
      return;
    }
    const { signal } = listener.controller;
    void follow(target, workspace, key, signal, undefined, pending ? receipt : undefined).then(data => {
      if (!signal.aborted) listener.notify({ text: data.message ? resultError(data).message : data.state === 'cancelled' ? t('api.messageCanceled2') : '', refresh: true });
    }).catch(error => {
      if (!signal.aborted) listener.notify({ text: error instanceof ApiError && error.status === 404
        ? t('api.noReceiptWasFoundAndThe') : errorMessage(error) });
    });
  }

  const watchMessage: NonNullable<WhippetApi['watchMessage']> = (target, notify) => {
    const controller = new AbortController();
    listeners.get(target)?.controller.abort();
    listeners.set(target, { notify, controller });
    return () => { controller.abort(); if (listeners.get(target)?.controller === controller) listeners.delete(target); };
  };
  return { follow, recover, resultError, saved, watchMessage };
}

export type Messages = ReturnType<typeof createMessages>;
