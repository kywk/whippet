import { t } from './i18n';
import { useEffect, useRef, useState } from 'react';
import { ApiError, errorMessage } from './api';
import { Notice } from './components';
import { WorkspaceLoginVerification } from './WorkspaceLoginVerification';
import { CapabilityStatus, WorkspaceConfigView, workspaceTargetProgress } from './WorkspaceSettings';
import type { WhippetApi, WorkspaceDetail, WorkspaceProposal as Proposal } from './types';

export function WorkspaceProposalCard({ api, workspace, proposal, contextRevision, blocked, onDraftScope, onUpdated, onBusyChange, onRefresh }: {
  api: WhippetApi; workspace: WorkspaceDetail; proposal: Proposal; contextRevision: number; blocked: boolean;
  onDraftScope: (origin: string, answer: string) => void;
  onUpdated: (proposal: Proposal, workspace?: WorkspaceDetail) => void; onBusyChange: (busy: boolean) => void; onRefresh: (proposalId?: string) => Promise<void>;
}) {
  const [confirmed, setConfirmed] = useState(false);
  const [busy, setBusy] = useState<'scope' | 'apply' | 'cancel'>();
  const [verificationBusy, setVerificationBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [note, setNote] = useState<string>();
  const [conflict, setConflict] = useState(false);
  const lock = useRef(false);
  const controller = useRef<AbortController | null>(null);
  const current = proposal.status === 'pending' && proposal.baseRevision === workspace.revision && proposal.contextRevision === contextRevision;
  const targets = workspaceTargetProgress(proposal.content.targets, proposal.siteReadiness);
  const complete = targets.length > 0 && Boolean(proposal.content.purpose.trim() && proposal.content.backgroundSummary.trim());
  const readyToApply = complete && targets.every((target) => target.ready);
  const mutating = Boolean(busy) || verificationBusy;
  const actionsBlocked = blocked || mutating || conflict;
  useEffect(() => { setConfirmed(false); setConflict(false); setError(undefined); }, [proposal, workspace.revision, contextRevision]);
  useEffect(() => { onBusyChange(mutating); return () => onBusyChange(false); }, [mutating, onBusyChange]);
  useEffect(() => () => controller.current?.abort(), []);
  async function act(kind: 'scope' | 'apply' | 'cancel') {
    if (lock.current || actionsBlocked || !current || (kind !== 'cancel' && !confirmed) || (kind === 'apply' && !readyToApply)) return;
    if (kind === 'cancel' && !window.confirm(t('settings.cancelThisSetupProposalItsTemporary'))) return;
    lock.current = true; setBusy(kind); setError(undefined); setNote(undefined);
    const request = new AbortController(); controller.current = request;
    try {
      if (kind === 'apply') {
        const result = await api.confirmWorkspaceProposal(workspace.id, proposal.id, proposal.baseRevision, request.signal);
        if (request.signal.aborted) return;
        onUpdated(result.proposal, result.workspace);
        setNote(t('settings.proposalAppliedAsSettingsRevisionExisting', { revision: result.workspace.revision }));
      } else {
        const next = kind === 'scope' ? await api.confirmWorkspaceScope(workspace.id, proposal.id, proposal.baseRevision, request.signal) : await api.cancelWorkspaceProposal(workspace.id, proposal.id, proposal.baseRevision, request.signal);
        if (request.signal.aborted) return;
        onUpdated(next); setNote(kind === 'scope' ? t('settings.theServerSavedTheScopeConfirmation') : t('settings.proposalCanceledTheActiveSettingsWere'));
      }
      setConfirmed(false);
      try { await onRefresh(); } catch { setError(t('settings.theActionWentThroughButThe2')); setConflict(true); }
    } catch (cause) {
      if (request.signal.aborted) return;
      setConfirmed(false);
      if (kind === 'apply' && cause instanceof ApiError && cause.status === 409 && cause.code === 'workspace_setup_incomplete') {
        try {
          await onRefresh(proposal.id);
          if (!request.signal.aborted) setNote(t('settings.theServerRefusedToApplyThe'));
        } catch {
          if (!request.signal.aborted) {
            setConflict(true);
            setError(t('settings.theServerRefusedToApplyThe2'));
          }
        }
        return;
      }
      if (cause instanceof ApiError && cause.status === 409) setConflict(true);
      setError(t('settings.reloadTheSetupConversationToCheck', { errorMessage: errorMessage(cause) }));
    } finally { lock.current = false; if (!request.signal.aborted) setBusy(undefined); }
  }
  return <section className="workspace-proposal" aria-labelledby="workspace-proposal-title" data-proposal-id={proposal.id}>
    <div className="section-heading"><h3 id="workspace-proposal-title">{t('settings.setupProposalForReview')}</h3><span className="ds-status">{({ pending: t('common.toBeConfirmed'), applied: t('settings.applied'), cancelled: t('common.canceled'), stale: t('settings.outOfDate'), superseded: t('settings.replaced') })[proposal.status]}</span></div>
    <p className="inline-hint">{t('settings.basedOnSettingsRevisionConversationVersion', { baseRevision: proposal.baseRevision, contextRevision: proposal.contextRevision })}</p>
    <p className="identifier version-id">{proposal.id}</p>
    <p className="summary-content">{t('settings.scopeConfirmationConfirmingTheScopeDoes', { value: proposal.scopeConfirmed ? t('settings.theServerConfirmedThisProposalsScope') : t('settings.notConfirmed') })}</p>
    <CapabilityStatus label={t('settings.aiExplorationTools')} capability={workspace.capabilities?.aiExploration} />
    <WorkspaceConfigView config={proposal.content} targets={targets} interview={current ? { disabled: actionsBlocked, onChoose: onDraftScope } : undefined} />
    {current ? <WorkspaceLoginVerification api={api} proposal={proposal} blocked={blocked || Boolean(busy) || conflict}
      onBusyChange={setVerificationBusy} onRefresh={onRefresh} /> : null}
    {proposal.invalidationReason ? <p className="blocked-hint">{t('settings.whyTheProposalIsNoLonger', { invalidationReason: proposal.invalidationReason })}</p> : null}
    {!current && proposal.status === 'pending' ? <p className="blocked-hint">{t('settings.theProposalDoesNotMatchThe')}</p> : null}
    {proposal.appliedRevision !== null ? <p className="action-message">{t('settings.appliedToSettingsRevision', { appliedRevision: proposal.appliedRevision })}</p> : null}
    {current ? <>
      <p className="settings-impact">{t('settings.applyingUpdatesTheActiveSettingsAnd')}</p>
      {!complete ? <p className="blocked-hint">{t('settings.toApplyTheProposalNeedsAt')}</p> : null}
      <label className="checkbox-label"><input type="checkbox" checked={confirmed} disabled={actionsBlocked} onChange={(event) => setConfirmed(event.target.checked)} />{t('settings.iReviewedTheTestScopeOf')}</label>
      <div className="action-row">
        <button type="button" className="button secondary" disabled={actionsBlocked || !confirmed || proposal.scopeConfirmed || !targets.length} onClick={() => { void act('scope'); }}>{busy === 'scope' ? t('settings.confirming') : t('settings.confirmProposalScope')}</button>
        <button type="button" className="button primary" disabled={actionsBlocked || !confirmed || !readyToApply} onClick={() => { void act('apply'); }}>{busy === 'apply' ? t('settings.applying') : t('settings.confirmAndApplyProposal')}</button>
        <button type="button" className="button quiet" disabled={actionsBlocked} onClick={() => { void act('cancel'); }}>{t('settings.cancelProposal')}</button>
      </div>
    </> : null}
    {error ? <Notice message={error} /> : null}{note ? <p className="action-message" role="status">{note}</p> : null}
  </section>;
}
