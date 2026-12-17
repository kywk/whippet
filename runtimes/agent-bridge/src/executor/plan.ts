import { assertionFingerprint, baselineSetDigest } from '../../../worker/dist/assertion-fingerprint.js';
import { ExecutorError, type AssertionResult, type BaselineAssertion, type Plan, type Step } from './types.js';

const OPS = ['goto', 'click', 'fill', 'press', 'select', 'wait', 'expectVisible', 'expectText', 'expectUrl'];
const FIELDS: Record<string, string[]> = {
  goto: ['op', 'path', 'origin'], click: ['op', 'selector'], fill: ['op', 'selector', 'value'], press: ['op', 'selector', 'key'], select: ['op', 'selector', 'value'],
  wait: ['op', 'ms'], expectVisible: ['op', 'id', 'selector'], expectText: ['op', 'id', 'selector', 'text'], expectUrl: ['op', 'id', 'path'],
};
export const MAX_STEPS = 100;
const str = (v: unknown, max: number): v is string => typeof v === 'string' && v.length > 0 && v.length <= max && !v.includes('\0');
const goodPath = (p: unknown) => typeof p === 'string' && p.startsWith('/') && !p.startsWith('//') && !/[\\\s]/.test(p) && p.length <= 512;

/** Closed grammar: no evaluate/script/URL steps. Unknown ops or fields reject the whole plan. */
export function parsePlan(raw: unknown): Plan {
  const steps = (raw as any)?.steps;
  if (!raw || typeof raw !== 'object' || Object.keys(raw).some(k => k !== 'steps') || !Array.isArray(steps) || steps.length < 1 || steps.length > MAX_STEPS) throw new ExecutorError('plan_invalid');
  const ids = new Set<string>();
  for (const s of steps as Record<string, any>[]) {
    if (!s || typeof s !== 'object' || !OPS.includes(s.op) || Object.keys(s).some(k => !FIELDS[s.op]!.includes(k))) throw new ExecutorError('plan_invalid');
    const ok = (s.op === 'goto' ? goodPath(s.path) && (s.origin === undefined || str(s.origin, 256)) : s.op === 'wait' ? Number.isSafeInteger(s.ms) && s.ms >= 0 && s.ms <= 5000
      : s.op === 'expectUrl' ? goodPath(s.path) : str(s.selector, 300)) &&
      (s.op === 'fill' || s.op === 'select' ? typeof s.value === 'string' && s.value.length <= 2000 : true) &&
      (s.op === 'press' ? str(s.key, 40) : true) && (s.op === 'expectText' ? str(s.text, 500) : true);
    if (!ok) throw new ExecutorError('plan_invalid');
    if (s.op.startsWith('expect')) { if (!str(s.id, 64) || !/^[A-Za-z0-9._-]+$/.test(s.id) || ids.has(s.id)) throw new ExecutorError('plan_invalid'); ids.add(s.id); }
  }
  return raw as Plan;
}
/** Identity of what an assertion checks. Loosening any part (selector, text, path) changes it. Shared with the Worker. */
export const fingerprint = (s: Step) => assertionFingerprint({ op: s.op, ...(s as Record<string, unknown>) } as any);
export const isAssertion = (s: Step): s is Extract<Step, { id: string }> => s.op.startsWith('expect');
export const baselineDigest = (b: BaselineAssertion[]) => baselineSetDigest(b);

/**
 * Repair must keep every baseline assertion with the identical definition (same id, same fingerprint).
 * A plan that redefines a baseline id differently is refused before any browser action; at the end every
 * baseline assertion must have been executed (removing one is also lowering). Extra assertions are fine.
 */
export function checkRepairPlan(plan: Plan, baseline: BaselineAssertion[] | undefined): void {
  if (!baseline?.length) throw new ExecutorError('baseline_missing');
  const want = new Map(baseline.map(b => [b.id, b.fingerprint]));
  for (const s of plan.steps) if (isAssertion(s) && want.has(s.id) && want.get(s.id) !== fingerprint(s)) throw new ExecutorError('assertion_lowered');
}
export function checkRepairComplete(baseline: BaselineAssertion[] | undefined, seen: AssertionResult[]): void {
  if (!baseline?.length) throw new ExecutorError('baseline_missing');
  const have = new Map(seen.map(a => [a.id, a.fingerprint]));
  for (const b of baseline) if (have.get(b.id) !== b.fingerprint) throw new ExecutorError('assertion_lowered');
}
