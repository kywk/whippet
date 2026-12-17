import type { Claim } from '../bridge-api.js';
import { EvidenceError, type ValidationTask } from './types.js';

const hex = /^[a-f0-9]{64}$/;
const id = /^[A-Za-z0-9._-]{1,64}$/;
const origin = (o: unknown) => { try { const u = new URL(String(o)); return (u.protocol === 'https:' || u.protocol === 'http:') && u.origin === o ? u.origin : undefined; } catch { return undefined; } };

/**
 * Reads the frozen validation job out of the claim. The lease (identity, revisions, environment, challenge)
 * and the task must agree; neither the host nor the plan can supply or change anything the server froze.
 */
export function validationTaskFromClaim(claim: Claim, currentEnvironmentHash: string): ValidationTask {
  const lease = claim.raw.lease ?? {}, task = claim.raw.task ?? {};
  if (!['validate', 'release_run'].includes(claim.stage) || lease.execution !== 'delegated' || task.kind !== 'validation') throw new EvidenceError('task_invalid');
  const s = task.executionScope;
  const origins: string[] = Array.isArray(s?.origins) ? s.origins.map(origin) : [];
  if (!s || s.stage !== claim.stage || !origins.length || origins.some(o => !o) || !['existing', 'isolated'].includes(s.directory?.mode) || !['read', 'read_write'].includes(s.directory?.access)) throw new EvidenceError('scope_mismatch');
  if (s.scopeRevision !== lease.scopeRevision || s.policyRevision !== lease.policyRevision) throw new EvidenceError('scope_mismatch');
  if (typeof lease.environmentHash !== 'string' || lease.environmentHash !== currentEnvironmentHash || task.environmentHash !== lease.environmentHash) throw new EvidenceError('environment_drift');
  if (typeof task.challenge !== 'string' || task.challenge !== lease.challenge || !task.challenge) throw new EvidenceError('task_invalid');
  if (task.runId !== claim.runId || !Number.isSafeInteger(task.revision) || task.revision < 1 || typeof task.sealedScript !== 'string' || !hex.test(task.bundleHash) || !hex.test(task.scriptHash)) throw new EvidenceError('task_invalid');
  if (!Array.isArray(task.expectedTests) || task.expectedTests.some((t: any) => !id.test(t?.id) || !Array.isArray(t.assertions) || t.assertions.some((a: unknown) => typeof a !== 'string' || !id.test(a)))) throw new EvidenceError('task_invalid');
  const files = task.files === null || task.files === undefined ? undefined : task.files;
  if (files !== undefined && (!Array.isArray(files) || files.some((f: any) => typeof f?.path !== 'string' || typeof f?.content !== 'string' || !['manual', 'ai'].includes(f?.origin)))) throw new EvidenceError('task_invalid');
  if (files !== undefined && task.scriptKind !== 'playwright') throw new EvidenceError('script_unsupported'); // a plan has no companion files
  return {
    kind: 'validation', runId: task.runId, testId: String(task.testId), revision: task.revision,
    scriptKind: task.scriptKind === 'plan' ? 'plan' : 'playwright', script: task.sealedScript, ...(files ? { files } : {}), bundleHash: task.bundleHash, scriptHash: task.scriptHash,
    expectedTests: task.expectedTests, independent: task.independent === true, challenge: task.challenge, environmentHash: lease.environmentHash,
    timeoutMs: Number.isSafeInteger(task.timeoutMs) ? task.timeoutMs : 60_000,
    executionScope: { stage: claim.stage as 'validate' | 'release_run', origins, scopeRevision: s.scopeRevision, policyRevision: s.policyRevision, directory: { mode: s.directory.mode, rootId: s.directory.rootId, relativePath: s.directory.relativePath, access: s.directory.access } },
  };
}
