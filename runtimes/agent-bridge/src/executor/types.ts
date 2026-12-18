/** Local multi-step browser execution for delegated trial stages (AA-10). */
export const TRIAL_STAGES = ['explore', 'login_check', 'script_trial', 'module_trial', 'usecase_integration', 'repair'] as const;
export type TrialStage = typeof TRIAL_STAGES[number];
export const isTrialStage = (v: unknown): v is TrialStage => (TRIAL_STAGES as readonly string[]).includes(v as string);

export interface BaselineAssertion { id: string; fingerprint: string }
/** Scope the server froze for this attempt (task.executionScope) plus the lease facts it is bound to. */
export interface ExecutionScope {
  stage: TrialStage; origins: string[];
  directory: { mode: 'existing' | 'isolated'; rootId?: string; relativePath?: string; access: 'read' | 'read_write' };
  scopeRevision: number; policyRevision: number; environmentHash: string;
  deadlineAt: number; maxDurationMs: number;
  baseline?: BaselineAssertion[]; baselineDigest?: string;
}

export type Step =
  | { op: 'goto'; path: string; origin?: string }
  | { op: 'click'; selector: string }
  | { op: 'fill'; selector: string; value: string }
  | { op: 'press'; selector: string; key: string }
  | { op: 'select'; selector: string; value: string }
  | { op: 'wait'; ms: number }
  | { op: 'expectVisible'; id: string; selector: string }
  | { op: 'expectText'; id: string; selector: string; text: string }
  | { op: 'expectUrl'; id: string; path: string };
export interface Plan { steps: Step[] }

export interface StepResult { index: number; op: Step['op']; status: 'passed' | 'failed' | 'skipped'; durationMs: number; id?: string; reason?: string }
export interface AssertionResult { id: string; fingerprint: string; status: 'passed' | 'failed' }
export interface BatchReport { batch: number; status: 'passed' | 'failed' | 'aborted'; steps: StepResult[]; reason?: string }

/** What is attached to the submitted candidate. Facts only: no page text, cookies or URLs beyond approved origins. */
export interface TrialReport {
  schema: 1; trial: true; publishable: false; stage: TrialStage;
  environmentHash: string; scopeRevision: number; policyRevision: number;
  status: 'passed' | 'failed' | 'aborted'; reason?: string;
  counters: { localActions: number; planBatches: number; platformBrowserToolCalls: number; blockedRequests: number };
  steps: StepResult[]; assertions: AssertionResult[];
  repair?: { baselineDigest: string; before: number; after: number; lowered: false };
  browser: { name: string; version: string; closed: boolean };
  startedAt: string; endedAt: string;
}
export type ExecutorCode = 'scope_missing' | 'scope_mismatch' | 'environment_drift' | 'directory_invalid' | 'seat_busy' | 'plan_invalid' | 'scope_violation' | 'assertion_lowered' | 'baseline_missing' | 'deadline_exceeded' | 'browser_unavailable' | 'stage_not_trial';
export class ExecutorError extends Error { constructor(readonly code: ExecutorCode) { super(code); } }
