import { ApiError } from './errors';

const aiErrors: Record<string, string> = {
  invalid_request: '請檢查輸入欄位。', protected_transport_required: 'Server 尚未確認此連線的傳輸保護。',
  unauthorized: '登入已失效，請重新登入。', forbidden: '目前身分無法執行此操作。', not_found: '找不到此資源。',
  stale_revision: '資料版本已變更，請確認重新載入的狀態後再操作。', conflict: '資源目前的狀態無法執行這項操作。',
  workspace_archiving: 'Workspace 正在封存。', workspace_archived: 'Workspace 已封存。',
  action_unavailable: '此資源目前未開放這項操作。', resource_busy: '仍有工作或資源待結案，請等候回收。',
  agent_not_ready: 'Agent 尚未就緒。', credential_unavailable: '憑證已失效、撤銷，或版本已變更。',
  idempotency_conflict: '此請求編號已有不同內容，請確認原操作的結果。', unsupported_combination: '目前未提供這個執行設定組合。',
  disabled: 'Server 尚未啟用此功能。', secrets_unavailable: 'Server 的機密儲存服務目前無法使用。', rate_limited: '請求過於頻繁，請稍候再試。',
  HTTP_401: '登入已失效，請重新登入。', HTTP_403: '目前身分無法執行此操作。', HTTP_404: '找不到此 AI 管理介面或資源。',
};

export function createTransport(apiBase: string) {
  const base = apiBase.replace(/\/+$/, '');
  let adminToken = '';

  async function request(path: string, method = 'GET', signal?: AbortSignal, body?: unknown, sensitive: boolean | 'ai' = false,
    expectedStatus?: number | number[], reportStatus?: (status: number) => void, priority?: RequestPriority, key?: string): Promise<unknown> {
    const controller = new AbortController();
    const abort = () => controller.abort();
    signal?.addEventListener('abort', abort, { once: true });
    if (signal?.aborted) abort();
    let timedOut = false;
    // Server waits up to 20 seconds before returning 204.
    const progress = path.includes('/events?after=');
    const timer = setTimeout(() => { timedOut = true; controller.abort(); }, progress ? 25_000 : 12_000);

    try {
      if (adminToken && !isProtectedCredentialTransport(base, window.location.href)) throw new ApiError('管理 key 只能透過 HTTPS 或 loopback 本機連線傳送。', 'INSECURE_TRANSPORT');
      const headers: Record<string, string> = { Accept: 'application/json' };
      if (key) headers['Idempotency-Key'] = key;
      if (body !== undefined) headers['Content-Type'] = 'application/json';
      if (adminToken) headers['X-Whippet-Admin-Token'] = adminToken;
      const response = await fetch(`${base}${path}`, {
        method, credentials: 'include',
        cache: progress || sensitive || adminToken ? 'no-store' : 'default', redirect: sensitive || adminToken ? 'error' : 'follow',
        headers,
        body: body === undefined ? undefined : JSON.stringify(body),
        signal: controller.signal,
        priority,
      });
      const data: unknown = await response.json().catch((error: unknown) => {
        if (controller.signal.aborted) throw error;
        return null;
      });
      if (!response.ok) {
        const body = data && typeof data === 'object' ? (data as Record<string, unknown>).error : null;
        const details = body && typeof body === 'object' ? body as Record<string, unknown> : {};
        if (sensitive === 'ai') {
          const code = typeof details.code === 'string' && Object.hasOwn(aiErrors, details.code) ? details.code : `HTTP_${response.status}`;
          throw new ApiError(aiErrors[code] ?? 'AI 管理請求失敗，請確認目前狀態後再試。', code, response.status);
        }
        if (sensitive) {
          if (details.code === 'protected_transport_required') throw new ApiError('Server 尚未確認此連線的傳輸保護，無法保存或撤銷登入資料。', 'PROTECTED_TRANSPORT_REQUIRED', response.status);
          throw new ApiError(response.status === 409 ? '登入資料版本已變更，請重新載入角色狀態後再試。' : response.status === 503 ? '機密保存服務目前不可用。' : '登入資料操作失敗，請重新載入角色狀態確認結果。', 'CREDENTIALS_ERROR', response.status);
        }
        const failure = new ApiError(
          typeof details.message === 'string' ? details.message : `API 請求失敗（HTTP ${response.status}）。`,
          typeof details.code === 'string' ? details.code : `HTTP_${response.status}`,
          response.status,
        );
        const retry = response.headers.get('Retry-After');
        if (retry) failure.retryAfter = Math.max(0, /^\d+$/.test(retry) ? Number(retry) * 1000 : Date.parse(retry) - Date.now()) || 0;
        throw failure;
      }
      if (expectedStatus !== undefined && !(Array.isArray(expectedStatus) ? expectedStatus : [expectedStatus]).includes(response.status)) throw new ApiError('API 未依契約接受請求，請重新載入確認。', 'INVALID_RESPONSE', response.status);
      if (data === null && response.status !== 204) throw new ApiError('API 未回傳 JSON，請確認 /api 代理設定。', 'INVALID_RESPONSE');
      reportStatus?.(response.status);
      return data;
    } catch (error) {
      if (signal?.aborted) throw new DOMException('請求已取消', 'AbortError');
      if (error instanceof ApiError) throw error;
      if (timedOut) throw new ApiError('API 回應逾時，請確認 Server 連線後重試。', 'REQUEST_TIMEOUT');
      throw new ApiError('無法連線到 API，請確認 Server 與代理設定後重試。');
    } finally {
      clearTimeout(timer);
      signal?.removeEventListener('abort', abort);
    }
  }

  return { base, request, setAdminToken(token: string) { adminToken = token; } };
}

export type Request = ReturnType<typeof createTransport>['request'];

export function isProtectedCredentialTransport(apiBase: string, pageUrl: string): boolean {
  try {
    const page = new URL(pageUrl);
    const api = new URL(apiBase, page);
    const loopback = (url: URL) => ['localhost', '127.0.0.1', '[::1]'].includes(url.hostname.toLowerCase());
    return !api.username && !api.password && (page.protocol === 'https:' || (page.protocol === 'http:' && loopback(page))) && (api.protocol === 'https:' || (api.protocol === 'http:' && loopback(api) && loopback(page)));
  } catch { return false; }
}
