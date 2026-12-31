import { t } from './i18n';
import { formatNumber } from './time';
import { useCallback, useMemo } from 'react';
import type { ReactNode } from 'react';
import { ApiError, resolveCustomReportPreviewUrl } from './api';
import { scriptOriginLabel } from './capabilities';
import { formatDate, Loading, Notice, ReportLink } from './components';
import { collapseDiff, diffLines, diffStat } from './diff';
import { useResource } from './hooks';
import { VersionConversation } from './VersionConversation';
import { VersionMarkdown } from './VersionMarkdown';
import type { DraftCustomReportApi, Version, VersionSummary, WhippetApi } from './types';

export function VersionDetails({ api, apiBase, summary, renderRunControls }: { api: WhippetApi; apiBase: string; summary: VersionSummary; renderRunControls?: (version: Version) => ReactNode }) {
  const { id, testId, previousVersionId } = summary;
  const loadVersion = useCallback((signal: AbortSignal) => api.getVersion(testId, id, signal), [api, testId, id]);
  const loadPrevious = useCallback((signal: AbortSignal) => previousVersionId === null ? Promise.resolve(undefined)
    : api.getVersion(testId, previousVersionId, signal), [api, testId, previousVersionId]);
  const { data: version, loading, error, retry } = useResource(loadVersion);
  const previous = useResource(loadPrevious);

  return <>
    {loading ? <Loading text={t('test.loadingVersionDetails')} /> : null}
    {error ? <Notice message={error} retry={retry} retryLabel={t('test.reloadVersionDetails')} /> : null}
    {version ? <>
      <div className="version-details-meta">
        <p><time dateTime={version.createdAt}>{formatDate(version.createdAt)}</time> · {scriptOriginLabel(version.scriptOrigin)}</p>
        <p className="version-id identifier">{version.id}</p>
        {version.workspaceSettings ? <p>{t('test.versionSettingsRunTimeoutMs', { revision: version.workspaceSettings.revision, value: formatNumber(version.workspaceSettings.timeoutMs) })}</p> : null}
        {version.hasCustomReport ? <p>{t('test.includesCustomReportSettings')}</p> : null}
      </div>
      {version.customReportPreviewId ? <VersionCustomReport api={api.draftCustomReport}
        apiBase={apiBase} testId={version.testId} sessionId={version.editingSessionId} previewId={version.customReportPreviewId} revision={version.revision} /> : null}
      {renderRunControls?.(version)}
      {version.scriptOrigin === 'ai' ? <VersionConversation api={api} testId={version.testId} versionId={version.id} /> : null}
      <h3>{t('test.comparedWithThePreviousPublishedVersion')}</h3>
      {previousVersionId === null ? <p className="muted">{t('test.thisIsTheFirstPublishedVersion')}</p> : <>
        {previous.loading ? <Loading text={t('test.loadingPreviousVersion')} /> : null}
        {previous.error ? <Notice message={previous.error} retry={previous.retry} retryLabel={t('test.reloadPreviousVersion')} /> : null}
        {previous.data ? <VersionChanges previous={previous.data} version={version} /> : null}
      </>}
      <h3>{t('test.versionNotes')}</h3>
      <VersionMarkdown text={version.description} />
      <details className="version-background">
        <summary>{t('test.viewVersionBackgroundSummary')}</summary>
        <p className="summary-content">{version.backgroundSummary}</p>
      </details>
      <details className="version-background">
        <summary>{t('test.viewFullScript')}</summary>
        <pre className="code-view" tabIndex={0} aria-label={t('test.revisionScriptReadOnly', { revision: version.revision })}>{version.script || t('test.emptyScript')}</pre>
      </details>
    </> : null}
  </>;
}

function VersionCustomReport({ api, apiBase, testId, sessionId, previewId, revision }: {
  api: DraftCustomReportApi; apiBase: string; testId: string; sessionId: string; previewId: string; revision: number;
}) {
  const load = useCallback(async (signal: AbortSignal) => {
    const preview = await api.getPreview(testId, sessionId, previewId, signal);
    if (preview.draftRevision !== revision) throw new ApiError(t('test.thePreviewUsedAtPublishingDoes'), 'INVALID_RESPONSE');
    return preview;
  }, [api, testId, sessionId, previewId, revision]);
  const { data, loading, error, retry } = useResource(load);
  if (loading) return <Loading text={t('test.loadingThePreviewUsedForThis')} />;
  if (error) return <Notice message={error} retry={retry} retryLabel={t('test.reloadPreviewUsed')} />;
  const href = data && resolveCustomReportPreviewUrl(data, apiBase, window.location.href);
  return href ? <ReportLink reportUrl={href} apiBase={apiBase} label={t('test.viewTheCustomReportPreviewUsed')} />
    : <p className="muted">{t('test.thePreviewUsedForThisVersion')}</p>;
}

function VersionChanges({ version, previous }: { version: Version; previous: Version }) {
  const same = previous.script === version.script;
  const diff = useMemo(() => {
    const lines = same ? undefined : diffLines(previous.script, version.script);
    return lines ? { stats: diffStat(lines), lines: collapseDiff(lines) } : undefined;
  }, [same, previous.script, version.script]);

  return <div className="version-changes">
    <div className="version-change-meta">
      <p className="muted">revision {previous.revision} → revision {version.revision}{previous.workspaceSettings?.revision !== version.workspaceSettings?.revision ? t('test.settingsChanged') : ''}</p>
      {diff ? <span className="artifact-meta"><span className="add">{t('test.added', { added: diff.stats.added })}</span><span className="del">{t('test.removed', { removed: diff.stats.removed })}</span></span> : null}
    </div>
    {same ? <p>{t('test.theScriptsInBothVersionsAre')}</p> : diff ? <pre className="diff" tabIndex={0} aria-label={t('test.lineByLineScriptChanges')}>
      {diff.lines.map((line, index) => line.kind === 'skip'
        ? <span key={index} className="diff-line muted">{t('test.unchangedSkipped', { count: line.count, value: '\n' })}</span>
        : <span key={index} className={`diff-line ${line.kind}`}><i>{line.after ?? line.before}</i><b>{line.kind === 'add' ? '+' : line.kind === 'del' ? '−' : ' '}</b>{line.text || ' '}{'\n'}</span>)}
    </pre> : <div className="code-comparison">
      <div><h4>{t('test.beforeRevision', { revision: previous.revision })}</h4><pre tabIndex={0}>{previous.script || t('test.emptyScript')}</pre></div>
      <div><h4>{t('test.afterRevision', { revision: version.revision })}</h4><pre tabIndex={0}>{version.script || t('test.emptyScript')}</pre></div>
    </div>}
  </div>;
}
