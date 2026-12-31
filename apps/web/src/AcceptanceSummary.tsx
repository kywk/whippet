import { t } from './i18n';
import { useCallback, useEffect, useRef, useState } from 'react';
import { errorMessage, resolveReportUrl } from './api';
import { Notice, RunProblem, RunStatusBadge, StatusBadge, SuggestedTags } from './components';
import { CancelRunButton } from './TestActions';
import { VersionMarkdown } from './VersionMarkdown';
import { isActiveRun } from './types';
import type { Draft, EditingSession, Run, WhippetApi } from './types';

interface Props {
  api: WhippetApi; apiBase: string; testId: string; session: EditingSession; draft: Draft; runs: Run[]; blocked: boolean;
  onRun: (run: Run) => void; onRefresh: () => Promise<EditingSession | undefined>; onBusyChange: (busy: boolean) => void;
}

export function AcceptanceSummaryCard({ api, apiBase, testId, session, draft, runs, blocked, onRun, onRefresh, onBusyChange }: Props) {
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string>();
  const [requested, setRequested] = useState<Run>();
  const lock = useRef(false);
  const controller = useRef<AbortController | null>(null);
  const attempted = useRef(new Set<string>());
  const summary = session.summary;
  const matching = summary?.revision === draft.revision && summary.validationRunId === draft.validationRunId;
  const ready = session.status === 'active' && draft.validationStatus === 'succeeded' && Boolean(draft.validationRunId && resolveReportUrl(draft.reportUrl, apiBase, window.location.href));
  const key = `${session.id}:${session.contextRevision ?? ''}:${draft.revision}:${draft.validationRunId ?? ''}:${summary?.runId ?? 'none'}`;
  const statusRunId = requested?.id ?? summary?.runId;
  const run = runs.find((item) => item.id === statusRunId) ?? requested;
  const failed = matching && summary && ['failed', 'cancelled', 'timed_out', 'interrupted'].includes(summary.status);
  const valid = matching && summary?.status === 'succeeded' && summary.validForCurrentDraft && Boolean(summary.description?.trim() && summary.backgroundSummary?.trim());
  const running = Boolean((run && isActiveRun(run)) || (summary && ['queued', 'dispatched', 'running', 'collecting', 'cancelling'].includes(summary.status)));
  useEffect(() => { onBusyChange(pending); return () => onBusyChange(false); }, [pending, onBusyChange]);
  useEffect(() => () => controller.current?.abort(), []);
  useEffect(() => { setError(undefined); }, [key]);
  useEffect(() => { if (requested?.id === summary?.runId) setRequested(undefined); }, [requested?.id, summary?.runId]);

  const request = useCallback(async () => {
    if (lock.current || blocked || !ready || !draft.validationRunId) return;
    lock.current = true; attempted.current.add(key); setPending(true); setError(undefined);
    const requestController = new AbortController(); controller.current = requestController;
    try {
      const next = await api.requestSummary(testId, session.id, draft.revision, draft.validationRunId, requestController.signal);
      if (requestController.signal.aborted) return;
      setRequested(next); onRun(next); await onRefresh();
    } catch (cause) {
      if (!requestController.signal.aborted) {
        setError(t('editor.theSummaryIsNotResubmittedAutomatically', { errorMessage: errorMessage(cause) }));
        void onRefresh().catch(() => undefined);
      }
    } finally { if (!requestController.signal.aborted) setPending(false); lock.current = false; }
  }, [api, testId, session.id, draft.revision, draft.validationRunId, blocked, ready, key, onRun, onRefresh]);

  useEffect(() => {
    if (!ready || blocked || pending || running || failed || valid || error || attempted.current.has(key)) return;
    const timer = setTimeout(() => { void request(); }, 0);
    return () => clearTimeout(timer);
  }, [ready, blocked, pending, running, failed, valid, error, key, request]);

  return <section className="acceptance-summary" aria-labelledby="acceptance-summary-title">
    <div className="section-heading"><h4 id="acceptance-summary-title">{t('editor.acceptanceSummary')}</h4>{run ? <RunStatusBadge run={run} /> : summary ? <StatusBadge status={summary.status} /> : <span className="muted">{t('editor.notGeneratedYet')}</span>}</div>
    <p className="inline-hint">{t('editor.aCompletedSummaryStillHasTo')}</p>
    {!valid && !failed ? <p className="inline-hint">{t('editor.onceTheCurrentRevisionPassesValidation')}</p> : null}
    {error ? <Notice message={error} /> : null}
    {run ? <RunProblem run={run} /> : failed ? <RunProblem run={{ id: summary.runId, status: summary.status, kind: 'author', authorMode: 'summary' }} /> : null}
    {summary?.status === 'succeeded' ? <>
      {!valid ? <p className="blocked-hint">{t('editor.thisSummaryIsOutOfDate')}</p> : <p className="action-message">{t('editor.theAcceptanceSummaryIsReadyReview')}</p>}
      {summary.name ? <p className="summary-name">{t('editor.proposedName', { name: summary.name })}</p> : null}
      <h5>{t('editor.versionNotes')}</h5><VersionMarkdown text={summary.description || t('editor.noVersionNotesYet')} />
      <details><summary>{t('editor.viewBackgroundSummary')}</summary><p className="summary-content">{summary.backgroundSummary || t('editor.noBackgroundSummaryYet')}</p></details>
      {valid ? <SuggestedTags tags={summary.suggestedTags} /> : null}
    </> : null}
    {!ready ? <p className="muted">{t('editor.waitingForTheCurrentDraftTo')}</p> : null}
    {(!valid || (run && isActiveRun(run))) ? <div className="action-row">{!valid ? <button className="button secondary" disabled={!ready || blocked || pending || running} onClick={() => { void request(); }}>{pending ? t('editor.submittingSummary') : failed || error ? t('editor.retryAcceptanceSummary') : running ? t('editor.summaryInProgress') : t('editor.generateAcceptanceSummary')}</button> : null}
      {run ? <CancelRunButton api={api} run={run} onUpdated={onRun} /> : null}</div> : null}
  </section>;
}
