import type { Claim } from './bridge-api.js';
import type { RemoteRef } from './journal.js';
import type { HostKind, MainSkill } from './skills.js';

export interface HostWork { claim: Claim; skill: MainSkill; auxiliary: string[]; signal: AbortSignal }
/** Everything a host may do to Whippet goes through this gated context; hosts never see the Bridge credential. */
export interface HostContext {
  /** Allow-listed, budget-counted, one callId each, never retried. */
  callTool(name: string, args: Record<string, unknown>): Promise<unknown>;
  /** Persist the remote task reference BEFORE continuing, so a restart can cancel/reconcile it. */
  remote(ref: RemoteRef): void;
  uploadArtifact(artifactId: string, bytes: Buffer, mimeType: string): Promise<void>;
  progress(step: string): void;
  /** Present only on delegated trial stages (src/executor): runs a whole plan locally in one call. */
  browser?: { run(plan: unknown): Promise<unknown>; runScript?(script: unknown): Promise<unknown> };
  /** Throws sensitive_data when a value contains a Bridge/host secret. */
  guard(value: unknown): void;
}
export interface HostOutcome { kind: 'candidate' | 'evidence'; payload: Record<string, unknown> }
export interface HostAdapter {
  readonly kind: Exclude<HostKind, 'mcp'>;
  readonly id: string;
  run(work: HostWork, ctx: HostContext): Promise<HostOutcome>;
  /** Best-effort stop of a (possibly previous-process) remote task. Never throws on "already gone". */
  cancel(remote?: RemoteRef): Promise<void>;
}
