import { join } from 'node:path';
import { loadChromium } from '../probe/chromium.js';
import { CredentialClient } from './client.js';
import { DirectChannel } from './direct.js';
import { LoginTool } from './tool.js';

export * from './types.js';
export { CredentialClient } from './client.js';
export { DirectChannel } from './direct.js';
export { LoginTool } from './tool.js';

export interface LoginComponentOptions {
  baseURL: string;
  credential: () => string | undefined;
  workerDir: string;
  stateDir: string;
  /** See LoginToolOptions.hostIsolated. */
  hostIsolated: boolean;
  fetcher?: typeof fetch;
}

/** The registered login components of this Bridge. No other code path calls B/.../credentials. */
export function createLoginComponents(o: LoginComponentOptions) {
  const client = new CredentialClient({ baseURL: o.baseURL, credential: o.credential, fetcher: o.fetcher });
  const tool = new LoginTool({ client, launcher: loadChromium(o.workerDir)?.launcher, hostIsolated: o.hostIsolated });
  const direct = new DirectChannel({ client, dir: join(o.stateDir, 'login-channels') });
  return {
    tool, direct,
    /** Call when an attempt's lease ends, is cancelled or revoked. */
    async closeAttempt(attemptId: string) { direct.closeAttempt(attemptId); await tool.closeAttempt(attemptId); },
    async closeAll() { direct.closeAll(); await tool.closeAll(); },
  };
}
