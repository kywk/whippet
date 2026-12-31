import { t } from './i18n';
import { formatNumber } from './time';
import { useCallback, useEffect, useMemo, useState } from 'react';
import type { ReactNode, RefObject } from 'react';
import { Button, EmptyState } from '@agent-gateway/ui';
import { Loading, Notice, ReportLink, RunStatusBadge } from './components';
import { useResource } from './hooks';
import { BookIcon, ChevronRightIcon, GearIcon, PlayIcon, PlusIcon, RefreshIcon, ReportIcon } from './icons';
import { formatMinute } from './time';
import { WorkspaceAvailability } from './WorkspaceSettings';
import { WorkspaceAccountDescriptions } from './WorkspaceTestAccounts';
import { WORKSPACE_FORMAL_RUN_PAGE_SIZE } from './types';
import type { Test, WhippetApi, WorkspaceDetail } from './types';
import './workspace-overview.css';

interface Props {
  workspace: WorkspaceDetail;
  titleRef: RefObject<HTMLHeadingElement | null>;
  tests: Test[];
  testsLoading: boolean;
  testsError?: string;
  onRefreshTests: () => void;
  api: WhippetApi;
  formalRevision: number;
  activityError?: string;
  apiBase: string;
  creating: boolean;
  createError?: string;
  onCreate?: () => void;
  onSettings?: () => void;
  onOpenTest: (test: Test) => void;
}

const runsPerPage = WORKSPACE_FORMAL_RUN_PAGE_SIZE;
const scopeLabels = { get confirmed() { return t('shell.scopeConfirmed'); }, get unconfirmed() { return t('shell.scopeNotConfirmed'); }, get revoking() { return t('shell.withdrawingScope'); } };

export function WorkspaceOverview({ workspace, titleRef, tests, testsLoading, testsError, onRefreshTests, api, formalRevision, activityError, apiBase, creating, createError, onCreate, onSettings, onOpenTest }: Props) {
  const [pageAfters, setPageAfters] = useState<(string | undefined)[]>([undefined]);
  const after = pageAfters.at(-1);
  const canReadRuns = workspace.permissions.manageTests;
  const loadRuns = useCallback(async (signal: AbortSignal) => canReadRuns ?
    { after, page: await api.listWorkspaceFormalRuns(workspace.id, after, signal) } : undefined,
  [api, workspace.id, after, canReadRuns, formalRevision]);
  const formalRuns = useResource(loadRuns, true);
  const { retry: refreshRuns } = formalRuns;
  useEffect(() => {
    if (!canReadRuns) return;
    const timer = setInterval(() => { if (!document.hidden) refreshRuns(); }, 60_000);
    return () => clearInterval(timer);
  }, [canReadRuns, refreshRuns]);

  const testsReady = tests.length > 0 || (!testsLoading && !testsError);
  const { total: weeklyRuns = 0, passed = 0, unsuccessful = 0 } = formalRuns.data?.page.weekly ?? {};
  const runsReady = Boolean(formalRuns.data);
  const page = formalRuns.data?.after === after ? formalRuns.data?.page : undefined;
  const recent = page?.items ?? [];
  const currentPage = pageAfters.length;
  const pageStart = (currentPage - 1) * runsPerPage;
  const setupNeeded = workspace.scopeStatus !== 'confirmed';

  const { cases, publishedCases, modules, publishedModules, testsById } = useMemo(() => {
    let cases = 0;
    let publishedCases = 0;
    let modules = 0;
    let publishedModules = 0;
    const testsById = new Map<string, Test>();
    for (const test of tests) {
      testsById.set(test.id, test);
      if (test.kind === 'module') {
        modules += 1;
        if (test.publishedVersionId) publishedModules += 1;
      } else {
        cases += 1;
        if (test.publishedVersionId) publishedCases += 1;
      }
    }
    return { cases, publishedCases, modules, publishedModules, testsById };
  }, [tests]);
  const completed = passed + unsuccessful;
  const passRate = runsReady && completed ? Math.round(passed / completed * 100) : undefined;

  return <section className="workspace-overview" aria-labelledby="workspace-overview-title">
    <div className="workspace-overview-frame">
      <header className="ds-head">
        <div className="test-title">
          <h1 id="workspace-overview-title" className="ds-title" ref={titleRef} tabIndex={-1}>{workspace.name}</h1>
          <span className="ds-status" data-tone={setupNeeded ? 'warning' : 'success'}>{scopeLabels[workspace.scopeStatus]}</span>
        </div>
        {onCreate || onSettings ? <div className="ds-actions">
          {onCreate ? <Button variant={setupNeeded && onSettings ? 'secondary' : 'primary'} disabled={creating} onClick={onCreate}><PlusIcon />{creating ? t('shell.creating2') : t('shell.addTest')}</Button> : null}
          {onSettings ? <Button variant={setupNeeded ? 'primary' : 'secondary'} onClick={onSettings}><GearIcon />{t('shell.manageWorkspace')}</Button> : null}
        </div> : null}
        <p className="ds-lead workspace-purpose">{workspace.settings?.purpose.trim() || t('shell.noTestGoalsSetYet')}</p>
      </header>

      {createError ? <Notice message={createError} /> : null}
      {testsError ? <Notice message={t('shell.couldNotLoadTheTestList', { testsError })} retry={onRefreshTests} /> : null}
      {!canReadRuns && <p role="status">{t('shell.youDoNotHaveAccessTo')}</p>}
      {canReadRuns && <dl className="workspace-metrics" aria-label={t('shell.workspaceStatistics')} aria-busy={canReadRuns && formalRuns.loading && !runsReady}>
        <Metric label={t('shell.tests2')} icon={<ReportIcon />} value={testsReady ? formatNumber(cases) : '—'} detail={testsReady ? t('shell.published', { format: formatNumber(publishedCases) }) : t('shell.allTests')} />
        <Metric label={t('shell.publishedSharedSteps')} icon={<BookIcon />} value={testsReady ? formatNumber(publishedModules) : '—'} detail={testsReady ? t('shell.sharedInTotal', { format: formatNumber(modules) }) : t('shell.sharedSteps')} />
        <Metric label={t('shell.publishedRunsLast7Days')} icon={<PlayIcon />} value={runsReady ? formatNumber(weeklyRuns) : '—'} detail={runsReady ? t('shell.counted', { format: formatNumber(completed) }) : t('shell.byCreationTime')} />
        <div className="workspace-metric workspace-outcome">
          <dt>{t('shell.passRateLast7Days')}</dt>
          <dd className="workspace-metric-value">
            {passRate === undefined ? '—' : `${passRate}%`}
            {completed > 0 && <span className="outcome-track" aria-hidden="true"><span style={{ width: `${passed / completed * 100}%` }} /></span>}
          </dd>
          <dd className="workspace-metric-detail">
            {passRate === undefined ? runsReady ? t('shell.noResultsToCalculateYet') : t('shell.excludesCanceledAndRunning') : <>
              <span className="outcome-ok">{t('shell.passed', { format: formatNumber(passed) })}</span>
              <span className={unsuccessful ? 'outcome-bad' : undefined}>{t('shell.failed', { format: formatNumber(unsuccessful) })}</span>
            </>}
          </dd>
        </div>
      </dl>}

      <div className="workspace-overview-panels">
        {canReadRuns && <section className="workspace-home-panel" aria-labelledby="workspace-recent-title">
          <header className="workspace-home-panel-head">
            <h2 id="workspace-recent-title">{t('shell.recentPublishedRuns')}</h2>
            <div className="workspace-run-tools">
              {currentPage > 1 || page?.nextAfter ? <nav className="workspace-run-pages" aria-label={t('shell.recentPublishedRunPages')}>
                <button type="button" className="button quiet compact" aria-label={t('shell.previous')} title={t('shell.previous')} disabled={currentPage === 1} onClick={() => setPageAfters(pageAfters.slice(0, -1))}><ChevronRightIcon /></button>
                <span role="status">{t('shell.page', { format: formatNumber(currentPage) })}</span>
                <button type="button" className="button quiet compact" aria-label={t('shell.next')} title={t('shell.next')} disabled={!page?.nextAfter} onClick={() => {
                  if (page?.nextAfter) setPageAfters([...pageAfters, page.nextAfter]);
                }}><ChevronRightIcon /></button>
              </nav> : null}
              <Button compact aria-label={t('shell.refreshRuns')} title={t('shell.refreshRuns')} disabled={formalRuns.loading} onClick={refreshRuns}><RefreshIcon /></Button>
            </div>
          </header>
          {activityError ? <p className="workspace-history-note" role="status">{t('shell.couldNotUpdateBackgroundActivityRetrying', { activityError })}</p> : null}
          {formalRuns.error ? <Notice message={formalRuns.error} retry={refreshRuns} /> : null}
          {canReadRuns && !page && formalRuns.loading ? <div className="workspace-home-empty"><Loading text={t('shell.loadingRuns')} /></div> : null}
          {!recent.length && page ? <EmptyState className="workspace-home-empty" icon={<PlayIcon />} heading="h3"
            title={t('shell.noPublishedRunsYet')} text={t('shell.resultsAppearHereAfterYouRun')} /> : null}
          {recent.length ? <ol className="workspace-recent-list" start={pageStart + 1} aria-label={t('shell.perPageNewestFirst', { runsPerPage })} aria-busy={formalRuns.loading}>
            {recent.map((run) => {
              const test = testsById.get(run.testId);
              return <li key={run.id}>
                {test ? <button type="button" className="workspace-run-test" disabled={creating} onClick={() => onOpenTest(test)}><span>{test.name}</span><ChevronRightIcon /></button> : <span className="workspace-run-name">{run.testName}</span>}
                <time className="workspace-run-time" dateTime={run.createdAt}>{formatMinute(run.createdAt)}</time>
                <RunStatusBadge run={run} />
                <div className="workspace-run-report">{run.reportUrl ? <ReportLink reportUrl={run.reportUrl} apiBase={apiBase} label={t('shell.report')} /> : null}</div>
              </li>;
            })}
          </ol> : null}
        </section>}

        <div className="workspace-overview-context">
          <WorkspaceScope workspace={workspace} />
          <WorkspaceAccountDescriptions workspace={workspace} />
          <details className="advanced-info"><summary>{t('common.moreDetails')}</summary>
            <WorkspaceAvailability workspace={workspace} heading="h2" />
          </details>
        </div>
      </div>
    </div>
  </section>;
}

function Metric({ label, icon, value, detail }: { label: string; icon: ReactNode; value: string; detail: string }) {
  return <div className="workspace-metric">
    <dt>{icon}{label}</dt>
    <dd className="workspace-metric-value">{value}</dd>
    <dd className="workspace-metric-detail">{detail}</dd>
  </div>;
}

function WorkspaceScope({ workspace }: { workspace: WorkspaceDetail }) {
  const config = workspace.settings;
  const targets = config?.targets ?? [];
  const hasExclusions = Boolean(config && (config.exclusions.trim() || config.excludedOrigins.length));

  return <section className="workspace-home-panel workspace-scope-panel" aria-labelledby="workspace-scope-title">
    <header className="workspace-home-panel-head"><h2 id="workspace-scope-title">{t('shell.testScope')}</h2></header>
    <div className="workspace-scope-body">
      {config?.backgroundSummary.trim() ? <div className="workspace-scope-group"><h3>{t('shell.testBackground')}</h3><p className="workspace-scope-copy">{config.backgroundSummary}</p></div> : null}
      <div className="workspace-scope-group">
        <h3>{!config && workspace.sites.length ? t('shell.existingSiteNotConfirmed') : t('shell.targetSites')}</h3>
        {targets.length ? <ul className="workspace-targets">
          {targets.map(target => <li key={target.origin}><strong>{target.name}</strong><span>{target.origin}</span>{target.purpose ? <p>{target.purpose}</p> : null}</li>)}
        </ul> : !config && workspace.sites.length ? <ul className="workspace-targets">
          {workspace.sites.map((site, index) => <li key={index}><strong>{site.name}</strong><span>{site.url}</span></li>)}
        </ul> : <p className="muted">{t('shell.noTargetSitesSetYet')}</p>}
      </div>
      {hasExclusions && config ? <div className="workspace-scope-group">
        <h3>{t('shell.excluded')}</h3>
        {config.exclusions.trim() ? <p className="workspace-scope-copy">{config.exclusions}</p> : null}
        {config.excludedOrigins.length ? <ul className="workspace-excluded-origins">{config.excludedOrigins.map(origin => <li key={origin}>{origin}</li>)}</ul> : null}
      </div> : null}
      <dl className="workspace-scope-meta">
        <div className="workspace-scope-url"><dt>{t('shell.defaultTestUrl')}</dt><dd>{workspace.defaultTestUrl || t('shell.notSet')}</dd></div>
        <div><dt>{t('shell.runTimeout')}</dt><dd>{t('shell.formatFormatFormat', { format: formatNumber(workspace.timeoutMs / 1000) })}</dd></div>
        {config ? <>
          <div><dt>{t('shell.requiredServices')}</dt><dd>{t('shell.formatFormat', { format: formatNumber(config.dependencies.length) })}</dd></div>
          {config.testAccounts.length ? <div><dt>{t('shell.testAccount')}</dt><dd>{t('shell.formatFormat2', { format: formatNumber(config.testAccounts.length) })}</dd></div>
            : <div><dt>{t('shell.signInRole')}</dt><dd>{t('shell.formatFormat', { format: formatNumber(config.loginRoles.length) })}</dd></div>}
        </> : null}
      </dl>
    </div>
  </section>;
}
