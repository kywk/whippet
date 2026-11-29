import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { errorMessage } from './api';
import { scriptOriginLabel } from './capabilities';
import { formatDate, Loading, Notice, ReportLink } from './components';
import { collapseDiff, diffLines, diffStat } from './diff';
import { useResource } from './hooks';
import { VersionConversation } from './VersionConversation';
import { VersionMarkdown } from './VersionMarkdown';
import type { ActiveEditingSession, Draft, Run, Version, VersionSummary, WhippetApi } from './types';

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
}

export function VersionHistory({ api, apiBase, versions, runs, publishedVersionId, loading, loadingMore, hasMore, error, onRefresh, onRetry, onLoadMore,
  onEditDraft, onDiscardDraft, activeEditingSession, sessionBusy, knownDraft, editorGuarded, deletesTest }: Props) {
  const [viewing, setViewing] = useState<VersionSummary>();
  const versionsById = useMemo(() => new Map(versions.map((version) => [version.id, version])), [versions]);
  const runsById = useMemo(() => new Map(runs.map((run) => [run.id, run])), [runs]);
  const hasPublishedVersions = Boolean(publishedVersionId || versions.length);
  const showDraftControls = Boolean(onEditDraft && onDiscardDraft);
  const showVersions = hasPublishedVersions || !showDraftControls;

  return <section className="versions-section" aria-labelledby="versions-title">
    <div className="section-heading">
      <h2 id="versions-title">{showVersions ? <>版本歷史 <span className="count">{loading && versions.length === 0 ? '—' : versions.length}</span></> : '目前草稿'}</h2>
      {showVersions ? <button className="button secondary compact" disabled={loading} onClick={onRefresh}>重新整理版本</button> : null}
    </div>
    {showDraftControls && activeEditingSession ? <div className="draft-version-entry">
      <div className="version-heading">
        <strong>草稿{activeEditingSession.status === 'discarding' ? ' · 正在放棄' : ''}</strong>
        <div className="action-row">
          <button className="button secondary compact" disabled={sessionBusy} onClick={onEditDraft}>{activeEditingSession.status === 'discarding' ? '查看放棄進度' : '繼續修改'}</button>
          <button className="button quiet compact" disabled={sessionBusy || activeEditingSession.status === 'discarding'} onClick={onDiscardDraft}>{deletesTest ? '刪除測試…' : '刪除草稿'}</button>
        </div>
      </div>
      <p className="muted">{activeEditingSession.status === 'discarding' ? '等待本週期任務終止及資源回收。' : editorGuarded ? '切回編輯模式可接續未儲存的內容或進行中的操作。' : `草稿 revision ${knownDraft?.revision ?? activeEditingSession.draftRevision}，尚未發佈。`}</p>
    </div> : showDraftControls && activeEditingSession === undefined ? <p className="mode-empty">草稿狀態尚未確認，請重新載入編輯狀態。</p> : null}
    {showVersions && loading ? <Loading text="正在載入版本歷史…" /> : null}
    {error ? <Notice message={error} retry={onRetry} /> : null}
    {!hasPublishedVersions && !loading && !error && !showDraftControls ? <p className="muted">尚無已發佈版本。</p> : null}
    {!hasPublishedVersions && showDraftControls && activeEditingSession === null ? <p className="muted">開啟對話編輯來建立草稿。</p> : null}
    {versions.length ? <ol className="version-list" aria-label="已發佈版本">
      {versions.map((version) => {
        const previous = version.previousVersionId === null ? undefined : versionsById.get(version.previousVersionId);
        const current = version.id === publishedVersionId;
        const firstLine = version.description?.trim().split('\n', 1)[0]?.replace(/^#{1,6}\s+|^目的[：:]\s*/, '').replace(/^\*\*(.+)\*\*$/, '$1').trim();
        return <li key={version.id} className={current ? 'current-version' : undefined} data-version-id={version.id}>
          <div className="version-heading">
            <strong>revision {version.revision}</strong>
            {current ? <span className="chip ok">目前版本</span> : null}
            <time className="muted" dateTime={version.createdAt}>{formatDate(version.createdAt)}</time>
          </div>
          <p className="version-log-title">{firstLine || (version.previousVersionId === null ? '首次發佈' : '發佈測試版本')}</p>
          {previous ? <p className="version-log-meta">前一版 revision {previous.revision}</p>
            : version.previousVersionId === null && firstLine && firstLine !== '首次發佈' ? <p className="version-log-meta">首次發佈</p> : null}
          <div className="version-row-actions">
            <button className="button secondary compact" aria-label={`檢視版本 revision ${version.revision}`} aria-haspopup="dialog" onClick={() => setViewing(version)}>檢視版本</button>
            <VersionReport api={api} apiBase={apiBase} runId={version.validationRunId} run={version.validationRunId === null ? undefined : runsById.get(version.validationRunId)} />
          </div>
        </li>;
      })}
    </ol> : null}
    {hasMore ? <div className="history-pagination"><button className="button secondary compact" disabled={loading || loadingMore} onClick={onLoadMore}>{loadingMore ? '載入中…' : '載入更多版本'}</button></div> : null}
    {viewing ? <VersionDetails key={viewing.id} api={api} summary={viewing} current={viewing.id === publishedVersionId} onClose={() => setViewing(undefined)} /> : null}
  </section>;
}

function VersionDetails({ api, summary, current, onClose }: { api: WhippetApi; summary: VersionSummary; current: boolean; onClose: () => void }) {
  const { id, testId, previousVersionId } = summary;
  const loadVersion = useCallback((signal: AbortSignal) => api.getVersion(testId, id, signal), [api, testId, id]);
  const loadPrevious = useCallback((signal: AbortSignal) => previousVersionId === null ? Promise.resolve(undefined)
    : api.getVersion(testId, previousVersionId, signal), [api, testId, previousVersionId]);
  const { data: version, loading, error, retry } = useResource(loadVersion);
  const previous = useResource(loadPrevious);
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const dialog = ref.current;
    dialog?.showModal();
    return () => dialog?.close();
  }, []);
  function close() {
    ref.current?.close();
    onClose();
  }

  return <dialog ref={ref} className="version-details-dialog" aria-labelledby="version-details-title" onCancel={(event) => { event.preventDefault(); close(); }}>
    <div className="section-heading version-details-header">
      <h2 id="version-details-title">版本詳情 · revision {summary.revision}</h2>
      {current ? <span className="chip ok">目前版本</span> : null}
      <button className="button secondary compact" onClick={close}>關閉</button>
    </div>
    <div className="version-details-body">
      {loading ? <Loading text="正在載入版本明細…" /> : null}
      {error ? <Notice message={error} retry={retry} retryLabel="重新載入版本明細" /> : null}
      {version ? <>
        <div className="version-details-meta">
          <p><time dateTime={version.createdAt}>{formatDate(version.createdAt)}</time> · {scriptOriginLabel(version.scriptOrigin)}</p>
          <p className="version-id identifier">{version.id}</p>
          {version.workspaceSettings ? <p>版本固定設定 {version.workspaceSettings.revision} · 執行逾時 {version.workspaceSettings.timeoutMs.toLocaleString('zh-TW')} 毫秒</p> : null}
        </div>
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
    </div>
  </dialog>;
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

function VersionReport({ api, apiBase, runId, run }: { api: WhippetApi; apiBase: string; runId: string | null; run?: Run }) {
  const [fetched, setFetched] = useState<Run>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const controller = useRef<AbortController | null>(null);
  useEffect(() => () => controller.current?.abort(), []);
  const result = run?.reportUrl ? run : fetched ?? run;
  async function loadReport() {
    if (!runId) return;
    if (controller.current && !controller.current.signal.aborted && busy) return;
    const request = new AbortController(); controller.current = request;
    setBusy(true); setError(undefined);
    try { const next = await api.getRun(runId, request.signal); if (!request.signal.aborted) setFetched(next); }
    catch (cause) { if (!request.signal.aborted) setError(errorMessage(cause)); }
    finally { if (!request.signal.aborted) setBusy(false); }
  }
  if (runId === null) return <span className="muted">此歷史版本未保留驗證紀錄（舊版資料）</span>;
  return result?.reportUrl ? <ReportLink reportUrl={result.reportUrl} apiBase={apiBase} label="查看版本驗證報告" />
    : <div><button className="button quiet compact" disabled={busy} onClick={loadReport}>{busy ? '載入中…' : result ? '重新載入驗證報告' : '載入驗證報告'}</button>{error ? <Notice message={error} /> : null}</div>;
}
