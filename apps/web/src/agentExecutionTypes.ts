import { t } from './i18n';

// 執行環境與站台探測（AA-08）。依 contracts/agent-access-v1.md §1 執行政策與 §2 執行資格。
export const EXEC_STAGES = ['explore', 'login_check', 'script_trial', 'module_trial', 'usecase_integration', 'repair', 'validate', 'release_run'] as const;
export type ExecStage = typeof EXEC_STAGES[number];
export const EXEC_STAGE_LABELS: Record<ExecStage, string> = {
  get explore() { return t('agents.siteExploration'); }, get login_check() { return t('agents.accountSignInVerification'); }, get script_trial() { return t('agents.scriptAuthoringAndTrialRuns'); }, get module_trial() { return t('agents.moduleTrialRun'); },
  get usecase_integration() { return t('agents.useCaseIntegration'); }, get repair() { return t('agents.diagnosisAndRepair'); }, get validate() { return t('agents.publishedVersionValidation'); }, get release_run() { return t('agents.publishedVersionRun'); },
};
export type ExecCredentialMode = 'managed' | 'agent_tool' | 'agent_direct';
export interface ExecDirectory { mode: 'existing' | 'isolated'; rootId?: string; relativePath?: string; access: 'read' | 'read_write' }
export interface ExecSiteCheck { origin: string; path?: string; marker?: string }
export interface ExecAccount { accountId: string; origin: string; credentialMode: ExecCredentialMode; disclosure?: { approvedBy: string; environmentHash: string; approvedAt: string } }
export interface ExecPolicy {
  revision: number; scopeRevision: number; accountRevision: number; directory: ExecDirectory; origins: string[]; siteChecks: ExecSiteCheck[];
  stages: ExecStage[]; accounts: ExecAccount[]; requireManagedRecheck: boolean; environmentHash?: string; updatedAt?: string;
}
export interface ExecEligibility {
  stage: ExecStage; eligible: boolean; reasons: string[]; requireManagedRecheck: boolean;
  managedAlternative: { available: boolean; requiresExplicitChoice: boolean; note: string };
}
export interface ExecProbeItem { check: string; target?: string; status: 'ok' | 'failed'; reason?: string }
export type ExecProbeStatus = 'pending' | 'passed' | 'failed' | 'expired';
export interface ExecProbe {
  probeId: string; status: ExecProbeStatus; expiresAt: string; createdAt?: string; completedAt?: string; scopeRevision: number; environmentHash?: string;
  items: ExecProbeItem[]; browser?: string;
}
export interface ExecutionView { configured: boolean; policy: ExecPolicy; eligibility: ExecEligibility[]; latestProbe?: ExecProbe }
export interface ExecutionInput {
  expectedRevision: number; directory: ExecDirectory; origins: string[]; siteChecks: ExecSiteCheck[]; stages: ExecStage[];
  accounts: ExecAccount[]; requireManagedRecheck: boolean; confirmDirectDisclosure: boolean;
}
// 帳號登入模式與交付稽核（AA-09）。不含任何機密值。
export interface AgentLoginSite { accountId: string; name: string; role: string; purpose: string; targetOrigin: string; loginOrigin: string; verified: boolean }
export interface CredentialAuditRow {
  id: string; attemptId?: string; accountId?: string; origin?: string; mode?: string; recipient?: string; stage?: string;
  outcome: 'issued' | 'delivered' | 'denied'; reason?: string; approvedBy?: string; createdAt: string;
}
export interface CredentialsView { sites: AgentLoginSite[]; audit: CredentialAuditRow[] }
export interface AgentExecutionApi {
  getCredentials(workspaceId: string, instanceId: string, signal?: AbortSignal): Promise<CredentialsView>;
  getExecution(workspaceId: string, instanceId: string, signal?: AbortSignal): Promise<ExecutionView>;
  putExecution(workspaceId: string, instanceId: string, input: ExecutionInput, signal?: AbortSignal): Promise<ExecPolicy>;
  startProbe(workspaceId: string, instanceId: string, signal?: AbortSignal): Promise<{ probeId: string; expiresAt: string }>;
  getProbe(workspaceId: string, instanceId: string, probeId: string, signal?: AbortSignal): Promise<ExecProbe>;
}
