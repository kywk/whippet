import { t } from './i18n';
import type { ReactNode } from 'react';
import { Button, DataTable } from '@agent-gateway/ui';
import { formatDate, Loading, Notice, ReportLink, RunProblem, RunStatusBadge, runKindLabel } from './components';
import { RunArtifacts } from './RunArtifacts';
import { HistoryEvidence } from './DelegatedEvidence';
import { CancelRunButton } from './TestActions';
import { scriptOriginLabel } from './capabilities';
import { RefreshIcon } from './icons';
import { isBadStatus } from './trail';
import { AdvancedInfo, diagnostic } from './AdvancedInfo';
import { canWatchRun, isActiveRun } from './types';
import type { Run, WhippetApi } from './types';

interface Props {
  api: WhippetApi;
  apiBase: string;
  runs: Run[];
  group: 'formal' | 'editing';
  showReportChoice?: boolean;
  loading: boolean;
  loadingMore: boolean;
  hasMore: boolean;
  error?: string;
  pollError?: string;
  polling: boolean;
  onRefresh: () => void;
  onRetry: () => void;
  onLoadMore: () => void;
  onRun?: (run: Run) => void;
  onWatch?: (run: Run) => void;
  liveView?: ReactNode;
}

export function RunHistory({ api, apiBase, runs, group, showReportChoice, loading, loadingMore, hasMore, error, pollError, polling, onRefresh, onRetry, onLoadMore, onRun, onWatch, liveView }: Props) {
  const formal = group === 'formal';
  const latest = runs[0];
  const latestTitle = formal ? t('test.latestPublishedRun') : t('test.latestEditingResults');
  const historyTitle = formal ? t('test.publishedRuns') : t('test.aiAndDraftValidationRuns');
  return <section className={`run-history${formal ? ' overview-history' : ''}`} aria-labelledby={`${group}-history-title`}>
    <div className="section-heading run-history-heading">
      <h2 id={`${group}-history-title`}>{historyTitle} <span className="count">{runs.length}</span></h2>
      <Button compact disabled={loading} onClick={onRefresh}><RefreshIcon />{loading ? t('test.updating') : t('test.refreshRuns')}</Button>
    </div>
    {error ? <Notice message={error} retry={onRetry} /> : pollError ? <Notice message={pollError} retry={onRefresh} /> : null}
    {loading && !latest ? <Loading text={t('test.loading', { historyTitle })} /> : null}
    {latest ? <section className="latest-section" aria-labelledby={`${group}-latest-title`}>
      <div className="section-heading"><h3 id={`${group}-latest-title`}>{latestTitle}</h3>{polling && runs.some(isActiveRun) ? <span className="refresh-status" role="status">{t('test.updatingAutomatically')}</span> : null}</div>
      <div className="latest-run">
        <div className="latest-summary">
          <RunStatusBadge run={latest} />
          {formal ? null : <span>{runKindLabel(latest)}</span>}
          <time dateTime={latest.createdAt}>{formatDate(latest.createdAt)}</time>
          {formal && latest.startedAt ? <span className="latest-duration">{duration(latest)}</span> : null}
          {showReportChoice && latest.customReportEnabled !== undefined ? <span>{reportChoice(latest)}</span> : null}
          {latest.kind === 'author' ? <span>{latest.authorMode === 'summary' ? t('test.seeTheAcceptanceSummary') : t('test.seeTheConversation')}</span> : <ReportLink reportUrl={latest.reportUrl} apiBase={apiBase} />}
          <FeedbackReportLink url={latest.feedbackReportUrl} />
        </div>
        <RunProblem run={latest} />
        {latest.kind !== 'author' && latest.error ? <details className="error-details"><summary>{t('test.viewTechnicalDetails')}</summary><pre className="run-error">{diagnostic(latest.error, latest.errorCode)}</pre></details> : null}
        {isActiveRun(latest) && (onWatch || onRun) ? <div className="action-row">
          {onWatch && canWatchRun(latest) ? <button className="button secondary compact" onClick={() => onWatch(latest)}>{t('common.watchLive')}</button> : null}
          {onRun ? <CancelRunButton api={api} run={latest} onUpdated={onRun} /> : null}
        </div> : null}
      </div>
    </section> : null}
    {liveView}
    {runs.length ? <DataTable caption={t('test.newestFirst', { historyTitle })}>
        <thead><tr><th scope="col">{t('test.result2')}</th>{formal ? null : <th scope="col">{t('test.type')}</th>}<th scope="col">{t('test.created')}</th><th scope="col" className="run-duration-col">{t('test.duration')}</th><th scope="col">{t('test.reportActions')}</th></tr></thead>
        <tbody>{runs.map((run) => <tr key={run.id} data-run-id={run.id} data-version-id={run.versionId}>
          <td>
            <RunStatusBadge run={run} />
            <AdvancedInfo run={run}><p>{t('test.writtenBy', { scriptOriginLabel: scriptOriginLabel(run.scriptOrigin) })}</p></AdvancedInfo>
            {showReportChoice && run.customReportEnabled !== undefined ? <span className="run-origin">{reportChoice(run)}</span> : null}
            {isBadStatus(run.status) ? <details className="error-details">
              <summary>{t('test.viewSuggestedFix')}</summary>
              <RunProblem run={run} />
            </details> : null}
          </td>
          {formal ? null : <td className="col-nowrap">{runKindLabel(run)}</td>}
          <td><time dateTime={run.createdAt}>{formatDate(run.createdAt)}</time>{formal && run.startedAt ? <span className="run-mobile-duration">{duration(run)}</span> : null}</td>
          <td className="run-duration-col col-nowrap">{duration(run)}</td>
          <td><div className="run-actions">
            {run.kind === 'author' ? <span className="muted col-nowrap">{run.authorMode === 'summary' ? t('test.seeTheAcceptanceSummary') : t('test.seeTheConversation')}</span> : <>
              <ReportLink reportUrl={run.reportUrl} apiBase={apiBase} />
              <FeedbackReportLink url={run.feedbackReportUrl} />
              <RunArtifacts api={api} apiBase={apiBase} run={run} />
              {run.kind === 'validation' ? <HistoryEvidence api={api} runId={run.id} /> : null}
            </>}
            {isActiveRun(run) ? <>
              {onWatch && canWatchRun(run) ? <button className="button secondary compact" aria-label={t('test.watchTaskLive', { id: run.id })} onClick={() => onWatch(run)}>{t('common.watchLive')}</button> : null}
              {onRun ? <CancelRunButton api={api} run={run} onUpdated={onRun} /> : null}
            </> : null}
          </div></td>
        </tr>)}</tbody>
      </DataTable> : !loading && !error ? <p className="run-history-empty muted">
        {hasMore ? t('test.noOnTheLoadedPages', { value: formal ? t('common.publishedRun') : t('test.aiAuthoringOrDraftValidation') }) : formal ? t('test.noPublishedRunsYet') : t('test.noAiAuthoringOrDraftValidation')}
      </p> : null}
    {hasMore ? <div className="history-pagination"><Button compact disabled={loading || loadingMore} onClick={onLoadMore}>{loadingMore ? t('test.loading2') : t('test.loadMoreRuns')}</Button></div> : null}
  </section>;
}

function FeedbackReportLink({ url }: { url?: string }) {
  if (!url) return null;
  try {
    const target = new URL(url);
    if (!['https:', 'http:'].includes(target.protocol) || target.username || target.password ||
        target.search || target.hash) return null;
    return <a className="report-link" href={target.href} target="_blank" rel="noopener noreferrer" aria-label={t('test.viewFeedbackTicketNewTab')}>{t('test.viewFeedbackTicket')}</a>;
  } catch {
    return null;
  }
}

function reportChoice(run: Run): string {
  return run.customReportEnabled ? t('test.customReportOn') : t('test.customReportOff');
}

function duration(run: Run): string {
  if (!run.startedAt) return '—';
  if (!run.finishedAt) return isActiveRun(run) ? t('common.running') : '—';
  const elapsed = Date.parse(run.finishedAt) - Date.parse(run.startedAt);
  return Number.isFinite(elapsed) ? t('test.s', { toFixed: Math.max(0, elapsed / 1000).toFixed(1) }) : '—';
}
