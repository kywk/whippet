import { t } from './i18n';
import { sentence } from './notices';
import { useState, type ReactNode } from 'react';
import { STATUS_LABELS, type Plan, type Run } from './types';

// Avoid repeating credentials, request dumps or links embedded in free-form errors.
export function diagnostic(text?: string, code?: string) {
  if (!text) return;
  if (/cookie|authorization|bearer|token|password|passwd|secret|credential|key\b|密碼|金鑰|憑證|https?:\/\/|[\r\n]|[A-Za-z0-9_-]{32}/i.test(text)) {
    return t('test.diagnosticsAreMaskedCheckTheOriginal');
  }
  return sentence(text, code);
}

// Only local labels and counts may leave the page. Even error text and URLs can identify a site.
export function AdvancedInfo({ plan, run, children }: { plan?: Plan; run?: Run; children?: ReactNode }) {
  const [feedback, setFeedback] = useState('');
  const workflow = plan?.workflow;
  const summary = [
    'Whippet',
    plan && t('test.testStepsCompleted', { count: plan.stages.filter(stage => stage.status === 'ready').length, count2: plan.stages.length }),
    run && t('test.result', { value: run.kind === 'validation' ? t('common.validation') : run.kind === 'author' ? t('test.authoring') : t('test.run'), value2: STATUS_LABELS[run.status] }),
    run && (run.reportUrl ? t('test.reportAvailable') : t('test.noReport')),
  ].filter(Boolean).join(' · ');

  async function copy() {
    try {
      await navigator.clipboard.writeText(summary);
      setFeedback(t('test.deIdentifiedSummaryCopied'));
    } catch {
      setFeedback(t('test.couldNotAccessTheClipboardSelect'));
    }
  }

  return <details className="advanced-info" onToggle={() => setFeedback('')}>
    <summary>{t('common.moreDetails')}</summary>
    <p>{summary}</p>
    <button type="button" className="button secondary compact" onClick={copy}>{t('test.copyIssueSummary')}</button>
    <span role="status">{feedback}</span>
    {plan && <>
      {plan.error && <p>{diagnostic(plan.error, plan.errorCode)}</p>}
      <p>Plan {plan.id} · revision {plan.revision}</p>
      {workflow?.taskId && <p>{t('test.taskId', { taskId: workflow.taskId })}</p>}
      {workflow?.attemptId && <p>{t('test.attemptId', { attemptId: workflow.attemptId })}</p>}
      {workflow?.runId && workflow.runId !== run?.id && <p>{t('test.originalTask', { runId: workflow.runId })}</p>}
      {plan.stages.map(stage => {
        const budget = stage.decomposition?.budget;
        return <div key={stage.id}>
          <p>Stage {stage.id} · Module {stage.moduleTestId ?? stage.module?.slug ?? t('test.notSpecifiedYet')}</p>
          {stage.moduleVersionId && <p>{t('test.referencedVersion', { moduleVersionId: stage.moduleVersionId })}</p>}
          {stage.authorRunId && <p>{t('test.authoringTask', { authorRunId: stage.authorRunId })}</p>}
          {stage.validationRunId && <p>{t('test.validationTask', { validationRunId: stage.validationRunId })}</p>}
          {budget && <p>{t('test.budgetLimitModelToolSeconds', { requests: t('test.modelRequests', { count: budget.maxModelRequests }), calls: t('test.toolCalls', { count: budget.maxToolCalls }), value: budget.maxDurationMs / 1000 })}
            {budget.maxOutputTokens != null && t('test.outputTokens', { maxOutputTokens: budget.maxOutputTokens })}</p>}
        </div>;
      })}
    </>}
    {run?.error && <p>{diagnostic(run.error, run.errorCode)}</p>}
    {run && <p>{t('test.taskId2', { id: run.id })}{run.versionId && t('test.version', { versionId: run.versionId })}</p>}
    {children}
  </details>;
}
