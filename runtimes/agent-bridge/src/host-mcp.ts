import { BridgeError } from './safety.js';
import { mcpURL } from './transport.js';
import { randomUUID } from 'node:crypto';
import { join } from 'node:path';
import { runOnce, type BridgeResult, type Options } from './client.js';

/** Approved at install time. MCP intake keeps the workspace Agent Token path; it never uses the Bridge credential. */
export interface McpIntakeConfig { url: string; tokenFile: string; stateDir: string; skills: readonly string[] }
export type RunOnce = (options: Options) => Promise<BridgeResult>;

/**
 * MCP intake: wraps the existing single-task client (task_claim/heartbeat/tool/submit, model limits, safety checks).
 * Only the skills that client supports are accepted; everything else is refused before any network call.
 */
export class McpIntake {
  readonly kind = 'mcp' as const;
  constructor(private readonly config: McpIntakeConfig, private readonly runner: RunOnce = runOnce) {
    mcpURL(config.url);
    if (!config.skills.length || config.skills.some(s => s !== 'test-author')) throw new BridgeError('unsupported_skill');
  }
  async cycle(base: Pick<Options, 'config' | 'signal' | 'mcpFetch' | 'modelFetch' | 'heartbeatMs' | 'mcpIntervalMs'>): Promise<BridgeResult> {
    // Fresh journal per cycle; an interrupted earlier cycle stays on disk and is reported by the client, never rerun.
    return this.runner({ ...base, url: this.config.url, tokenFile: this.config.tokenFile, stateFile: join(this.config.stateDir, `task-${randomUUID()}.json`) });
  }
}
