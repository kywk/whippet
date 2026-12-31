import { t } from './i18n';
import { lazy, useEffect, useMemo, useRef, useState } from 'react';
import type { ReactNode } from 'react';
import { errorMessage } from './api';
import { formatDate, Loading, Notice, ReportLink, SurfaceBoundary } from './components';
import type { ActiveEditingSession, Draft, Run, Version, VersionSummary, WhippetApi } from './types';

const VersionDetails = lazy(() => import('./VersionDetails').then(({ VersionDetails }) => ({ default: VersionDetails })));

interface Props {
  api: WhippetApi;
  apiBase: string;
  versions: VersionSummary[];
  runs: Run[];
  publishedVersionId?: string | null;
  loading: boolean;
  loadingMore: boolean;
  hasMore: boolean;
  error?: string;
  onRefresh: () => void;
  onRetry: () => void;
  onLoadMore: () => void;
  onEditDraft?: () => void;
  onDiscardDraft?: () => void;
  activeEditingSession?: ActiveEditingSession | null;
  sessionBusy?: boolean;
  knownDraft?: Draft;
  editorGuarded?: boolean;
  deletesTest?: boolean;
  renderRunControls?: (version: Version, onSubmitted: () => void) => ReactNode;
}

export function VersionHistory({ api, apiBase, versions, runs, publishedVersionId, loading, loadingMore, hasMore, error, onRefresh, onRetry, onLoadMore,
  onEditDraft, onDiscardDraft, activeEditingSession, sessionBusy, knownDraft, editorGuarded, deletesTest, renderRunControls }: Props) {
  const [viewing, setViewing] = useState<VersionSummary>();
  const versionsById = useMemo(() => new Map(versions.map((version) => [version.id, version])), [versions]);
  const runsById = useMemo(() => new Map(runs.map((run) => [run.id, run])), [runs]);
  const hasPublishedVersions = Boolean(publishedVersionId || versions.length);
  const showDraftControls = Boolean(onEditDraft && onDiscardDraft);
  const showVersions = hasPublishedVersions || !showDraftControls;

  return <section className="ds-panel versions-section" aria-labelledby="versions-title">
    <div className="ds-panel-head">
      <h2 id="versions-title">{showVersions ? <>{t('test.versionHistory')}<span className="count">{loading && versions.length === 0 ? '—' : versions.length}</span></> : t('test.currentDraft')}</h2>
      {showVersions ? <button className="button secondary compact" disabled={loading} onClick={onRefresh}>{t('test.refreshVersions')}</button> : null}
    </div>
    {showDraftControls && activeEditingSession ? <div className="draft-version-entry">
      <div className="version-heading">
        <strong>{t('test.draft', { value: activeEditingSession.status === 'discarding' ? t('test.discarding') : '' })}</strong>
        <div className="action-row">
          <button className="button secondary compact" disabled={sessionBusy} onClick={onEditDraft}>{activeEditingSession.status === 'discarding' ? t('test.viewDiscardProgress') : t('test.continueEditing2')}</button>
          <button className="button quiet compact" disabled={sessionBusy || activeEditingSession.status === 'discarding'} onClick={onDiscardDraft}>{deletesTest ? t('test.deleteTest2') : t('test.deleteDraft')}</button>
        </div>
      </div>
      <p className="muted">{activeEditingSession.status === 'discarding' ? t('test.waitingForThisSessionsTasksTo') : editorGuarded ? t('test.goBackToEditingToContinue') : t('test.draftVersionNotPublished', { value: knownDraft?.revision ?? activeEditingSession.draftRevision })}</p>
    </div> : showDraftControls && activeEditingSession === undefined ? <p className="mode-empty">{t('test.theDraftStatusIsNotConfirmed2')}</p> : null}
    {showVersions && loading ? <Loading text={t('test.loadingVersionHistory')} /> : null}
    {error ? <Notice message={error} retry={onRetry} /> : null}
    {!hasPublishedVersions && !loading && !error && !showDraftControls ? <p className="muted">{t('test.noPublishedVersionsYet')}</p> : null}
    {!hasPublishedVersions && showDraftControls && activeEditingSession === null ? <p className="muted">{t('test.openTheConversationEditorToCreate')}</p> : null}
    {versions.length ? <ol className="version-list" aria-label={t('test.publishedVersions')}>
      {versions.map((version) => {
        const previous = version.previousVersionId === null ? undefined : versionsById.get(version.previousVersionId);
        const current = version.id === publishedVersionId;
        const firstLine = version.description?.trim().split('\n', 1)[0]?.replace(/^#{1,6}\s+|^目的[：:]\s*/, '').replace(/^\*\*(.+)\*\*$/, '$1').trim();
        return <li key={version.id} className={current ? 'current-version' : undefined} data-version-id={version.id}>
          <div className="version-heading">
            <strong>{t('test.version2', { revision: version.revision })}</strong>
            {current ? <span className="ds-status" data-tone="success">{t('test.currentVersion')}</span> : null}
            {version.hasCustomReport ? <span className="ds-status">{t('test.includesCustomReportSettings')}</span> : null}
            <time className="muted" dateTime={version.createdAt}>{formatDate(version.createdAt)}</time>
          </div>
          <p className="version-log-title">{firstLine || (version.previousVersionId === null ? t('test.firstPublish') : t('test.publishedATestVersion'))}</p>
          {previous ? <p className="version-log-meta">{t('test.previousVersionVersion', { revision: previous.revision })}</p>
            : version.previousVersionId === null && firstLine && firstLine !== t('test.firstPublish') ? <p className="version-log-meta">{t('test.firstPublish')}</p> : null}
          <div className="version-row-actions">
            <button className="button secondary compact" aria-label={t('test.viewVersion', { revision: version.revision })} aria-haspopup="dialog" onClick={() => setViewing(version)}>{t('test.viewVersion2')}</button>
            {version.validationRunId ? <VersionReport api={api} apiBase={apiBase} runId={version.validationRunId} run={runsById.get(version.validationRunId)} /> : null}
          </div>
        </li>;
      })}
    </ol> : null}
    {hasMore ? <div className="history-pagination"><button className="button secondary compact" disabled={loading || loadingMore} onClick={onLoadMore}>{loadingMore ? t('test.loading2') : t('test.loadMoreVersions')}</button></div> : null}
    {viewing ? <VersionDetailsDialog key={viewing.id} api={api} apiBase={apiBase} summary={viewing} current={viewing.id === publishedVersionId} renderRunControls={renderRunControls} onClose={() => setViewing(undefined)} /> : null}
  </section>;
}

function VersionDetailsDialog({ api, apiBase, summary, current, renderRunControls, onClose }: {
  api: WhippetApi; apiBase: string; summary: VersionSummary; current: boolean; renderRunControls?: Props['renderRunControls']; onClose: () => void;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const dialog = ref.current;
    dialog?.showModal();
    return () => dialog?.close();
  }, []);
  function close() {
    if (!ref.current?.open) return;
    ref.current.close();
    onClose();
  }

  return <dialog ref={ref} className="version-details-dialog" aria-labelledby="version-details-title" onCancel={(event) => { event.preventDefault(); close(); }}>
    <div className="section-heading version-details-header">
      <h2 id="version-details-title">{t('test.versionDetailsVersion', { revision: summary.revision })}</h2>
      {current ? <span className="ds-status" data-tone="success">{t('test.currentVersion')}</span> : null}
      <button className="button secondary compact" onClick={close}>{t('test.close')}</button>
    </div>
    <div className="version-details-body">
      <SurfaceBoundary loadingText={t('test.loadingVersionDetails')}>
        <VersionDetails api={api} apiBase={apiBase} summary={summary} renderRunControls={renderRunControls ? (version) => renderRunControls(version, close) : undefined} />
      </SurfaceBoundary>
    </div>
  </dialog>;
}

function VersionReport({ api, apiBase, runId, run }: { api: WhippetApi; apiBase: string; runId: string; run?: Run }) {
  const [fetched, setFetched] = useState<Run>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const controller = useRef<AbortController | null>(null);
  useEffect(() => () => controller.current?.abort(), []);
  const result = run?.reportUrl ? run : fetched ?? run;
  async function loadReport() {
    if (controller.current && !controller.current.signal.aborted && busy) return;
    const request = new AbortController(); controller.current = request;
    setBusy(true); setError(undefined);
    try { const next = await api.getRun(runId, request.signal); if (!request.signal.aborted) setFetched(next); }
    catch (cause) { if (!request.signal.aborted) setError(errorMessage(cause)); }
    finally { if (!request.signal.aborted) setBusy(false); }
  }
  return result?.reportUrl ? <ReportLink reportUrl={result.reportUrl} apiBase={apiBase} label={t('test.viewVersionValidationReport')} />
    : <div><button className="button quiet compact" disabled={busy} onClick={loadReport}>{busy ? t('test.loading2') : result ? t('test.reloadValidationReport') : t('test.loadValidationReport')}</button>{error ? <Notice message={error} /> : null}</div>;
}
