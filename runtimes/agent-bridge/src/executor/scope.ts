import { object } from '../safety.js';
import type { Claim } from '../bridge-api.js';
import { ExecutorError, isTrialStage, type BaselineAssertion, type ExecutionScope } from './types.js';

const origin = (o: unknown) => { try { const u = new URL(String(o)); return (u.protocol === 'https:' || u.protocol === 'http:') && u.origin === o ? u.origin : undefined; } catch { return undefined; } };

/**
 * Builds the attempt's scope from what the server froze in the claim (lease + task.executionScope).
 * Nothing is taken from the host or plan. Any mismatch refuses the attempt before a browser starts.
 */
export function scopeFromClaim(claim: Claim, currentEnvironmentHash: string, now = Date.now()): ExecutionScope {
  if (!isTrialStage(claim.stage)) throw new ExecutorError('stage_not_trial');
  const lease = object(claim.raw.lease), task = object(claim.raw.task);
  if (lease.execution !== 'delegated' || !task.executionScope || typeof task.executionScope !== 'object') throw new ExecutorError('scope_missing');
  const s = task.executionScope as Record<string, any>;
  const origins = Array.isArray(s.origins) ? s.origins.map(origin) : [];
  const d = s.directory;
  if (s.stage !== claim.stage || !origins.length || origins.some(o => !o) || !d || !['existing', 'isolated'].includes(d.mode) || !['read', 'read_write'].includes(d.access)) throw new ExecutorError('scope_mismatch');
  if (!Number.isSafeInteger(s.scopeRevision) || s.scopeRevision !== lease.scopeRevision || s.policyRevision !== lease.policyRevision) throw new ExecutorError('scope_mismatch');
  if (typeof lease.environmentHash !== 'string' || lease.environmentHash !== currentEnvironmentHash) throw new ExecutorError('environment_drift');
  const deadlineAt = Date.parse(claim.deadlineAt);
  if (!Number.isFinite(deadlineAt) || deadlineAt <= now) throw new ExecutorError('deadline_exceeded');
  let baseline: BaselineAssertion[] | undefined;
  if (Array.isArray(s.baseline)) {
    baseline = s.baseline.map((b: any) => ({ id: String(b?.id), fingerprint: String(b?.fingerprint) }));
  }
  return { stage: claim.stage, origins: origins as string[], directory: { mode: d.mode, rootId: d.rootId, relativePath: d.relativePath, access: d.access },
    scopeRevision: s.scopeRevision, policyRevision: s.policyRevision, environmentHash: lease.environmentHash, deadlineAt, maxDurationMs: claim.limits.maxDurationMs,
    ...(baseline ? { baseline } : {}), ...(typeof s.baselineDigest === 'string' ? { baselineDigest: s.baselineDigest } : {}) };
}
