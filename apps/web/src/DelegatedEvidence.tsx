import { t } from './i18n';
import { useCallback, useState } from 'react';
import { formatDate, Loading, Notice } from './components';
import { useResource } from './hooks';
import { BLOCKED_REASON, EVIDENCE_REASON, EVIDENCE_STATUS } from './delegatedEvidenceText';
import type { DelegatedEvidenceApi } from './delegatedEvidenceTypes';

// Do not fetch evidence for every validation in a history page. The current
// plan still shows its evidence immediately, independently of the history.
export function HistoryEvidence({ api, runId }: { api: DelegatedEvidenceApi; runId: string }) {
  const [open, setOpen] = useState(false);
  if (!api.getRunEvidence) return null;
  return <details className="error-details" onToggle={event => setOpen(event.currentTarget.open)}>
    <summary>{t('review.validationMethodAndEvidence')}</summary>
    {open && <DelegatedEvidence api={api} runId={runId} showManaged />}
  </details>;
}

/** Shows how Whippet judged a delegated formal validation. Nothing here can adopt or publish a result. */
export function DelegatedEvidence({ api, runId, showManaged = false }: { api: DelegatedEvidenceApi; runId: string; showManaged?: boolean }) {
  const load = useCallback((signal: AbortSignal) => api.getRunEvidence ? api.getRunEvidence(runId, signal) : Promise.resolve(undefined), [api, runId]);
  const result = useResource(load);
  const view = result.data;
  if (result.loading) return <Loading text={t('review.loadValidationEvidence')} />;
  if (result.error) return <Notice message={t('review.couldNotLoadValidationEvidence')} retry={result.retry} />;
  if (!view) return null;
  if (!view.delegated) return showManaged ? <p className="muted">{t('review.thisValidationWasNotDelegatedTo')}</p> : null;
  const ev = view.evidence;
  const blocked = !view.evidenceAllowsPublish;
  return <section className="delegated-evidence" aria-label={t('review.formalValidationEvidenceFromTheAssigned')}>
    <h4>{t('review.formalValidationByTheAssignedAgent')}</h4>
    {!ev ? <p>{t('review.noEvidenceReceivedYet')}</p> : <>
      <p><strong>{EVIDENCE_STATUS[ev.status] ?? ev.status}</strong>{ev.reason ? t('review.valueFormat', { value: EVIDENCE_REASON[ev.reason] ?? t('review.reasonRecorded') }) : ''}</p>
      <p className="muted">{t('review.revision', { revision: ev.revision, date: formatDate(ev.createdAt), value: ev.invalidated ? t('review.noLongerValid') : '' })}</p>
      {ev.tests.length ? <ul className="evidence-tests">{ev.tests.map((test) => <li key={test.id}>{t('review.idValueFormat', { id: test.id, value: test.status === 'passed' ? t('common.passed') : test.status === 'failed' ? t('common.failed2') : t('review.skip') })}
        <ul>{test.assertions.map((a) => <li key={a.id}>{t('review.idValueFormat', { id: a.id, value: a.status === 'passed' ? t('common.passed') : a.status === 'failed' ? t('common.failed2') : t('review.skip') })}</li>)}</ul></li>)}</ul> : null}
    </>}
    {view.recheck ? <p>{t('review.managedReCheck', { value: view.recheck.status === 'succeeded' ? t('review.passed') : view.recheck.status === 'queued' || view.recheck.status === 'running' ? t('review.notFinished') : t('common.failed') })}</p> : null}
    {view.artifacts.length ? <p className="muted">{t('review.passedChecks', { count: view.artifacts.length, count2: view.artifacts.filter((a) => a.state === 'released').length })}</p> : null}
    <p className={blocked ? 'blocked-hint' : 'muted'}>{blocked ? t('review.thisEvidenceCannotBeUsedTo', { value: BLOCKED_REASON[view.blockedReason] ?? t('review.requirementsNotMet') }) : t('review.thisEvidenceMeetsThePublishingRequirements')}</p>
  </section>;
}
