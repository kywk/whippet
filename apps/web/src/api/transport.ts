import { i18n, t, type Params } from '../i18n';
import { ApiError } from './errors';

/** Server 錯誤的介面文字。`reason` 比 `code` 明確，優先使用；沒有譯文時顯示原文。 */
function serverText(details: Record<string, unknown>, message: string): string {
  const params = details.params && typeof details.params === 'object' ? details.params as Params : undefined;
  return i18n.server(typeof details.reason === 'string' ? details.reason : typeof details.code === 'string' ? details.code : null, params, message);
}

const aiErrors: Record<string, string> = {
  get invalid_request() { return t('api.checkTheInputFields'); }, get protected_transport_required() { return t('api.theServerHasNotConfirmedThat'); },
  get unauthorized() { return t('api.yourSignInHasExpiredSign'); }, get forbidden() { return t('api.yourAccountCannotDoThis'); }, get not_found() { return t('api.resourceNotFound'); },
  get stale_revision() { return t('api.theDataVersionChangedReviewThe'); }, get conflict() { return t('api.thisActionIsNotAvailableIn'); },
  get workspace_archiving() { return t('api.theWorkspaceIsBeingArchived'); }, get workspace_archived() { return t('api.workspaceArchived'); },
  get action_unavailable() { return t('api.thisActionIsNotAvailableFor'); }, get resource_busy() { return t('api.someWorkOrResourcesAreStill'); },
  get agent_not_ready() { return t('api.theAgentIsNotReady'); }, get credential_unavailable() { return t('api.theCredentialExpiredWasRevokedOr'); },
  get idempotency_conflict() { return t('api.thisRequestIdWasAlreadyUsed'); }, get unsupported_combination() { return t('api.thisCombinationOfRunSettingsIs'); },
  get disabled() { return t('api.thisFeatureIsNotEnabledOn'); }, get secrets_unavailable() { return t('api.theServersSecretStorageServiceIs'); }, get rate_limited() { return t('api.tooManyRequestsTryAgainShortly'); },
  get HTTP_401() { return t('api.yourSignInHasExpiredSign'); }, get HTTP_403() { return t('api.yourAccountCannotDoThis'); }, get HTTP_404() { return t('api.theAiManagementInterfaceOrResource'); },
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
      if (adminToken && !isProtectedCredentialTransport(base, window.location.href)) throw new ApiError(t('api.theAdminKeyCanOnlyBe'), 'INSECURE_TRANSPORT');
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
          throw new ApiError(aiErrors[code] ?? t('api.theAiManagementRequestFailedCheck'), code, response.status);
        }
        if (sensitive) {
          if (details.code === 'protected_transport_required') throw new ApiError(t('api.theServerHasNotConfirmedThat2'), 'PROTECTED_TRANSPORT_REQUIRED', response.status);
          throw new ApiError(response.status === 409 ? t('api.theSignInDetailsVersionChanged') : response.status === 503 ? t('api.theSecretStorageServiceIsUnavailable') : t('api.theSignInDetailsActionFailed'), 'CREDENTIALS_ERROR', response.status);
        }
        const failure = new ApiError(
          typeof details.message === 'string' ? serverText(details, details.message) : t('api.theApiRequestFailedHttp', { status: response.status }),
          typeof details.code === 'string' ? details.code : `HTTP_${response.status}`,
          response.status,
        );
        const retry = response.headers.get('Retry-After');
        if (retry) failure.retryAfter = Math.max(0, /^\d+$/.test(retry) ? Number(retry) * 1000 : Date.parse(retry) - Date.now()) || 0;
        throw failure;
      }
      if (expectedStatus !== undefined && !(Array.isArray(expectedStatus) ? expectedStatus : [expectedStatus]).includes(response.status)) throw new ApiError(t('api.theApiDidNotAcceptThe'), 'INVALID_RESPONSE', response.status);
      if (data === null && response.status !== 204) throw new ApiError(t('api.theApiDidNotReturnJson'), 'INVALID_RESPONSE');
      reportStatus?.(response.status);
      return data;
    } catch (error) {
      if (signal?.aborted) throw new DOMException(t('api.requestCanceled'), 'AbortError');
      if (error instanceof ApiError) throw error;
      if (timedOut) throw new ApiError(t('api.theApiTimedOutCheckThe'), 'REQUEST_TIMEOUT');
      throw new ApiError(t('api.couldNotConnectToTheApi'));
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
