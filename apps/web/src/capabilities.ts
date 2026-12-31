import { t } from './i18n';
import type { ScriptOrigin, WorkspaceCapabilities, WorkspaceCapability } from './types';

export function scriptOriginLabel(origin: ScriptOrigin): string {
  return origin === 'manual' ? t('common.editScriptManually') : t('common.aiEditing');
}

export function executionCapabilityForScript(capabilities: WorkspaceCapabilities | undefined, origin: ScriptOrigin | undefined): WorkspaceCapability | undefined {
  if (origin === 'manual') return capabilities?.manualExecution;
  if (origin === 'ai') return capabilities?.aiExecution;
  return undefined;
}

export function capabilityReason(capability: WorkspaceCapability | undefined): string {
  if (!capability) return t('common.theApiHasNotProvidedA');
  if (capability.available) return t('common.theServerStillChecksEachTasks');
  const reasons: Record<string, string> = {
    security_unavailable: t('common.theRequiredRunOrToolCapability'),
    scope_confirmation_required: t('common.confirmTheWorkspacesSiteScopeFirst'),
    protected_transport_required: t('common.aSecureConnectionIsRequired'),
    secrets_unavailable: t('common.theSecretServiceIsNotReady'),
    credentials_required: t('common.setUpUsableRoleSignIn'),
  };
  return capability.reason ? reasons[capability.reason] ?? capability.reason : t('common.theServerHasNotGivenA');
}
