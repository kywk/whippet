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
  const title = !expectsReport ? '失敗證據附件' : showFailureEvidence ? '報告與附件' : '客製報告';
  const label = expectsReport ? `查看${title}` : '下載失敗證據';
  return <div className="run-artifacts">
    <button className="button secondary compact" aria-expanded={open} aria-controls={panelId} onClick={() => setOpen((current) => !current)}>{label}</button>
    <section id={panelId} hidden={!open} className="artifact-panel" aria-label={`執行紀錄的${title}`}>
      {open ? <>
        <h4>{title}</h4><details className="advanced-info"><summary>進階資訊</summary>任務編號 {run.id}</details>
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
  const reportMessage = customReportStatus === 'partial' ? '客製報告的證據不完整。'
    : customReportStatus === 'unavailable' ? '客製報告未能產生。' : undefined;
  return <>
    {result.loading ? <Loading text={showFailureEvidence && !expectsReport ? '正在載入失敗證據附件…' : '正在載入附件…'} /> : null}
    {result.error ? <Notice message={result.error} retry={result.retry} retryLabel="重試載入附件" /> : null}
    {result.data ? <>
      {reportMessage ? <p className="inline-hint" role="status">{reportMessage}</p> : null}
      {report ? <CustomReportLink artifact={report} apiBase={apiBase} runId={runId} />
        : expectsReport && customReportStatus !== 'unavailable'
          ? <p className="artifact-empty" role="status">目前沒有可開啟的客製報告。</p> : null}
    </> : null}
    {showFailureEvidence ? <p className="artifact-help">Trace ZIP 請下載後，使用本機 Playwright Trace Viewer 開啟。Markdown 也會下載為檔案。</p> : null}
    {evidence?.length === 0 ? <p className="artifact-empty" role="status">未取得 ZIP／Markdown 失敗證據；請以這次執行狀態與報告判讀結果。</p> : null}
    {evidence?.length ? <ul className="artifact-list" aria-label="ZIP 與 Markdown 下載清單">{evidence.map((artifact) => <ArtifactDownload key={artifact.name} artifact={artifact} apiBase={apiBase} />)}</ul> : null}
    {result.data ? <div className="artifact-footer"><p className="inline-hint">只列已保存的附件；若執行尚未完成，可稍後手動重新載入。</p><button className="button quiet compact" disabled={result.loading} onClick={result.retry}>重新載入附件</button></div> : null}
  </>;
}

function CustomReportLink({ artifact, apiBase, runId }: { artifact: RunArtifact; apiBase: string; runId: string }) {
  const pageUrl = window.location.href;
  const href = resolveReportUrl(artifact.url, apiBase, pageUrl);
  const expected = resolveReportUrl(`runs/${encodeURIComponent(runId)}/artifacts/custom-report.html`, apiBase, pageUrl);
  if (!href || href !== expected || artifactMime(artifact) !== 'text/html') {
    return <p className="artifact-invalid" role="status">客製報告附件無法開啟。</p>;
  }
  return <ReportLink reportUrl={href} apiBase={apiBase} label="開啟客製報告" />;
}

function ArtifactDownload({ artifact, apiBase }: { artifact: RunArtifact; apiBase: string }) {
  const zip = artifact.name.endsWith('.zip');
  const type = zip ? 'ZIP' : 'Markdown（MD）';
  const validType = artifactMime(artifact) === (zip ? 'application/zip' : 'text/markdown');
  const href = resolveReportUrl(artifact.url, apiBase, window.location.href);
  const filename = artifact.name.slice(artifact.name.lastIndexOf('/') + 1);
  return <li>
    <div><p className="artifact-meta"><strong>{type}</strong><span>{formatSize(artifact.size)}</span></p><p className="artifact-name identifier">{artifact.name}</p></div>
    {href && validType ? <a className="report-link" href={href} download={filename} rel="noreferrer" aria-label={`下載 ${filename}`}>{zip ? '下載 ZIP' : '下載 MD'}</a>
      : <span className="artifact-invalid">{validType ? '下載連結無效' : '附件類型不符，無法下載'}</span>}
  </li>;
}

function artifactMime(artifact: RunArtifact): string {
  return artifact.contentType.split(';')[0].trim().toLowerCase();
}

function formatSize(size: number): string {
  if (size < 1_024) return `${size} B`;
  const unit = size < 1_048_576 ? 'KiB' : 'MiB';
  const value = size / (unit === 'KiB' ? 1_024 : 1_048_576);
  return `${value.toLocaleString('zh-TW', { maximumFractionDigits: 1 })} ${unit}`;
}
