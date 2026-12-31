import { t } from './i18n';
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
  get pending() { return t('editor.runningATrialAndPreparingThe'); },
  get ready() { return t('editor.thePreviewIsReady'); },
  get partial() { return t('editor.someEvidenceIsMissingOpenThe'); },
  get unavailable() { return t('editor.theCustomReportCouldNotBe'); },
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
        const message = code === 'custom_report_preview_stale' ? t('editor.thisPreviewIsOutOfDate')
          : code === 'custom_report_preview_incomplete' ? t('editor.theTestOrRequiredEvidenceFor')
          : conflict ? t('editor.reviewTheReloadedDraftAndEvidence', { errorMessage: errorMessage(cause) }) : errorMessage(cause);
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
  if (stateResult.error) return <Notice message={stateResult.error} retry={stateResult.retry} retryLabel={t('editor.reloadCustomReportSettings')} />;
  if (!state && stateResult.data) return <Notice message={writeError?.message ?? t('editor.theDraftWasUpdatedOnAnother')} retry={onRefreshEditor} retryLabel={t('editor.reloadDraft')} />;
  if (!state?.validationReady) return writeError ? <Notice message={writeError.message} retry={onRefreshEditor} retryLabel={t('editor.reloadDraft')} /> : null;

  const showWriteError = writeError && (writeError.previousPreviewId === undefined || writeError.previousPreviewId === (state.latestPreviewId ?? null)) &&
    (writeError.adoptingPreviewId === undefined || writeError.adoptingPreviewId !== state.adoptedPreviewId);
  return <section className="artifact validation" aria-labelledby={titleId}>
    <div className="artifact-body">
      <h3 id={titleId} ref={title} tabIndex={-1}>{state.behaviorConfirmed ? t('editor.customReport') : t('editor.confirmScriptBehavior')}</h3>
      {showWriteError ? <Notice message={writeError.message} /> : null}
      {!state.behaviorConfirmed ? <>
        <p>{t('editor.reviewTheValidationResultForRevision', { draftRevision })}</p>
        <div className="action-row">
          <ReportLink reportUrl={validationReportUrl} apiBase={apiBase} label={t('editor.viewDraftValidationReport')} />
          <button type="button" className="button secondary compact" disabled={busy} onClick={() => { void write('confirm_behavior'); }}>{t('editor.scriptBehaviorIsCorrect')}</button>
        </div>
      </> : state.decision === 'undecided' ? <>
        <p role="status">{t('editor.setUpACustomReportFor')}</p>
        <div className="action-row">
          <button type="button" className="button primary compact" disabled={busy} onClick={() => { void write('configure'); }}>{t('editor.setUpReport')}</button>
          <button type="button" className="button secondary compact" disabled={busy} onClick={() => { void write('skip'); }}>{t('editor.skip')}</button>
        </div>
      </> : state.decision === 'skip' ? <>
        <p role="status">{t('editor.customReportSkippedYouCanStill')}</p>
        <div className="action-row"><button type="button" className="button quiet compact" disabled={busy} onClick={() => { void write('configure'); }}>{t('editor.setUpACustomReportInstead')}</button></div>
      </> : <>
        {candidate ? <EvidenceItems settings={candidate} />
          : <p>{t('editor.workOutTheEvidenceStepsTiming')}</p>}
        {previewId && previewLoading && !preview ? <p role="status">{t('editor.loadingPreview')}</p> : null}
        {previewId && previewError ? <Notice message={previewError} retry={retryPreview} retryLabel={t('editor.reloadPreview')} /> : null}
        {currentPreview ? <>
          <div className="validation-summary">
            <span>{t('editor.testResult')}</span><StatusBadge status={currentPreview.runStatus} />
            <span role="status">{running ? PREVIEW_STATUS.pending : currentPreview.status === 'partial' && !href ? t('editor.someEvidenceIsMissingSoThere') : PREVIEW_STATUS[currentPreview.status]}</span>
          </div>
          {href ? <div className="action-row"><ReportLink reportUrl={href} apiBase={apiBase} label={t('editor.openCustomReportPreview')} />
            {currentPreview.sourcePreviewId ? <span className="muted">{t('editor.usesEvidenceFromAnEarlierTrial')}</span> : null}</div> : null}
          {!running && currentPreview.reportUrl && !href ? <p role="status">{t('editor.thePreviewLinkCannotBeOpened')}</p> : null}
        </> : null}
        {candidate && !currentPreview ? <p>{sourcePreviewId ? t('editor.youCanUpdateThePreviewWith') : running ? t('editor.thePreviousPreviewIsStillRunning') : t('editor.aTrialRunExecutesThisRevisions')}</p> : null}
        {adopted ? <p role="status">{t('editor.thisPreviewIsInUseReview')}</p>
          : currentPreview && !running && !adoptable ? <p className="inline-hint">{t('editor.aPreviewCanBeUsedOnly')}</p> : null}
        <div className="action-row">
          {adopted ? <button type="button" className="button primary compact" disabled={busy} onClick={onShowPublish}>{t('editor.checkPublishingRequirements')}</button>
            : currentPreview && !running ? <button type="button" className="button primary compact" disabled={busy || !adoptable} onClick={() => { void write('adopt'); }}>{t('editor.useThisPreview')}</button> : null}
          {candidate && currentPreview?.status !== 'ready' ? <button type="button" className={`button ${currentPreview && !running ? 'secondary' : 'primary'} compact`} disabled={previewDisabled} onClick={() => { void write('preview'); }}>{sourcePreviewId ? t('editor.updatePreview') : currentPreview && !running ? t('editor.runTrialAgain') : t('editor.runTrialPreview')}</button> : null}
          {candidate ? <button type="button" className="button secondary compact" disabled={busy} onClick={onDiscuss}>{t('editor.adjustInConversation')}</button> : null}
          <button type="button" className="button quiet compact" disabled={busy} onClick={() => { void write('discard'); }}>{t('editor.discardCustomReport')}</button>
        </div>
      </>}
      {writing ? <p className="inline-hint" role="status">{t('editor.savingReportChange')}</p> : null}
    </div>
  </section>;
}

function EvidenceItems({ settings }: { settings: CustomReportSettings }) {
  if (settings.items.length === 0) return <p>{t('editor.thisReportShowsOnlyTheTest')}</p>;
  return <ol className="report-evidence-list" aria-label={t('editor.evidenceList')}>
    {settings.items.map((item) => <li key={item.id}>
      <strong>{item.title}</strong>
      <p className="muted"><code>{item.stepId}</code> · {item.timing === 'before' ? t('editor.beforeStep') : t('editor.afterStep')} · {item.capture === 'element' ? t('editor.elementScreenshot') : item.capture === 'page' ? t('editor.pageScreenshot') : t('editor.summary')}</p>
      {item.description ? <p>{item.description}</p> : null}
      {item.target ? <p>{t('editor.screenArea')}<code>{item.target}</code></p> : null}
      {item.highlight ? <p>{t('editor.highlight')}<code>{item.highlight}</code></p> : null}
    </li>)}
  </ol>;
}
