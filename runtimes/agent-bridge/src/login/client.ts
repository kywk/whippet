import { bridgeBase } from '../bridge-api.js';
import { boundedJSON, object, uuid } from '../safety.js';
import { LoginError, type Delivery, type LoginForm, type LoginLease, type LoginSuccess, type Recipient } from './types.js';

export interface CredentialClientOptions {
  baseURL: string;
  /** Read at call time so a rotated Bearer is honoured; never logged. */
  credential: () => string | undefined;
  fetcher?: typeof fetch;
  timeoutMs?: number;
}

const enc = encodeURIComponent;
const str = (v: unknown, max = 4096): string => { if (typeof v !== 'string' || !v || v.length > max) throw new LoginError('invalid_response'); return v; };

function form(v: any): LoginForm {
  const o = object(v);
  const opt = (x: unknown) => (typeof x === 'string' && x ? x : null);
  return { usernameSelector: str(o.usernameSelector, 512), passwordSelector: str(o.passwordSelector, 512), submitSelector: str(o.submitSelector, 512),
    loginRejectedSelector: opt(o.loginRejectedSelector), mfaSelector: opt(o.mfaSelector) };
}
function success(v: any): LoginSuccess { const o = object(v); return { url: str(o.url, 2048), visibleSelector: str(o.visibleSelector, 512) }; }

/**
 * Outbound-only client for the two credential routes. Secrets only appear in
 * the parsed Delivery; request bodies, URLs and every error carry ids and fixed
 * codes alone. Each call is sent once and never retried here.
 */
export class CredentialClient {
  private readonly base: string;
  private readonly fetcher: typeof fetch;
  private readonly timeoutMs: number;
  constructor(private readonly options: CredentialClientOptions) {
    this.base = bridgeBase(options.baseURL);
    this.fetcher = options.fetcher ?? fetch;
    this.timeoutMs = options.timeoutMs ?? 30000;
  }

  private async post(path: string, body: unknown, signal?: AbortSignal): Promise<Record<string, any>> {
    const credential = this.options.credential();
    if (!credential) throw new LoginError('bridge_unavailable');
    const s = signal ? AbortSignal.any([signal, AbortSignal.timeout(this.timeoutMs)]) : AbortSignal.timeout(this.timeoutMs);
    let response: Response;
    try {
      response = await this.fetcher(this.base + path, { method: 'POST', redirect: 'error', signal: s, cache: 'no-store',
        headers: { 'Content-Type': 'application/json', Accept: 'application/json', Authorization: `Bearer ${credential}` }, body: JSON.stringify(body) });
    } catch { throw new LoginError('bridge_unavailable'); }
    if (!response.ok) {
      let code = '', reason = '';
      try { const e = (await boundedJSON(response, 64 * 1024))?.error; code = typeof e?.code === 'string' ? e.code : ''; reason = typeof e?.message === 'string' ? e.message : ''; } catch { /* untrusted */ }
      if (code === 'credential_denied') throw new LoginError('credential_denied', /^[a-z_]{1,48}$/.test(reason) ? reason : undefined);
      if (code === 'lease_stale' || code === 'grant_revoked' || response.status === 409) throw new LoginError('lease_stale', code === 'grant_revoked' ? 'grant_revoked' : undefined);
      throw new LoginError(response.status >= 500 ? 'bridge_unavailable' : 'credential_denied');
    }
    if (!response.headers.get('content-type')?.startsWith('application/json')) { await response.body?.cancel().catch(() => undefined); throw new LoginError('invalid_response'); }
    try { return object(await boundedJSON(response)); } catch { throw new LoginError('invalid_response'); }
  }

  private target(lease: LoginLease, accountId: string, origin: string, recipient: Recipient) {
    if (!uuid(lease.attemptId) || !uuid(lease.leaseId) || !Number.isSafeInteger(lease.generation) || lease.generation < 1 || !uuid(accountId) || !origin) throw new LoginError('invalid_input');
    return { leaseId: lease.leaseId, generation: lease.generation, accountId, origin, recipient };
  }

  /** Step 1: ask for a one-time permit. Nothing secret is returned. */
  async grant(lease: LoginLease, accountId: string, origin: string, recipient: Recipient, signal?: AbortSignal): Promise<{ grantId: string; expiresAt: string }> {
    const r = await this.post(`/attempts/${enc(lease.attemptId)}/credentials/grant`, this.target(lease, accountId, origin, recipient), signal);
    if (!uuid(r.grantId)) throw new LoginError('invalid_response');
    return { grantId: r.grantId, expiresAt: str(r.expiresAt, 64) };
  }

  /** Step 2: redeem the permit for exactly the login fields. */
  async redeem(lease: LoginLease, accountId: string, origin: string, recipient: Recipient, grantId: string, signal?: AbortSignal): Promise<Delivery> {
    const r = await this.post(`/attempts/${enc(lease.attemptId)}/credentials`, { ...this.target(lease, accountId, origin, recipient), grantId }, signal);
    const c = object(r.credential);
    const d: Delivery = { grantId: str(r.grantId, 64), accountId: str(r.accountId, 64), origin: str(r.origin, 256), loginOrigin: str(r.loginOrigin, 256),
      mode: r.mode === 'agent_tool' || r.mode === 'agent_direct' ? r.mode : (() => { throw new LoginError('invalid_response'); })(),
      recipient: r.recipient === 'login_tool' || r.recipient === 'agent_private_channel' ? r.recipient : (() => { throw new LoginError('invalid_response'); })(),
      entryUrl: str(r.entryUrl, 2048), form: form(r.form), success: success(r.success), credential: { username: str(c.username), password: str(c.password) } };
    if (d.accountId !== accountId || d.origin !== origin || d.recipient !== recipient) throw new LoginError('invalid_response');
    return d;
  }
}
