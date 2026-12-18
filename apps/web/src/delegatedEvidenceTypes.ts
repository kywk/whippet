// AA-11: formal evidence of a validation run executed by a delegated Agent Bridge (read only).
export type EvidenceStatus = 'accepted' | 'failed' | 'rejected' | 'stale' | 'requires_recheck';
export interface RunEvidenceTest { id: string; status: string; assertions: { id: string; status: string }[] }
export interface RunEvidence {
  runId: string;
  delegated: boolean;
  evidence?: { status: EvidenceStatus; reason: string; reportedStatus: string; revision: number; instanceId: string; invalidated: string; createdAt: string; tests: RunEvidenceTest[] };
  recheck?: { runId: string; status: string };
  artifacts: { id: string; kind: string; bytes: number; state: string }[];
  evidenceAllowsPublish: boolean;
  blockedReason: string;
}
export interface DelegatedEvidenceApi { getRunEvidence?: (runId: string, signal?: AbortSignal) => Promise<RunEvidence> }
