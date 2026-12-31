import { t } from './i18n';
import { useEffect, useRef, useState } from 'react';
import { errorMessage } from './api';
import { PLAN_ACTIVE_POLL_MS, PLAN_IDLE_POLL_MS, validRepairContent } from './plan';
import type { PlanStage, StageRetry, StageRetryInput, WhippetApi } from './types';

const reasons: Record<NonNullable<StageRetry['reason']>, string> = {
  get split_budget_reserved() { return t('plan.theBudgetForSplitSubStages'); },
  get plan_not_stopped() { return t('plan.thePlanHasNotStoppedYet'); }, get stage_not_retryable() { return t('plan.thisStageCannotBeRetriedManually'); }, get cancelled() { return t('plan.thisWorkWasCanceled'); },
  get source_unavailable() { return t('plan.theOriginalRunSourceCannotBe'); }, get session_closed() { return t('plan.theOriginalModulesEditingSessionIs'); }, get reclaim_pending() { return t('plan.resourcesFromTheOriginalWorkAre'); },
  get snapshot_mismatch() { return t('plan.theSourceSnapshotDoesNotMatch'); }, get prior_stage_invalid() { return t('plan.anEarlierStageNoLongerQualifies'); }, get scope_unavailable() { return t('plan.theRunScopeIsNotReady'); },
};
interface Props {
  api: WhippetApi; planId: string; stage: PlanStage; planRevision: number; blocked: boolean;
  onSubmit: (stageId: string, input: StageRetryInput) => Promise<void>;
}
export function StageRetryForm({ api, planId, stage, planRevision, blocked, onSubmit }: Props) {
  const stageId = stage.id;
  const [open, setOpen] = useState(false);
  const [snapshot, setSnapshot] = useState<StageRetry>();
  const [content, setContent] = useState('');
  const [confirmation, setConfirmation] = useState('');
  const [error, setError] = useState<string>();
  const [locked, setLocked] = useState(false);
  const [pending, setPending] = useState(false);
  const [refresh, setRefresh] = useState(0);
  const [loading, setLoading] = useState(false);
  const sending = useRef(false);
  const snapshotKey = useRef('');
  useEffect(() => { if (blocked) setConfirmation(''); }, [blocked]);
  useEffect(() => {
    if (!open || pending) return;
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    let waitingForReclaim = false;
    setSnapshot(undefined); setConfirmation(''); setLoading(true);
    async function read() {
      if (sending.current) return;
      try {
        const next = await api.getStageRetry(planId, stageId, controller.signal);
        if (controller.signal.aborted || sending.current) return;
        waitingForReclaim = next.reason === 'reclaim_pending';
        const nextKey = JSON.stringify(next);
        if (snapshotKey.current !== nextKey) setConfirmation('');
        snapshotKey.current = nextKey; setSnapshot(next);
      } catch (cause) {
        if (!controller.signal.aborted) { setSnapshot(undefined); setConfirmation(''); setError(t('plan.retryEligibilityIsNotConfirmed', { errorMessage: errorMessage(cause) })); }
      } finally {
        if (!controller.signal.aborted) {
          setLoading(false);
          timer = setTimeout(read, waitingForReclaim ? PLAN_ACTIVE_POLL_MS : PLAN_IDLE_POLL_MS);
        }
      }
    }
    void read();
    return () => { controller.abort(); clearTimeout(timer); };
  }, [api, planId, stageId, planRevision, open, pending, refresh]);
  const key = JSON.stringify({ snapshot, content });
  const source = snapshot?.source;
  const eligible = snapshot?.eligible && source?.reclaimed && snapshot.planRevision === planRevision &&
    source.moduleTestId === stage.moduleTestId && source.authorRunId === stage.authorRunId &&
    source.validationRunId === (stage.validationRunId ?? null);
  const disabled = blocked || pending || loading || locked || !eligible;
  async function submit() {
    if (sending.current || disabled || !source || !validRepairContent(content) || confirmation !== key) return;
    sending.current = true; setPending(true); setConfirmation(''); setError(undefined);
    try {
      await onSubmit(stageId, { planRevision: snapshot!.planRevision, moduleRevision: source.moduleRevision, moduleContextRevision: source.moduleContextRevision, confirmed: true, content });
      setLocked(true);
    } catch (cause) { setLocked(true); setError(t('plan.reloadAndConfirmAgainNothingIs', { errorMessage: errorMessage(cause) })); }
    finally { sending.current = false; setPending(false); }
  }
  return <section aria-label={t('plan.repairFailedStage')} className="platform-card">
    <button className="button secondary" disabled={pending || blocked && !open} onClick={() => { setConfirmation(''); setOpen(!open); }}>{open ? t('plan.hideRepairForm') : t('plan.askAiToFix')}</button>
    {open ? <>
      <p>{t('plan.onlyTheDraftIsFixedExpected')}</p>
      {source ? <><p className="identifier">Module {source.moduleTestId}<br />{t('plan.editingSession', { editingSessionId: source.editingSessionId })}<br />Author {source.authorRunId} · {source.authorStatus}<br />Validation {source.validationRunId ?? t('plan.none')} · {source.validationStatus ?? t('plan.none')}<br />{t('plan.planRModuleRBackgroundR', { planRevision: snapshot!.planRevision, moduleRevision: source.moduleRevision, moduleContextRevision: source.moduleContextRevision })}</p><p>{source.reclaimed ? t('plan.serverEligibilitySnapshotResourcesFromThe') : t('plan.resourcesFromTheOriginalWorkAre2')}</p></> : <p>{t('plan.sourceAndReleaseEvidenceIsIncomplete')}</p>}
      {snapshot?.eligible && !eligible && <p>{t('plan.theFixSourceDoesNotMatch')}</p>}
      {snapshot?.reason ? <p className="blocked-hint">{t('plan.valueReasonFormat', { value: reasons[snapshot.reason], reason: snapshot.reason })}</p> : null}
      {snapshot && snapshot.planRevision !== planRevision ? <p className="blocked-hint">{t('plan.thePlanVersionChangedReviewThe')}</p> : null}
      {error ? <p role="alert">{error}</p> : null}
      <button className="button quiet" disabled={pending || blocked} onClick={() => { setLocked(false); setError(undefined); setConfirmation(''); setSnapshot(undefined); setRefresh(value => value + 1); }}>{t('plan.reloadRetryEligibility')}</button>
      <label className="platform-field">{t('plan.repairInstructions')}<textarea className="text-input" rows={4} value={content} disabled={pending} onChange={event => { setContent(event.target.value); setConfirmation(''); }} /></label>
      <p className="inline-hint">{Array.from(content).length}{t('plan.n16000CharactersRequiredBlankTextNul')}</p>
      <label className="checkbox-label"><input type="checkbox" checked={confirmation === key} disabled={disabled || !validRepairContent(content)} onChange={event => setConfirmation(event.target.checked ? key : '')} />{t('plan.iReviewedTheOriginalStageIts')}</label>
      <button className="button primary" disabled={disabled || !validRepairContent(content) || confirmation !== key} onClick={() => { void submit(); }}>{t('plan.repairAndRetry')}</button>
    </> : null}
  </section>;
}
