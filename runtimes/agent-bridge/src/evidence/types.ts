/** Formal validation evidence (contracts/agent-access-v1.md §3), collected by the Bridge itself, never by the host. */
export interface ExpectedTest { id: string; assertions: string[] }
export interface ValidationTask {
  kind: 'validation'; runId: string; testId: string; revision: number;
  scriptKind: 'plan' | 'playwright'; script: string; files?: { path: string; content: string; origin: 'manual' | 'ai' }[]; bundleHash: string; scriptHash: string;
  expectedTests: ExpectedTest[]; independent: boolean; challenge: string; environmentHash: string; timeoutMs: number;
  executionScope: {
    stage: 'validate' | 'release_run'; origins: string[]; scopeRevision: number; policyRevision: number;
    directory: { mode: 'existing' | 'isolated'; rootId?: string; relativePath?: string; access: 'read' | 'read_write' };
  };
}
export type EvidenceCode = 'task_invalid' | 'script_unsupported' | 'script_integrity' | 'environment_drift' | 'scope_mismatch' | 'directory_invalid' | 'seat_busy' | 'browser_unavailable' | 'expectation_mismatch' | 'deadline_exceeded';
export class EvidenceError extends Error { constructor(readonly code: EvidenceCode) { super(code); } }

export interface EvidenceTest { id: string; status: 'passed' | 'failed' | 'skipped'; assertions: { id: string; status: 'passed' | 'failed' | 'skipped' }[] }
export interface EvidenceArtifact { id: string; kind: 'report'; sha256: string; bytes: number }
export interface EvidenceDocument {
  workspaceId: string; runId: string; instanceId: string; stage: 'validate' | 'release_run'; revision: number;
  bundleHash: string; scriptHash: string; environmentHash: string; scopeRevision: number; policyRevision: number; challenge: string;
  playwright: string; browser: 'chromium'; browserVersion: string; startedAt: string; endedAt: string;
  status: 'passed' | 'failed'; tests: EvidenceTest[]; artifacts: EvidenceArtifact[];
}
/** The attachment the server parses and compares with the summary above. */
export interface ReportDocument { schema: 1; runId: string; challenge: string; bundleHash: string; scriptHash: string; tests: EvidenceTest[] }
