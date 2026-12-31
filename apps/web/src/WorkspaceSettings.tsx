import { t } from './i18n';
import { formatNumber } from './time';
import { capabilityReason } from './capabilities';
import type { WorkspaceCapability, WorkspaceConfig, WorkspaceDetail, WorkspaceSiteReadiness, WorkspaceTarget, WorkspaceTestScope } from './types';

const scopeLabels: Record<WorkspaceTestScope, string> = {
  get unknown() { return t('settings.needsClarification'); }, get guest() { return t('settings.guestOnly'); }, get authenticated() { return t('settings.signedInOnly'); }, get both() { return t('settings.guestAndSignedIn'); },
};
const interviewScopes = ['guest', 'authenticated', 'both'] as const;

type TargetProgress = WorkspaceTarget & { ready: boolean };

export function workspaceTargetProgress(targets: WorkspaceTarget[], siteReadiness: WorkspaceSiteReadiness[]): TargetProgress[] {
  const byOrigin = new Map(siteReadiness.map((site) => [site.targetOrigin, site]));
  return targets.map((target) => {
    const site = byOrigin.get(target.origin);
    const ready = target.testScope !== 'unknown' && site?.testScope === target.testScope && site.ready && site.reason === null
      && (target.testScope === 'guest' || site.accounts.some((account) => account.state === 'verified'));
    return { ...target, ready };
  });
}

function targetProgressMessage({ testScope, ready }: TargetProgress) {
  if (testScope === 'unknown') return t('settings.chooseTheFlowsToTestFor');
  if (testScope === 'guest') return ready ? t('settings.thisSiteIsReady') : t('settings.reloadTheSetupConversationToGet2');
  return ready ? t('settings.signInVerificationPassedForThis') : t('settings.atLeastOneAccountMustPass');
}

export function CapabilityStatus({ label, capability }: { label: string; capability: WorkspaceCapability | undefined }) {
  return <p className="capability-state"><strong>{t('settings.labelValueFormat', { label, value: capability ? capability.available ? t('common.available') : t('settings.notReady') : t('common.unknown') })}</strong><span className="inline-hint">{capabilityReason(capability)}</span></p>;
}

export function WorkspaceAvailability({ workspace, heading: Heading = 'h3' }: { workspace: WorkspaceDetail; heading?: 'h2' | 'h3' }) {
  return <section className="workspace-capability" aria-label={t('settings.workspaceCapabilityStatus')}>
    <Heading>{t('settings.workspaceCapabilities')}</Heading>
    <CapabilityStatus label={t('settings.aiExploration')} capability={workspace.capabilities?.aiExploration} />
    <CapabilityStatus label={t('settings.aiScriptRuns')} capability={workspace.capabilities?.aiExecution} />
    <CapabilityStatus label={t('settings.manualScriptRuns')} capability={workspace.capabilities?.manualExecution} />
    <CapabilityStatus label={t('settings.roleSignIn')} capability={workspace.capabilities?.credentialLogin} />
    <p className="inline-hint">{t('settings.theServerReportsTheseCapabilitiesEach')}</p>
    {workspace.scopeStatus === 'revoking' ? <p className="blocked-hint">{t('settings.permissionIsBeingWithdrawnExistingTasks')}</p> : null}
  </section>;
}

export function WorkspaceConfigView({ config, targets, interview }: {
  config: WorkspaceConfig; targets: TargetProgress[];
  interview?: { disabled: boolean; onChoose: (origin: string, answer: string) => void };
}) {
  return <div className="workspace-config-view">
    <dl className="ds-facts workspace-snapshot-meta"><dt>{t('common.name')}</dt><dd>{config.name}</dd><dt>{t('settings.testGoals')}</dt><dd>{config.purpose || t('settings.notProvidedYet')}</dd><dt>{t('settings.nonConfidentialBackground')}</dt><dd>{config.backgroundSummary || t('settings.notProvidedYet')}</dd></dl>
    <h4>{t('settings.targetSites')}</h4>
    {targets.length ? <ul className="workspace-snapshot-sites">{targets.map((site) => <li key={site.origin}>
      <strong>{site.name}</strong><p>{site.origin}</p><p>{t('settings.purpose', { value: site.purpose || t('settings.notProvidedYet') })}</p>
      <p>{t('settings.testScope')}<strong>{scopeLabels[site.testScope]}</strong></p>
      <p className={site.ready ? 'inline-hint' : 'blocked-hint'}>{targetProgressMessage(site)}</p>
      {interview && site.testScope === 'unknown' ? <div className="action-row" role="group" aria-label={t('settings.interviewAnswerFor', { name: site.name })}>
        {interviewScopes.map((scope) => <button key={scope} type="button" className="button secondary compact" disabled={interview.disabled}
          onClick={() => interview.onChoose(site.origin, scopeLabels[scope])}>{scopeLabels[scope]}</button>)}
      </div> : null}
    </li>)}</ul> : <p className="muted">{t('settings.noTargetSitesYet')}</p>}
    <h4>{t('settings.requiredServices')}</h4>{config.dependencies.length ? <ul className="workspace-snapshot-sites">{config.dependencies.map((site) => <li key={site.origin}><strong>{site.name}</strong><p>{site.origin}</p><p>{t('settings.purpose', { value: ({ login: t('settings.signIn'), api: 'API', cdn: 'CDN' })[site.purpose] })}</p></li>)}</ul> : <p className="muted">{t('settings.noRequiredServicesListed')}</p>}
    <h4>{t('settings.excluded')}</h4><p className="summary-content">{config.excludedOrigins.length ? config.excludedOrigins.join('\n') : t('settings.noExcludedOriginsListed')}</p><p className="summary-content">{config.exclusions || t('settings.noOtherExclusionsDescribed')}</p><p className="inline-hint">{t('settings.writtenExclusionsGiveBackgroundOnlyNatural')}</p>
    <h4>{t('settings.signInRoles')}</h4>{config.loginRoles.length ? <ul className="workspace-snapshot-sites">{config.loginRoles.map((role, index) => <li key={role.roleId ?? index}><strong>{role.name}</strong><p>{t('settings.formSignIn', { loginOrigin: role.loginOrigin })}</p><p className="inline-hint">{t('settings.role2', { value: role.roleId ?? t('settings.waitingForTheServerToAssign') })}</p></li>)}</ul> : <p className="muted">{t('settings.noSignInRolesListed')}</p>}
    <dl className="ds-facts workspace-snapshot-meta"><dt>{t('settings.defaultUrl')}</dt><dd>{config.defaultTestUrl || t('common.notSet')}</dd><dt>{t('settings.runTimeout')}</dt><dd>{t('settings.ms', { value: formatNumber(config.timeoutMs) })}</dd></dl>
  </div>;
}

export function WorkspaceSettings({ workspace }: { workspace: WorkspaceDetail }) {
  return <section className="workspace-snapshot" aria-labelledby="workspace-snapshot-title">
    <h3 id="workspace-snapshot-title">{t('settings.activeSettingsReadOnly')}</h3>
    <p className="settings-meta">{workspace.name} · revision {workspace.revision} · {({ draft: t('settings.creating2'), active: t('settings.active') })[workspace.lifecycle]}</p>
    {workspace.settings ? <WorkspaceConfigView config={workspace.settings} targets={workspaceTargetProgress(workspace.settings.targets, workspace.siteReadiness)} /> : <p className="inline-hint">{t('settings.noConfirmedSettingsYet')}</p>}
    <p className="settings-impact">{t('settings.changesToTheSiteScopeAnd')}</p>
  </section>;
}
