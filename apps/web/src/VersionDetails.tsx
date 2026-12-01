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
    {loading ? <Loading text="正在載入版本明細…" /> : null}
    {error ? <Notice message={error} retry={retry} retryLabel="重新載入版本明細" /> : null}
    {version ? <>
      <div className="version-details-meta">
        <p><time dateTime={version.createdAt}>{formatDate(version.createdAt)}</time> · {scriptOriginLabel(version.scriptOrigin)}</p>
        <p className="version-id identifier">{version.id}</p>
        {version.workspaceSettings ? <p>版本固定設定 {version.workspaceSettings.revision} · 執行逾時 {version.workspaceSettings.timeoutMs.toLocaleString('zh-TW')} 毫秒</p> : null}
        {version.hasCustomReport ? <p>含客製報告設定</p> : null}
      </div>
      {api.draftCustomReport && version.editingSessionId && version.customReportPreviewId ? <VersionCustomReport api={api.draftCustomReport}
        apiBase={apiBase} testId={version.testId} sessionId={version.editingSessionId} previewId={version.customReportPreviewId} revision={version.revision} /> : null}
      {renderRunControls?.(version)}
      {version.scriptOrigin === 'ai' && version.editingSessionId ? <VersionConversation api={api} testId={version.testId} versionId={version.id} /> : null}
      <h3>與上一個發佈版本比較</h3>
      {previousVersionId === null ? <p className="muted">這是第一個已發佈版本。</p> : <>
        {previous.loading ? <Loading text="正在載入前一版…" /> : null}
        {previous.error ? <Notice message={previous.error} retry={previous.retry} retryLabel="重新載入前一版" /> : null}
        {previous.data ? <VersionChanges previous={previous.data} version={version} /> : null}
      </>}
      <h3>版本說明</h3>
      <VersionMarkdown text={version.description || '此版本尚無版本說明（舊資料）。'} />
      <details className="version-background">
        <summary>查看版本背景摘要</summary>
        <p className="summary-content">{version.backgroundSummary ?? '此版本尚無背景摘要（舊資料）。'}</p>
      </details>
      <details className="version-background">
        <summary>檢視完整腳本</summary>
        <pre className="code-view" tabIndex={0} aria-label={`revision ${version.revision} 腳本（唯讀）`}>{version.script || '（空腳本）'}</pre>
      </details>
    </> : null}
  </>;
}

function VersionCustomReport({ api, apiBase, testId, sessionId, previewId, revision }: {
  api: DraftCustomReportApi; apiBase: string; testId: string; sessionId: string; previewId: string; revision: number;
}) {
  const load = useCallback(async (signal: AbortSignal) => {
    const preview = await api.getPreview(testId, sessionId, previewId, signal);
    if (preview.draftRevision !== revision) throw new ApiError('採用時的預覽與此版本不符。', 'INVALID_RESPONSE');
    return preview;
  }, [api, testId, sessionId, previewId, revision]);
  const { data, loading, error, retry } = useResource(load);
  if (loading) return <Loading text="正在載入此版本採用的預覽…" />;
  if (error) return <Notice message={error} retry={retry} retryLabel="重新載入採用的預覽" />;
  const href = data && resolveCustomReportPreviewUrl(data, apiBase, window.location.href);
  return href ? <ReportLink reportUrl={href} apiBase={apiBase} label="查看此版本採用的客製報告預覽" />
    : <p className="muted">此版本採用的預覽目前無法開啟。</p>;
}

function VersionChanges({ version, previous }: { version: Version; previous: Version }) {
  const same = previous.script === version.script;
  const diff = useMemo(() => {
    const lines = same ? undefined : diffLines(previous.script, version.script);
    return lines ? { stats: diffStat(lines), lines: collapseDiff(lines) } : undefined;
  }, [same, previous.script, version.script]);

  return <div className="version-changes">
    <div className="version-change-meta">
      <p className="muted">revision {previous.revision} → revision {version.revision}{previous.workspaceSettings?.revision !== version.workspaceSettings?.revision ? ' · 設定有變更' : ''}</p>
      {diff ? <span className="artifact-meta"><span className="add">新增 {diff.stats.added} 行</span><span className="del">移除 {diff.stats.removed} 行</span></span> : null}
    </div>
    {same ? <p>兩版腳本相同。</p> : diff ? <pre className="diff" tabIndex={0} aria-label="腳本逐行差異">
      {diff.lines.map((line, index) => line.kind === 'skip'
        ? <span key={index} className="diff-line muted">略過 {line.count} 行未變更內容{'\n'}</span>
        : <span key={index} className={`diff-line ${line.kind}`}><i>{line.after ?? line.before}</i><b>{line.kind === 'add' ? '+' : line.kind === 'del' ? '−' : ' '}</b>{line.text || ' '}{'\n'}</span>)}
    </pre> : <div className="code-comparison">
      <div><h4>變更前 · revision {previous.revision}</h4><pre tabIndex={0}>{previous.script || '（空腳本）'}</pre></div>
      <div><h4>變更後 · revision {version.revision}</h4><pre tabIndex={0}>{version.script || '（空腳本）'}</pre></div>
    </div>}
  </div>;
}
