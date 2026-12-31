import { t } from './i18n';
import { formatNumber } from './time';
import { useCallback, useId, useState } from 'react';
import { resolveReportUrl } from './api';
import { Loading, Notice, ReportLink } from './components';
import { useResource } from './hooks';
import { isBadStatus } from './trail';
import { isActiveRun } from './types';
import type { Run, RunArtifact, WhippetApi } from './types';

interface Props {
  api: WhippetApi;
  apiBase: string;
  run: Run;
}

export function RunArtifacts({ api, apiBase, run }: Props) {
  const [open, setOpen] = useState(false);
  const panelId = useId();
  const showFailureEvidence = isBadStatus(run.status);
  const expectsReport = run.customReportEnabled === true || Boolean(run.customReportUrl);
  if (isActiveRun(run) || (!expectsReport && !showFailureEvidence)) return null;
  const title = !expectsReport ? t('test.failureEvidence') : showFailureEvidence ? t('test.reportsAndAttachments') : t('test.customReport');
  const label = expectsReport ? t('test.view', { title }) : t('test.downloadFailureEvidence');
  return <div className="run-artifacts">
    <button className="button secondary compact" aria-expanded={open} aria-controls={panelId} onClick={() => setOpen((current) => !current)}>{label}</button>
    <section id={panelId} hidden={!open} className="artifact-panel" aria-label={t('test.forThisRun', { title })}>
      {open ? <>
        <h4>{title}</h4><details className="advanced-info"><summary>{t('common.moreDetails')}</summary>{t('test.taskId2', { id: run.id })}</details>
        <ArtifactList api={api} apiBase={apiBase} run={run} showFailureEvidence={showFailureEvidence} expectsReport={expectsReport} />
      </> : null}
    </section>
  </div>;
}

function ArtifactList({ api, apiBase, run, showFailureEvidence, expectsReport }: Props & { showFailureEvidence: boolean; expectsReport: boolean }) {
  const { id: runId, customReportStatus } = run;
  const load = useCallback((signal: AbortSignal) => api.getRunArtifacts(runId, signal), [api, runId]);
  const result = useResource(load);
  const report = result.data?.find((artifact) => artifact.kind === 'custom-report');
  const evidence = showFailureEvidence ? result.data?.filter((artifact) => /^data\/[0-9a-f]{40}\.(zip|md)$/.test(artifact.name)) : undefined;
  const reportMessage = customReportStatus === 'partial' ? t('test.theCustomReportsEvidenceIsIncomplete')
    : customReportStatus === 'unavailable' ? t('test.theCustomReportCouldNotBe') : undefined;
  return <>
    {result.loading ? <Loading text={showFailureEvidence && !expectsReport ? t('test.loadingFailureEvidence') : t('test.loadingAttachments')} /> : null}
    {result.error ? <Notice message={result.error} retry={result.retry} retryLabel={t('test.retryLoadingAttachments')} /> : null}
    {result.data ? <>
      {reportMessage ? <p className="inline-hint" role="status">{reportMessage}</p> : null}
      {report ? <CustomReportLink artifact={report} apiBase={apiBase} runId={runId} />
        : expectsReport && customReportStatus !== 'unavailable'
          ? <p className="artifact-empty" role="status">{t('test.noCustomReportToOpen')}</p> : null}
    </> : null}
    {showFailureEvidence ? <p className="artifact-help">{t('test.downloadTheTraceZipAndOpen')}</p> : null}
    {evidence?.length === 0 ? <p className="artifact-empty" role="status">{t('test.noZipOrMarkdownFailureEvidence')}</p> : null}
    {evidence?.length ? <ul className="artifact-list" aria-label={t('test.zipAndMarkdownDownloads')}>{evidence.map((artifact) => <ArtifactDownload key={artifact.name} artifact={artifact} apiBase={apiBase} />)}</ul> : null}
    {result.data ? <div className="artifact-footer"><p className="inline-hint">{t('test.onlySavedAttachmentsAreListedIf')}</p><button className="button quiet compact" disabled={result.loading} onClick={result.retry}>{t('test.reloadAttachments')}</button></div> : null}
  </>;
}

function CustomReportLink({ artifact, apiBase, runId }: { artifact: RunArtifact; apiBase: string; runId: string }) {
  const pageUrl = window.location.href;
  const href = resolveReportUrl(artifact.url, apiBase, pageUrl);
  const expected = resolveReportUrl(`runs/${encodeURIComponent(runId)}/artifacts/custom-report.html`, apiBase, pageUrl);
  if (!href || href !== expected || artifactMime(artifact) !== 'text/html') {
    return <p className="artifact-invalid" role="status">{t('test.theCustomReportAttachmentCannotBe')}</p>;
  }
  return <ReportLink reportUrl={href} apiBase={apiBase} label={t('test.openCustomReport')} />;
}

function ArtifactDownload({ artifact, apiBase }: { artifact: RunArtifact; apiBase: string }) {
  const zip = artifact.name.endsWith('.zip');
  const type = zip ? 'ZIP' : t('test.markdownMd');
  const validType = artifactMime(artifact) === (zip ? 'application/zip' : 'text/markdown');
  const href = resolveReportUrl(artifact.url, apiBase, window.location.href);
  const filename = artifact.name.slice(artifact.name.lastIndexOf('/') + 1);
  return <li>
    <div><p className="artifact-meta"><strong>{type}</strong><span>{formatSize(artifact.size)}</span></p><p className="artifact-name identifier">{artifact.name}</p></div>
    {href && validType ? <a className="report-link" href={href} download={filename} rel="noreferrer" aria-label={t('test.download', { filename })}>{zip ? t('test.downloadZip') : t('test.downloadMd')}</a>
      : <span className="artifact-invalid">{validType ? t('test.invalidDownloadLink') : t('test.attachmentTypeDoesNotMatchSo')}</span>}
  </li>;
}

function artifactMime(artifact: RunArtifact): string {
  return artifact.contentType.split(';')[0].trim().toLowerCase();
}

function formatSize(size: number): string {
  if (size < 1_024) return `${size} B`;
  const unit = size < 1_048_576 ? 'KiB' : 'MiB';
  const value = size / (unit === 'KiB' ? 1_024 : 1_048_576);
  return `${formatNumber(value, 1)} ${unit}`;
}
