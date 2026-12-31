import { t } from './i18n';
import { useCallback, useEffect, useRef } from 'react';
import { Loading, Notice } from './components';
import { useResource } from './hooks';
import { ChevronRightIcon, RefreshIcon } from './icons';
import { RunHistory } from './RunHistory';
import { TestOverview } from './TestOverview';
import { VersionHistory } from './VersionHistory';
import { usePublishedVersion, useRunHistory, useVersionHistory } from './useTestHistory';
import type { Test, WhippetApi, WorkspaceDetail } from './types';
import './access.css';

const kindNames = { get test() { return t('shell.test'); }, usecase: 'Use Case', get module() { return t('shell.sharedStep'); } };

export function ArchivedTests({ api, workspace, onOpenTest }: { api: WhippetApi; workspace: WorkspaceDetail; onOpenTest: (test: Test) => void }) {
  const title = useRef<HTMLHeadingElement>(null);
  const load = useCallback((signal: AbortSignal) => api.listArchivedTests(workspace.id, signal), [api, workspace.id]);
  const tests = useResource(load);
  useEffect(() => { title.current?.focus(); }, []);
  return <section className="access-view" aria-labelledby="archive-title">
    <header className="ds-head">
      <div><p className="muted">{workspace.name}</p><h1 id="archive-title" className="ds-title" ref={title} tabIndex={-1}>{t('shell.archivedTests')}</h1></div>
      <button type="button" className="button secondary compact" disabled={tests.loading} onClick={tests.retry}><RefreshIcon />{t('common.reload')}</button>
    </header>
    {tests.loading ? <Loading text={t('shell.loadingArchivedTests')} /> : null}
    {tests.error ? <Notice message={tests.error} retry={tests.retry} /> : null}
    {tests.data?.length === 0 ? <p className="muted">{t('shell.noArchivedTests')}</p> : null}
    {tests.data?.length ? <ul className="access-list archive-list">
      {tests.data.map((test) => <li key={test.id}>
        <button type="button" onClick={() => onOpenTest(test)}>
          <span><strong>{test.name}</strong><span className="muted">{kindNames[test.kind ?? 'test']}</span></span>
          <ChevronRightIcon />
        </button>
      </li>)}
    </ul> : null}
  </section>;
}

export function ArchivedTestDetail({ api, apiBase, archivedTest, onReturn }: { api: WhippetApi; apiBase: string; archivedTest: Test; onReturn: () => void }) {
  const id = archivedTest.id;
  const loadTest = useCallback((signal: AbortSignal) => api.getTest(id, signal), [api, id]);
  const test = useResource(loadTest);
  const item = test.data ?? archivedTest;
  const release = usePublishedVersion(api, id, item.publishedVersionId);
  const versions = useVersionHistory(api, id);
  const history = useRunHistory(api, id, undefined, true);
  const title = useRef<HTMLHeadingElement>(null);
  useEffect(() => { title.current?.focus(); }, []);

  const runProps = (page: typeof history.formal) => ({
    api, apiBase, runs: page.runs, loading: page.loading, loadingMore: page.loadingMore, hasMore: page.hasMore, error: page.error, pollError: history.pollError,
    polling: history.polling, onRefresh: page.refresh, onRetry: page.retry, onLoadMore: page.loadMore,
  });

  return <div className="test-view">
    <header className="test-head"><div className="ds-head">
      <div className="test-title">
        <h1 className="ds-title" ref={title} tabIndex={-1}>{item.name}</h1>
        <div className="test-chips"><span className="ds-status">{t('common.archived')}</span></div>
      </div>
      <button type="button" className="button secondary compact" onClick={onReturn}>{t('shell.backToArchivedTests')}</button>
    </div></header>
    <div className="test-mode general-mode overview">
      {test.error ? <Notice message={test.error} retry={test.retry} /> : <TestOverview
        test={item} version={release.data} loading={test.loading || release.loading} versionError={release.error} onRefreshVersion={release.retry}
        tags={item.tags ?? []} workspaceTags={[]}
        runHistory={<><RunHistory {...runProps(history.formal)} group="formal" showReportChoice={(item.kind ?? 'test') === 'test'} />
          {history.editing.loading || history.editing.error || history.editing.runs.length ? <RunHistory {...runProps(history.editing)} group="editing" /> : null}</>}
        versionHistory={<VersionHistory api={api} apiBase={apiBase} versions={versions.items} runs={history.allRuns} publishedVersionId={item.publishedVersionId}
          loading={versions.loading} loadingMore={versions.loadingMore} hasMore={versions.hasMore} error={versions.error}
          onRefresh={() => { versions.refresh(); release.retry(); }} onRetry={versions.retry} onLoadMore={versions.loadMore} />}
      />}
    </div>
  </div>;
}
