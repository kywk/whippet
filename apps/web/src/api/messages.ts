import type { WhippetApi } from '../types';
import { ApiError, errorMessage } from './errors';
import { record, string } from './parse';
import type { Request } from './transport';

export interface MessageProgress {
  text: string;
  cancel?: () => Promise<void>;
  refresh?: boolean;
}

declare module '../types' {
  interface WhippetApi {
    watchMessage?(target: string, listener: (progress?: MessageProgress) => void): () => void;
  }
}

function waitForPoll(ms: number, signal?: AbortSignal, minimum = 0) {
  return new Promise<void>((resolve, reject) => {
    const until = Date.now() + minimum;
    let timer: ReturnType<typeof setTimeout>;
    function done() {
      clearTimeout(timer);
      if (typeof document !== 'undefined') document.removeEventListener('visibilitychange', visible);
      signal?.removeEventListener('abort', done);
      if (signal?.aborted) reject(new DOMException('已停止查詢', 'AbortError'));
      else resolve();
    }
    function visible() {
      clearTimeout(timer);
      if (typeof document !== 'undefined' && document.hidden) return;
      if (Date.now() < until) timer = setTimeout(visible, until - Date.now());
      else done();
    }
    timer = setTimeout(visible, Math.max(ms, minimum));
    if (typeof document !== 'undefined') document.addEventListener('visibilitychange', visible);
    signal?.addEventListener('abort', done, { once: true });
    if (signal?.aborted) done();
  });
}

export function createMessages(request: Request) {
  const id = encodeURIComponent;
  const listeners = new Map<string, { notify: (progress?: MessageProgress) => void; controller: AbortController }>();
  const following = new Set<string>();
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
    const notify = (value?: MessageProgress) => {
      if (!signal?.aborted) listeners.get(target)?.notify(value);
    };
    const post = () => request(submission!.path, 'POST', signal, submission!.body, false, [200, 202], undefined, undefined, key);
    const read = () => request(path, 'GET', signal);
    let sequence = 0, delay = 0, minimum = 0, replay = false;
    let current: Record<string, unknown> | undefined;
    const merge = (value: unknown) => {
      const data = record(value);
      if (data.requestId !== key || !Number.isSafeInteger(data.sequence) || Number(data.sequence) < 1) throw new ApiError('訊息收據不符。', 'INVALID_RESPONSE');
      if (Number(data.sequence) > sequence) { sequence = Number(data.sequence); current = data; }
    };
    const cancel = async () => {
      try { merge(await request(path + '/cancel', 'POST', signal)); }
      catch (error) { notify({ text: errorMessage(error), cancel }); }
    };
    if (initial) merge(initial);
    following.add(target);
    remember(target, key);
    try {
      if (submission) {
        try { merge(await post()); }
        catch (error) {
          if (signal?.aborted) throw error;
          if (error instanceof ApiError && error.status && (error.status < 500 || error.code === 'gateway_unavailable')) {
            remember(target);
            throw error;
          }
          minimum = error instanceof ApiError ? error.retryAfter : 0;
          replay = true;
        }
      }
      while (!signal?.aborted) {
        if (current && !['accepted', 'classifying'].includes(string(current.state))) {
          remember(target);
          notify(undefined);
          return current;
        }
        if (current) notify({ text: current.state === 'classifying' ? '正在判斷測試需求…' : '已受理，等待分類…', cancel });
        else notify({ text: '正在查詢訊息是否已受理…' });
        await waitForPoll(current && !initial ? [1000, 2000, 4000, 5000][Math.min(delay++, 3)] : 0, signal, minimum);
        initial = undefined;
        minimum = 0;
        if (current && current.state !== 'accepted' && current.state !== 'classifying') continue;
        try {
          try { merge(await read()); }
          catch (lookup) {
            if (!replay || !(lookup instanceof ApiError) || lookup.status !== 404) throw lookup;
            replay = false;
            merge(await post());
          }
          replay = false;
        } catch (error) {
          if (error instanceof ApiError && error.code === 'gateway_unavailable') {
            remember(target);
            throw error;
          }
          if (!(error instanceof ApiError) || (error.status !== 429 && error.status < 500 && error.code !== 'NETWORK_ERROR' && error.code !== 'REQUEST_TIMEOUT')) throw error;
          minimum = Math.max(1000, error.retryAfter);
        }
      }
      throw new DOMException('已停止查詢', 'AbortError');
    } catch (error) {
      notify(undefined);
      throw error;
    } finally { following.delete(target); }
  }

  function resultError(data: Record<string, unknown>) {
    return new ApiError(`${data.message ?? '訊息已取消。'}（追蹤碼 ${data.requestId}）`, String(data.reasonCode ?? data.state));
  }

  function recover(target: string, workspace: string, raw: unknown) {
    const listener = listeners.get(target);
    if (!listener || following.has(target)) return;
    const receipt = raw == null ? undefined : record(raw);
    const pending = receipt && ['accepted', 'classifying'].includes(string(receipt.state));
    const key = pending ? string(receipt.requestId) : saved(target);
    if (!key) {
      if (receipt?.message) listener.notify({ text: resultError(receipt).message });
      return;
    }
    const { signal } = listener.controller;
    void follow(target, workspace, key, signal, undefined, pending ? receipt : undefined).then(data => {
      if (!signal.aborted) listener.notify({ text: data.message ? resultError(data).message : data.state === 'cancelled' ? '已取消訊息。' : '', refresh: true });
    }).catch(error => {
      if (!signal.aborted) listener.notify({ text: error instanceof ApiError && error.status === 404
        ? '查無收據且未保留原文，請先人工確認對話與執行紀錄再送出。' : errorMessage(error) });
    });
  }

  const watchMessage: NonNullable<WhippetApi['watchMessage']> = (target, notify) => {
    const controller = new AbortController();
    listeners.set(target, { notify, controller });
    return () => { controller.abort(); listeners.delete(target); };
  };
  return { follow, recover, resultError, saved, watchMessage };
}

export type Messages = ReturnType<typeof createMessages>;
