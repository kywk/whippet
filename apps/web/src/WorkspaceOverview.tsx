import { useCallback, useEffect, useMemo, useState } from 'react';
import type { ReactNode, RefObject } from 'react';
import { Button, EmptyState } from '@agent-gateway/ui';
import { Loading, Notice, ReportLink, RunStatusBadge } from './components';
import { useResource } from './hooks';
import { BookIcon, ChevronRightIcon, GearIcon, PlayIcon, PlusIcon, RefreshIcon, ReportIcon } from './icons';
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
const runDate = new Intl.DateTimeFormat('zh-TW', { dateStyle: 'short', timeStyle: 'short', hourCycle: 'h23' });
const number = new Intl.NumberFormat('zh-TW');
const scopeLabels = { confirmed: '範圍已確認', unconfirmed: '範圍待確認', revoking: '正在撤回範圍' };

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
      <header className="workspace-masthead">
        <div className="workspace-masthead-identity">
          <div className="workspace-title">
            <h1 id="workspace-overview-title" ref={titleRef} tabIndex={-1}>{workspace.name}</h1>
            <span className={`chip ${setupNeeded ? 'warm' : 'ok'}`}>{scopeLabels[workspace.scopeStatus]}</span>
          </div>
          <p>{workspace.settings?.purpose.trim() || '尚未設定驗測目的。'}</p>
        </div>
        {onCreate || onSettings ? <div className="workspace-masthead-actions">
          {onCreate ? <Button variant={setupNeeded && onSettings ? 'secondary' : 'primary'} disabled={creating} onClick={onCreate}><PlusIcon />{creating ? '正在建立…' : '建立測試案例'}</Button> : null}
          {onSettings ? <Button variant={setupNeeded ? 'primary' : 'secondary'} onClick={onSettings}><GearIcon />管理工作區</Button> : null}
        </div> : null}
      </header>

      {createError ? <Notice message={createError} /> : null}
      {testsError ? <Notice message={`無法載入測試列表。${testsError}`} retry={onRefreshTests} /> : null}
      {!canReadRuns && <p role="status">沒有測試與報告的存取權限，請聯絡工作區管理員。</p>}
      {canReadRuns && <dl className="workspace-metrics" aria-label="工作區統計" aria-busy={canReadRuns && formalRuns.loading && !runsReady}>
        <Metric label="測試案例" icon={<ReportIcon />} value={testsReady ? number.format(cases) : '—'} detail={testsReady ? `已發佈 ${number.format(publishedCases)} 個` : '全部測試案例'} />
        <Metric label="已發佈共用步驟" icon={<BookIcon />} value={testsReady ? number.format(publishedModules) : '—'} detail={testsReady ? `共 ${number.format(modules)} 個共用步驟` : '共用步驟庫'} />
        <Metric label="近 7 天正式執行" icon={<PlayIcon />} value={runsReady ? number.format(weeklyRuns) : '—'} detail={runsReady ? `納入計算 ${number.format(completed)} 次` : '依建立時間統計'} />
        <div className="workspace-metric workspace-outcome">
          <dt>近 7 天通過率</dt>
          <dd className="workspace-metric-value">
            {passRate === undefined ? '—' : `${passRate}%`}
            {completed > 0 && <span className="outcome-track" aria-hidden="true"><span style={{ width: `${passed / completed * 100}%` }} /></span>}
          </dd>
          <dd className="workspace-metric-detail">
            {passRate === undefined ? runsReady ? '尚無可計算結果' : '排除取消與進行中' : <>
              <span className="outcome-ok">通過 {number.format(passed)}</span>
              <span className={unsuccessful ? 'outcome-bad' : undefined}>未通過 {number.format(unsuccessful)}</span>
            </>}
          </dd>
        </div>
      </dl>}

      <div className="workspace-overview-panels">
        {canReadRuns && <section className="workspace-home-panel" aria-labelledby="workspace-recent-title">
          <header className="workspace-home-panel-head">
            <h2 id="workspace-recent-title">近期正式執行</h2>
            <div className="workspace-run-tools">
              {currentPage > 1 || page?.nextAfter ? <nav className="workspace-run-pages" aria-label="近期正式執行分頁">
                <button type="button" className="button quiet compact" aria-label="上一頁" title="上一頁" disabled={currentPage === 1} onClick={() => setPageAfters(pageAfters.slice(0, -1))}><ChevronRightIcon /></button>
                <span role="status">第 {number.format(currentPage)} 頁</span>
                <button type="button" className="button quiet compact" aria-label="下一頁" title="下一頁" disabled={!page?.nextAfter} onClick={() => {
                  if (page?.nextAfter) setPageAfters([...pageAfters, page.nextAfter]);
                }}><ChevronRightIcon /></button>
              </nav> : null}
              <Button compact aria-label="更新執行紀錄" title="更新執行紀錄" disabled={formalRuns.loading} onClick={refreshRuns}><RefreshIcon /></Button>
            </div>
          </header>
          {activityError ? <p className="workspace-history-note" role="status">背景活動更新失敗，將自動重試。{activityError}</p> : null}
          {formalRuns.error ? <Notice message={formalRuns.error} retry={refreshRuns} /> : null}
          {canReadRuns && !page && formalRuns.loading ? <div className="workspace-home-empty"><Loading text="正在載入執行紀錄…" /></div> : null}
          {!recent.length && page ? <EmptyState className="workspace-home-empty" icon={<PlayIcon />} heading="h3"
            title="尚無正式執行紀錄" text="執行已發佈的測試後，結果會出現在這裡。" /> : null}
          {recent.length ? <ol className="workspace-recent-list" start={pageStart + 1} aria-label={`每頁 ${runsPerPage} 筆，最新在前`} aria-busy={formalRuns.loading}>
            {recent.map((run) => {
              const test = testsById.get(run.testId);
              const timestamp = Date.parse(run.createdAt);
              return <li key={run.id}>
                {test ? <button type="button" className="workspace-run-test" disabled={creating} onClick={() => onOpenTest(test)}><span>{test.name}</span><ChevronRightIcon /></button> : <span className="workspace-run-name">{run.testName}</span>}
                {Number.isFinite(timestamp) ? <time className="workspace-run-time" dateTime={run.createdAt}>{runDate.format(timestamp)}</time> : <span className="workspace-run-time">時間未知</span>}
                <RunStatusBadge run={run} />
                <div className="workspace-run-report">{run.reportUrl ? <ReportLink reportUrl={run.reportUrl} apiBase={apiBase} label="報告" /> : null}</div>
              </li>;
            })}
          </ol> : null}
        </section>}

        <div className="workspace-overview-context">
          <WorkspaceScope workspace={workspace} />
          <WorkspaceAccountDescriptions workspace={workspace} />
          <details className="advanced-info"><summary>進階資訊</summary>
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
    <header className="workspace-home-panel-head"><h2 id="workspace-scope-title">驗測範圍</h2></header>
    <div className="workspace-scope-body">
      {config?.backgroundSummary.trim() ? <div className="workspace-scope-group"><h3>測試背景</h3><p className="workspace-scope-copy">{config.backgroundSummary}</p></div> : null}
      <div className="workspace-scope-group">
        <h3>{!config && workspace.sites.length ? '既有網站（待確認）' : '目標網站'}</h3>
        {targets.length ? <ul className="workspace-targets">
          {targets.map(target => <li key={target.origin}><strong>{target.name}</strong><span>{target.origin}</span>{target.purpose ? <p>{target.purpose}</p> : null}</li>)}
        </ul> : !config && workspace.sites.length ? <ul className="workspace-targets">
          {workspace.sites.map((site, index) => <li key={index}><strong>{site.name}</strong><span>{site.url}</span></li>)}
        </ul> : <p className="muted">尚未設定目標網站。</p>}
      </div>
      {hasExclusions && config ? <div className="workspace-scope-group">
        <h3>排除範圍</h3>
        {config.exclusions.trim() ? <p className="workspace-scope-copy">{config.exclusions}</p> : null}
        {config.excludedOrigins.length ? <ul className="workspace-excluded-origins">{config.excludedOrigins.map(origin => <li key={origin}>{origin}</li>)}</ul> : null}
      </div> : null}
      <dl className="workspace-scope-meta">
        <div className="workspace-scope-url"><dt>預設測試網址</dt><dd>{workspace.defaultTestUrl || '尚未設定'}</dd></div>
        <div><dt>單次執行逾時</dt><dd>{number.format(workspace.timeoutMs / 1000)} 秒</dd></div>
        {config ? <>
          <div><dt>必要相依服務</dt><dd>{number.format(config.dependencies.length)} 個</dd></div>
          {config.testAccounts.length ? <div><dt>測試帳號</dt><dd>{number.format(config.testAccounts.length)} 組</dd></div>
            : <div><dt>登入角色</dt><dd>{number.format(config.loginRoles.length)} 個</dd></div>}
        </> : null}
      </dl>
    </div>
  </section>;
}
