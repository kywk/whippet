import { t } from './i18n';
import { Component, Suspense, useEffect } from 'react';
import type { ComponentProps, ReactNode } from 'react';
import { Loading, Notice as BaseNotice } from '@agent-gateway/ui';
import type { BackgroundCompletion } from './activity';
import { resolveReportUrl } from './api';
import { BellIcon } from './icons';
import { corgiStopLabel, isCustomReportPreviewRun, STATUS_LABELS } from './types';
import type { Run, RunActivity, RunStatus } from './types';

export { Loading };

/** 補上依介面語言顯示的預設重試文字。 */
export function Notice({ retryLabel = t('common.retry'), ...props }: ComponentProps<typeof BaseNotice>) {
  return <BaseNotice {...props} retryLabel={retryLabel} />;
}

export { formatDate } from './time';

interface SurfaceBoundaryProps {
  children: ReactNode;
  loadingText: string;
  confirmReload?: () => boolean;
}

export class SurfaceBoundary extends Component<SurfaceBoundaryProps, { failed: boolean }> {
  state = { failed: false };

  static getDerivedStateFromError() { return { failed: true }; }

  render() {
    const { children, confirmReload, loadingText } = this.props;
    if (this.state.failed) return <Notice message={t('common.thisPageCannotBeOpenedRefresh')} retryLabel={t('common.refreshPage')}
      retry={() => { if (!confirmReload || confirmReload()) window.location.reload(); }} />;
    return <Suspense fallback={<Loading text={loadingText} />}>{children}</Suspense>;
  }
}

export function BackgroundNotices({ completions, onExpire }: { completions: BackgroundCompletion[]; onExpire: (id: string) => void }) {
  return <div className="background-notices" aria-live="polite" aria-relevant="additions">
    {completions.slice(0, 3).map(completion => <BackgroundNotice key={completion.id} completion={completion} onExpire={onExpire} />)}
  </div>;
}

function BackgroundNotice({ completion, onExpire }: { completion: BackgroundCompletion; onExpire: (id: string) => void }) {
  useEffect(() => {
    let timer: number | undefined;
    function startTimer() {
      if (document.hidden || timer !== undefined) return;
      timer = window.setTimeout(() => onExpire(completion.id), 3_000);
    }
    startTimer();
    document.addEventListener('visibilitychange', startTimer);
    return () => {
      window.clearTimeout(timer);
      document.removeEventListener('visibilitychange', startTimer);
    };
  }, [completion.id, onExpire]);

  return <div className="background-notice"><BellIcon /><div><strong>{completion.message}</strong><p>{completion.testName}</p></div></div>;
}

export function SuggestedTags({ tags }: { tags?: string[] }) {
  if (!tags?.length) return null;
  return <div className="summary-tags">
    <h5>{t('common.tagsSuggestedByAi')}</h5>
    <ul className="tag-list" aria-label={t('common.tagsSuggestedByAi')}>{tags.map((tag) => <li key={tag} className="tag-pill">#{tag}</li>)}</ul>
  </div>;
}

export function StatusBadge({ status }: { status: RunStatus }) {
  const tone = status === 'succeeded' ? 'success'
    : ['failed', 'timed_out', 'interrupted'].includes(status) ? 'danger'
      : ['queued', 'dispatched', 'running', 'collecting', 'cancelling'].includes(status) ? 'warning' : undefined;
  return <span className="ds-status" data-tone={tone}>{STATUS_LABELS[status]}</span>;
}

export function RunStatusBadge({ run }: { run: RunActivity }) {
  const stop = corgiStopLabel(run);
  if (stop) return <span className="ds-status" data-tone="warning">{stop}</span>;
  const partialReason = run.authorPartial?.reason ?? run.authorPartialReason;
  if (run.kind === 'author' && partialReason) return <span className="ds-status" data-tone="warning">{t('common.partiallyComplete', { value: partialReason === 'checkpoint_saved' ? t('common.candidateSaved') : t('common.budgetUsedUp') })}</span>;
  return run.kind === 'author' && run.status === 'succeeded'
    ? <span className="ds-status" data-tone="success">{run.authorMode === 'workspace' ? t('common.interviewDone') : run.authorMode === 'summary' ? t('common.summaryDone') : t('common.authoringDone')}</span>
    : <StatusBadge status={run.status} />;
}

export function runKindLabel(run: Run): string {
  if (run.kind === 'author') return run.authorMode === 'workspace' ? t('common.workspaceInterview') : run.authorMode === 'summary' ? t('common.acceptanceSummary') : t('common.aiAuthoring');
  if (run.kind === 'validation') return t('common.version', { value: isCustomReportPreviewRun(run) ? t('common.customReportTrial') : t('common.draftValidation'), value2: run.draftRevision ?? '—' });
  return t('common.publishedRun');
}

export function RunProblem({ run }: { run: Pick<Run, 'id' | 'status' | 'kind' | 'authorMode' | 'reportUrl' | 'customReportEnabled'> }) {
  const outcome = run.status === 'failed' ? t('common.notCompleted')
    : run.status === 'timed_out' ? t('common.timedOut')
      : run.status === 'interrupted' ? t('common.interrupted')
        : run.status === 'cancelled' ? t('common.canceled') : undefined;
  if (!outcome) return null;

  let task = isCustomReportPreviewRun(run) ? t('common.customReportTrial') : run.kind === 'validation' ? t('common.draftValidation') : t('common.testRun');
  let next = run.reportUrl
    ? t('common.checkTheReportToSeeWhich')
    : t('common.makeSureTheTestSiteOpens');
  if (run.kind === 'author') {
    if (run.authorMode === 'summary') {
      task = t('common.acceptanceSummary');
      next = t('common.youCanUseRetryAcceptanceSummary');
    } else if (run.authorMode === 'workspace') {
      task = t('common.setupConversation');
      next = t('common.theSavedConversationIsStillThere');
    } else {
      task = t('common.aiReply');
      next = t('common.theSavedConversationAndDraftAre');
    }
  }
  return <div className="notice run-problem">
    <strong>{task}{outcome}</strong>
    <p>{next}</p>
    {run.status !== 'cancelled' ? <p>{t('common.ifTheProblemContinuesContactA')}</p> : null}
  </div>;
}

export function ReportLink({ reportUrl, label = t('common.openReport'), apiBase }: { reportUrl?: string; label?: string; apiBase: string }) {
  const href = resolveReportUrl(reportUrl, apiBase, window.location.href);
  return href ? <a className="report-link" href={href} target="_blank" rel="noopener noreferrer" aria-label={t('common.newTab', { label })}>{label}
    <svg viewBox="0 0 20 20" fill="none" aria-hidden="true"><path d="M11 4h5v5m0-5-8 8M8 4H4v12h12v-4" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" /></svg>
  </a> : <span className="muted">{reportUrl ? t('common.invalidReportLink') : t('common.noReportYet')}</span>;
}
