import { t } from './i18n';
import { noticed } from './notices';
import { diagnostic } from './AdvancedInfo';
import { useEffect, useState } from 'react';
import { formatDate, ReportLink } from './components';
import { RunArtifacts } from './RunArtifacts';
import { StageRetryForm } from './StageRetryForm';
import type { planControls } from './plan';
import type { Plan, Run, WhippetApi } from './types';

export type Recovery = (signal: AbortSignal) => Promise<string>;

interface Props {
  plan: Plan; controls: ReturnType<typeof planControls>; api: WhippetApi; apiBase: string;
  workspace: string; disabled: boolean; validation?: Run;
  submit: (request: Recovery) => Promise<void>;
}

export function PlanRecovery({ plan, controls, api, apiBase, workspace, disabled, validation, submit }: Props) {
  const { stage, message, resume, retry, difference } = controls;
  const w = plan.workflow;
  const [source, setSource] = useState<Run>();
  const sourceId = resume ? stage?.authorRunId : stage?.status === 'failed' ? stage.validationRunId : undefined;
  const [unavailable, setUnavailable] = useState(false);
  useEffect(() => {
    setSource(undefined);
    setUnavailable(false);
    if (!sourceId) return;
    const controller = new AbortController();
    api.getRun(sourceId, controller.signal).then(run => {
      if (controller.signal.aborted) return;
      if (run.id === sourceId && run.workspaceId === workspace && run.testId === stage?.moduleTestId &&
          run.kind === (resume ? 'author' : 'validation')) setSource(run);
      else setUnavailable(true);
    }, () => { if (!controller.signal.aborted) setUnavailable(true); });
    return () => controller.abort();
  }, [api, sourceId, workspace, stage?.moduleTestId, resume, w?.sequence]);

  const run = source?.id === sourceId ? source : undefined;
  const evidence = stage ? run : validation;
  const partial = run?.authorPartial;
  function checkReceipt(next: Plan) {
    if (next.testId !== plan.testId || next.editingSessionId !== plan.editingSessionId || next.id !== plan.id)
      throw new Error(t('plan.theResponseDoesNotMatchThe'));
  }
  return <>
    {w && controls.known && <p className="inline-hint">
      {stage && <>{t('plan.currentStep', { title: stage.title })}</>}{t('plan.lastUpdated')}<time dateTime={w.lastProgressAt}>{formatDate(w.lastProgressAt)}</time>
    </p>}
    {message && <p className="blocked-hint">{message}</p>}
    {unavailable && <p>{t('plan.theOriginalStepRecordCannotBe')}</p>}
    {difference && <details>
      <summary>{t('plan.viewDifferences')}</summary>
      <p>{diagnostic(evidence?.error || stage?.error, evidence?.error ? evidence.errorCode : undefined) || t('plan.noItemizedResults')}</p>
      <p>{t('plan.theOriginalRecordIsKeptExpected')}</p>
      {evidence?.reportUrl && <ReportLink apiBase={apiBase} reportUrl={evidence.reportUrl} label={t('plan.viewOriginalReport')} />}
    </details>}
    {run?.kind === 'validation' && <>
      {!difference && <><p>{diagnostic(run.error, run.errorCode)}</p><ReportLink apiBase={apiBase} reportUrl={run.reportUrl} /></>}
      <RunArtifacts api={api} apiBase={apiBase} run={run} />
    </>}
    {resume && stage && run?.status === 'succeeded' && partial?.reason === 'checkpoint_saved' &&
      partial.appliedRevision && partial.appliedRevision === stage.draftRevision ? <section>
      <p>{t('plan.theCandidateIsSavedOnlyThe', { nextStep: noticed(partial.nextStep, partial.notices) })}</p>
      <button className="button primary" disabled={disabled} onClick={() => void submit(async signal => {
        checkReceipt(await api.continuePlanStage(plan.id, stage.id, { planRevision: plan.revision, sourceRunId: run.id,
          moduleRevision: stage.draftRevision!, confirmed: true }, signal));
        return t('plan.continuationAcceptedCheckingProgress');
      })}>{t('plan.continueUnfinishedWork')}</button>
    </section> : null}
    {retry && stage && <StageRetryForm key={JSON.stringify([plan.id, plan.revision, stage.id, w?.runId])}
      api={api} planId={plan.id} stage={stage} planRevision={plan.revision}
      blocked={disabled || (!!stage.validationRunId && run?.status !== 'failed' && run?.status !== 'timed_out')}
      onSubmit={(id, input) => submit(async signal => {
        checkReceipt(await api.retryStage(plan.id, id, input, signal));
        return t('plan.fixAcceptedCheckingProgress');
      })} />}
  </>;
}
