import { useCallback, useEffect, useId, useRef, useState } from 'react';
import { ApiError, errorMessage, resolveCustomReportPreviewUrl } from './api';
import { Notice, ReportLink, StatusBadge } from './components';
import { useResource } from './hooks';
import { isActiveRun } from './types';
import type { CustomReportDecision, CustomReportPreview, CustomReportSettings, DraftCustomReportApi } from './types';

interface Props {
  api: DraftCustomReportApi;
  apiBase: string;
  testId: string;
  sessionId: string;
  draftRevision: number;
  validationReportUrl?: string;
  visible: boolean;
  disabled: boolean;
  refreshKey: string;
  onWritingChange: (writing: boolean) => void;
  onRefreshRuns: () => void;
  onRefreshEditor: () => void;
  onDiscuss: () => void;
  onShowPublish: () => void;
}

const PREVIEW_STATUS: Record<CustomReportPreview['status'], string> = {
  pending: '正在試跑並準備預覽…',
  ready: '預覽已就緒。',
  partial: '部分取證缺漏，請開啟預覽查看已保存內容及原因。',
  unavailable: '客製報告未能產生。',
};

function sameEvidence(candidate: CustomReportSettings, preview: CustomReportSettings) {
  if (candidate.items.length !== preview.items.length) return false;
  const previous = new Map(preview.items.map((item) => [item.id, item]));
  return candidate.items.every((item) => {
    const saved = previous.get(item.id);
    return saved && item.stepId === saved.stepId && item.timing === saved.timing && item.capture === saved.capture &&
      (item.target ?? '') === (saved.target ?? '') && (item.highlight ?? '') === (saved.highlight ?? '');
  });
}

export function CustomReportConversation({ api, apiBase, testId, sessionId, draftRevision, validationReportUrl, visible, disabled, refreshKey,
  onWritingChange, onRefreshRuns, onRefreshEditor, onDiscuss, onShowPublish }: Props) {
  const titleId = useId();
  const title = useRef<HTMLHeadingElement>(null);
  const request = useRef<AbortController | null>(null);
  const lastRequest = useRef<{ action: 'preview' | 'adopt'; stateRevision: number; previewId?: string; id: string } | undefined>(undefined);
  const [writing, setWriting] = useState(false);
  const [writeError, setWriteError] = useState<{ message: string; previousPreviewId?: string | null; adoptingPreviewId?: string }>();
  useEffect(() => () => {
    if (request.current) {
      request.current.abort();
      onWritingChange(false);
    }
  }, [onWritingChange]);

  const readState = useCallback(async (signal: AbortSignal) => {
    if (!visible) return undefined;
    try {
      return await api.getState(testId, sessionId, signal);
    } catch (cause) {
      if (cause instanceof ApiError && cause.status === 404) return undefined;
      throw cause;
    }
  }, [api, testId, sessionId, visible, refreshKey]);
  const stateResult = useResource(readState, true);
  const state = stateResult.data?.draftRevision === draftRevision ? stateResult.data : undefined;
  const candidate = state?.decision === 'configure' ? state.candidate : undefined;
  const previewId = candidate ? state?.latestPreviewId : undefined;
  const readPreview = useCallback((signal: AbortSignal) => visible && previewId
    ? api.getPreview(testId, sessionId, previewId, signal) : Promise.resolve(undefined), [api, testId, sessionId, visible, previewId]);
  const { data: previewData, loading: previewLoading, error: previewError, retry: retryPreview } = useResource(readPreview, true);
  const preview = previewData?.id === previewId && previewData?.draftRevision === draftRevision ? previewData : undefined;
  const running = Boolean(preview && (preview.status === 'pending' || isActiveRun({ status: preview.runStatus })));
  useEffect(() => {
    if (!visible || !running || previewLoading || previewError) return;
    const timer = setTimeout(retryPreview, 2_000);
    return () => clearTimeout(timer);
  }, [visible, running, previewLoading, previewError, retryPreview]);

  const evidenceMatches = Boolean(candidate && preview && sameEvidence(candidate, preview.settings));
  const currentPreview = evidenceMatches && candidate && preview && candidate.items.every((item, index) => {
    const saved = preview.settings.items[index];
    return item.id === saved.id && item.title === saved.title && (item.description ?? '') === (saved.description ?? '');
  }) ? preview : undefined;
  const sourcePreviewId = evidenceMatches && !currentPreview && !running && preview?.indexUrl ? preview.id : undefined;
  const busy = disabled || writing || stateResult.loading;
  const previewDisabled = busy || running || Boolean(previewId && !preview);
  const href = currentPreview && !running ? resolveCustomReportPreviewUrl(currentPreview, apiBase, window.location.href) : undefined;
  const adopted = Boolean(currentPreview && currentPreview.id === state?.adoptedPreviewId);
  const adoptable = Boolean(state?.validationReady && currentPreview?.status === 'ready' && currentPreview.runStatus === 'succeeded' && href && !adopted);

  function requestIdFor(action: 'preview' | 'adopt', stateRevision: number, previewId?: string) {
    const previous = lastRequest.current;
    if (previous?.action === action && previous.stateRevision === stateRevision && previous.previewId === previewId) return previous.id;
    const id = crypto.randomUUID();
    lastRequest.current = { action, stateRevision, previewId, id };
    return id;
  }

  async function write(action: CustomReportDecision | 'preview' | 'adopt') {
    if (!state || busy || request.current || (action === 'preview' && (!candidate || previewDisabled))) return;
    if (action === 'adopt' && !adoptable) return;
    const controller = new AbortController();
    request.current = controller;
    setWriting(true); onWritingChange(true); setWriteError(undefined);
    const revision = { revision: state.draftRevision, stateRevision: state.stateRevision };
    try {
      if (action === 'preview') {
        const requestId = requestIdFor(action, state.stateRevision, sourcePreviewId);
        await api.createPreview(testId, sessionId, { ...revision, requestId, sourcePreviewId }, controller.signal);
        if (controller.signal.aborted) return;
        stateResult.retry(); onRefreshRuns();
      } else {
        let next;
        if (action === 'adopt') {
          if (!currentPreview) return;
          const previewId = currentPreview.id;
          const requestId = requestIdFor(action, state.stateRevision, previewId);
          next = await api.adopt(testId, sessionId, { ...revision, previewId, requestId }, controller.signal);
        } else {
          next = await api.decide(testId, sessionId, { ...revision, action }, controller.signal);
        }
        if (controller.signal.aborted) return;
        stateResult.updateData((current) => current && current.stateRevision > next.stateRevision ? current : next);
        if (action === 'configure') onDiscuss();
        else title.current?.focus({ preventScroll: true });
      }
    } catch (cause) {
      if (!controller.signal.aborted) {
        const code = cause instanceof ApiError ? cause.code : undefined;
        const conflict = code === 'conflict' || code === 'custom_report_preview_stale' || code === 'custom_report_preview_incomplete';
        const unknownOutcome = !(cause instanceof ApiError) || cause.status === 0 || cause.status >= 500;
        const message = code === 'custom_report_preview_stale' ? '這份預覽已過期。請依目前草稿與設定重新製作預覽。'
          : code === 'custom_report_preview_incomplete' ? '這份預覽的測試或必要取證尚未完成。請檢視結果後重新試跑。'
          : conflict ? `請檢視重新載入的草稿與取證狀態，再決定是否重試。${errorMessage(cause)}` : errorMessage(cause);
        setWriteError({
          message,
          previousPreviewId: action === 'preview' && unknownOutcome ? state.latestPreviewId ?? null : undefined,
          adoptingPreviewId: action === 'adopt' && unknownOutcome ? currentPreview?.id : undefined,
        });
        stateResult.retry();
        if (conflict && previewId) retryPreview();
        if (action === 'preview' && unknownOutcome) onRefreshRuns();
      }
    } finally {
      if (!controller.signal.aborted) { setWriting(false); onWritingChange(false); }
      request.current = null;
    }
  }

  if (!visible) return null;
  if (stateResult.error) return <Notice message={stateResult.error} retry={stateResult.retry} retryLabel="重新載入客製報告設定" />;
  if (!state && stateResult.data) return <Notice message={writeError?.message ?? '其他頁面已更新草稿，請重新載入目前的 revision。'} retry={onRefreshEditor} retryLabel="重新載入草稿" />;
  if (!state?.validationReady) return writeError ? <Notice message={writeError.message} retry={onRefreshEditor} retryLabel="重新載入草稿" /> : null;

  const showWriteError = writeError && (writeError.previousPreviewId === undefined || writeError.previousPreviewId === (state.latestPreviewId ?? null)) &&
    (writeError.adoptingPreviewId === undefined || writeError.adoptingPreviewId !== state.adoptedPreviewId);
  return <section className="artifact validation" aria-labelledby={titleId}>
    <div className="artifact-body">
      <h3 id={titleId} ref={title} tabIndex={-1}>{state.behaviorConfirmed ? '客製報告' : '確認腳本行為'}</h3>
      {showWriteError ? <Notice message={writeError.message} /> : null}
      {!state.behaviorConfirmed ? <>
        <p>請檢視 revision {draftRevision} 的驗證結果，確認腳本行為符合預期。</p>
        <div className="action-row">
          <ReportLink reportUrl={validationReportUrl} apiBase={apiBase} label="查看草稿驗證報告" />
          <button type="button" className="button secondary compact" disabled={busy} onClick={() => { void write('confirm_behavior'); }}>確認腳本行為正確</button>
        </div>
      </> : state.decision === 'undecided' ? <>
        <p role="status">要為這份測試設定客製報告嗎？</p>
        <div className="action-row">
          <button type="button" className="button primary compact" disabled={busy} onClick={() => { void write('configure'); }}>設定報告</button>
          <button type="button" className="button secondary compact" disabled={busy} onClick={() => { void write('skip'); }}>略過</button>
        </div>
      </> : state.decision === 'skip' ? <>
        <p role="status">已略過客製報告。可照常檢視發佈資格。</p>
        <div className="action-row"><button type="button" className="button quiet compact" disabled={busy} onClick={() => { void write('configure'); }}>改為設定客製報告</button></div>
      </> : <>
        {candidate ? <EvidenceItems settings={candidate} />
          : <p>在下方與 AI 確認取證步驟、前後時機、畫面範圍、框選目標和呈現順序。也可以只保留摘要。</p>}
        {previewId && previewLoading && !preview ? <p role="status">正在載入預覽…</p> : null}
        {previewId && previewError ? <Notice message={previewError} retry={retryPreview} retryLabel="重新載入預覽" /> : null}
        {currentPreview ? <>
          <div className="validation-summary">
            <span>測試結果</span><StatusBadge status={currentPreview.runStatus} />
            <span role="status">{running ? PREVIEW_STATUS.pending : currentPreview.status === 'partial' && !href ? '部分取證缺漏，目前沒有可開啟的預覽。' : PREVIEW_STATUS[currentPreview.status]}</span>
          </div>
          {href ? <div className="action-row"><ReportLink reportUrl={href} apiBase={apiBase} label="開啟客製報告預覽" />
            {currentPreview.sourcePreviewId ? <span className="muted">沿用先前的試跑證據</span> : null}</div> : null}
          {!running && currentPreview.reportUrl && !href ? <p role="status">預覽連結無法開啟。</p> : null}
        </> : null}
        {candidate && !currentPreview ? <p>{sourcePreviewId ? '可用同一次試跑的證據更新預覽。' : running ? '上一份預覽仍在試跑。' : '試跑會實際重跑此 revision 的測試，並依上述設定取證。'}</p> : null}
        {adopted ? <p role="status">已採用這份預覽。請檢視驗證與摘要後確認發佈。</p>
          : currentPreview && !running && !adoptable ? <p className="inline-hint">測試通過且必要證據齊全時，才可採用預覽。</p> : null}
        <div className="action-row">
          {adopted ? <button type="button" className="button primary compact" disabled={busy} onClick={onShowPublish}>檢視發佈條件</button>
            : currentPreview && !running ? <button type="button" className="button primary compact" disabled={busy || !adoptable} onClick={() => { void write('adopt'); }}>採用此預覽</button> : null}
          {candidate && currentPreview?.status !== 'ready' ? <button type="button" className={`button ${currentPreview && !running ? 'secondary' : 'primary'} compact`} disabled={previewDisabled} onClick={() => { void write('preview'); }}>{sourcePreviewId ? '更新預覽' : currentPreview && !running ? '重新試跑' : '試跑預覽'}</button> : null}
          {candidate ? <button type="button" className="button secondary compact" disabled={busy} onClick={onDiscuss}>在對話中調整</button> : null}
          <button type="button" className="button quiet compact" disabled={busy} onClick={() => { void write('discard'); }}>放棄客製報告</button>
        </div>
      </>}
      {writing ? <p className="inline-hint" role="status">正在儲存報告操作…</p> : null}
    </div>
  </section>;
}

function EvidenceItems({ settings }: { settings: CustomReportSettings }) {
  if (settings.items.length === 0) return <p>此報告只呈現測試摘要。</p>;
  return <ol className="report-evidence-list" aria-label="取證清單">
    {settings.items.map((item) => <li key={item.id}>
      <strong>{item.title}</strong>
      <p className="muted"><code>{item.stepId}</code> · {item.timing === 'before' ? '步驟前' : '步驟後'} · {item.capture === 'element' ? '元素截圖' : item.capture === 'page' ? '頁面截圖' : '摘要'}</p>
      {item.description ? <p>{item.description}</p> : null}
      {item.target ? <p>畫面範圍 <code>{item.target}</code></p> : null}
      {item.highlight ? <p>框選 <code>{item.highlight}</code></p> : null}
    </li>)}
  </ol>;
}
