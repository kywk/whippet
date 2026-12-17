/** Lease triple of the attempt a login belongs to (B/claim). */
export interface LoginLease { attemptId: string; leaseId: string; generation: number }
export type Recipient = 'login_tool' | 'agent_private_channel';
export type LoginCode =
  | 'isolation_unavailable' | 'credential_denied' | 'lease_stale' | 'bridge_unavailable' | 'invalid_response' | 'invalid_input'
  | 'login_failed' | 'login_rejected' | 'origin_blocked' | 'success_not_seen' | 'browser_unavailable' | 'channel_unavailable' | 'channel_closed';

/** Only fixed codes (plus the server's non-secret denial reason) ever leave this module. */
export class LoginError extends Error {
  constructor(readonly code: LoginCode, readonly reason?: string) { super(reason ? `${code}:${reason}` : code); }
}

/** Selector description of the login form; non-secret, from the verified workspace login. */
export interface LoginForm { usernameSelector: string; passwordSelector: string; submitSelector: string; loginRejectedSelector?: string | null; mfaSelector?: string | null }
export interface LoginSuccess { url: string; visibleSelector: string }

/** Response of B/attempts/{id}/credentials. The only structure that carries secret fields. */
export interface Delivery {
  grantId: string; accountId: string; origin: string; loginOrigin: string; mode: 'agent_tool' | 'agent_direct'; recipient: Recipient;
  entryUrl: string; form: LoginForm; success: LoginSuccess;
  credential: { username: string; password: string };
}

/** What the model may see: a result, never a field. */
export interface LoginResult { ok: boolean; accountId: string; origin: string; reason?: string }
