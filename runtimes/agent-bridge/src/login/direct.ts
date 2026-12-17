import { chmodSync, closeSync, existsSync, fstatSync, mkdirSync, mkdtempSync, openSync, readFileSync, rmSync, statSync, unlinkSync, writeSync } from 'node:fs';
import { join } from 'node:path';
import { randomUUID } from 'node:crypto';
import { CredentialClient } from './client.js';
import { LoginError, type LoginLease } from './types.js';

export interface DirectOptions {
  client: CredentialClient;
  /** Private directory (0700, owner only) under the Bridge's state area. */
  dir: string;
  /** How long an unconsumed channel lives. Default 120s. */
  ttlMs?: number;
}

export interface DirectChannelInfo { channelId: string; path: string; expiresAt: string }
/** What the designated Agent reads from its private channel. The path, never this payload, is handed on. */
export interface DirectPayload { accountId: string; origin: string; loginOrigin: string; entryUrl: string; username: string; password: string }

interface Open { attemptId: string; folder: string; file: string; timer: NodeJS.Timeout }

/**
 * agent_direct delivery: the secret goes to a 0600 file in a fresh 0700 folder
 * that only the designated Agent reads. Never argv, env, URL, task content or
 * Manifest. The channel is wiped after one read, at expiry, and when the lease
 * ends; "user consent" is not a substitute for scanning the Agent's outputs.
 */
export class DirectChannel {
  private readonly open = new Map<string, Open>();
  constructor(private readonly o: DirectOptions) {}

  private root(): string {
    mkdirSync(this.o.dir, { recursive: true, mode: 0o700 });
    const st = statSync(this.o.dir);
    if (!st.isDirectory() || (st.mode & 0o077) !== 0 || (typeof process.getuid === 'function' && st.uid !== process.getuid())) throw new LoginError('channel_unavailable');
    return this.o.dir;
  }

  async deliver(lease: LoginLease, accountId: string, origin: string, signal?: AbortSignal): Promise<DirectChannelInfo> {
    const root = this.root();
    const grant = await this.o.client.grant(lease, accountId, origin, 'agent_private_channel', signal);
    const d = await this.o.client.redeem(lease, accountId, origin, 'agent_private_channel', grant.grantId, signal);
    const payload: DirectPayload = { accountId: d.accountId, origin: d.origin, loginOrigin: d.loginOrigin, entryUrl: d.entryUrl, username: d.credential.username, password: d.credential.password };
    d.credential.username = ''; d.credential.password = '';
    const folder = mkdtempSync(join(root, 'ch-'));
    chmodSync(folder, 0o700);
    const file = join(folder, 'login.json');
    try {
      const fd = openSync(file, 'wx', 0o600);
      try { writeSync(fd, JSON.stringify(payload)); if ((fstatSync(fd).mode & 0o077) !== 0) throw new LoginError('channel_unavailable'); } finally { closeSync(fd); }
    } catch (e) { rmSync(folder, { recursive: true, force: true }); throw e instanceof LoginError ? e : new LoginError('channel_unavailable'); }
    payload.password = ''; payload.username = '';
    const channelId = randomUUID();
    const ttl = this.o.ttlMs ?? 120000;
    const timer = setTimeout(() => this.wipe(channelId), ttl); timer.unref();
    this.open.set(channelId, { attemptId: lease.attemptId, folder, file, timer });
    return { channelId, path: file, expiresAt: new Date(Date.now() + ttl).toISOString() };
  }

  /** One read, then wipe. A second read, or a read after expiry, fails. */
  consume(channelId: string): DirectPayload {
    const c = this.open.get(channelId);
    if (!c || !existsSync(c.file)) throw new LoginError('channel_closed');
    try { return JSON.parse(readFileSync(c.file, 'utf8')) as DirectPayload; } finally { this.wipe(channelId); }
  }

  private wipe(channelId: string) {
    const c = this.open.get(channelId); this.open.delete(channelId);
    if (!c) return;
    clearTimeout(c.timer);
    try {
      const size = existsSync(c.file) ? statSync(c.file).size : 0;
      if (size) { const fd = openSync(c.file, 'r+'); try { writeSync(fd, Buffer.alloc(size)); } finally { closeSync(fd); } unlinkSync(c.file); }
    } catch { /* removal below */ }
    rmSync(c.folder, { recursive: true, force: true });
  }

  /** Lease ended or revoked: no controllable copy of the attempt's secrets may remain. */
  closeAttempt(attemptId: string): void { for (const [id, c] of [...this.open]) if (c.attemptId === attemptId) this.wipe(id); }
  closeAll(): void { for (const id of [...this.open.keys()]) this.wipe(id); }
  get openCount(): number { return this.open.size; }
}
