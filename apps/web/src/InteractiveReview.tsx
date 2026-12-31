import { t } from './i18n';
import { createContext, useCallback, useContext, useEffect, useRef, useState } from 'react';
import { ApiError } from './api';
import { ApprovalDelivery } from './ExternalApproval';
import { formatDate, Loading, Notice } from './components';
import { useResource } from './hooks';
import type { ExternalAction, EditingSession, InteractiveReview, Plan, WhippetApi } from './types';
import './interactive-review.css';

export const ReviewContext = createContext<{ userId: string; reviewSession?: string; reviewEpoch?: number; refreshReviews?: () => void }>({ userId: '' });

export function readReviewLink() {
  const params = new URLSearchParams(location.search);
  const reviewId = params.get('interactiveReviewId');
  const workspaceId = params.get('workspaceId');
  if (reviewId && workspaceId && !['.', '..'].includes(reviewId)) return { workspaceId, reviewId };
}

export function ReviewEntry({ api, userId, workspaceId, reviewId, workspaceName, onClose }: {
  api: WhippetApi; userId: string; workspaceId: string; reviewId: string; workspaceName?: string;
  onClose: (review?: InteractiveReview) => void;
}) {
  const load = useCallback((signal: AbortSignal) => {
    if (!workspaceName) return Promise.reject(new Error(t('review.workspaceNotFoundOrYouDo')));
    return api.interactiveReview(workspaceId, userId, { reviewId }, signal);
  }, [api, workspaceId, workspaceName, userId, reviewId]);
  const { data, error, loading, retry, updateData } = useResource(load);
  const request = useRef<AbortController | null>(null);
  const [pending, setPending] = useState(false);
  const [problem, setProblem] = useState('');
  useEffect(() => () => request.current?.abort(), []);
  async function choose(choice: 'reuse' | 'continue') {
    if (request.current || !data || problem) return;
    const controller = new AbortController();
    request.current = controller;
    setPending(true);
    try {
      const next = await api.interactiveReview(workspaceId, userId, { reviewId, choice }, controller.signal);
      if (choice === 'reuse' ? next.status !== 'reused' || next.testId !== data.similarTestId :
          next.status !== 'draft' || !next.editingSessionId) throw new Error();
      if (!controller.signal.aborted) updateData(() => next);
    } catch {
      if (!controller.signal.aborted) setProblem(t('review.couldNotConfirmYourChoiceCheck'));
    } finally {
      request.current = null;
      if (!controller.signal.aborted) setPending(false);
    }
  }
  const waiting = data?.status === 'review_required';
  useEffect(() => {
    if (data?.testId && data.editingSessionId && !waiting) onClose(data);
  }, [data, waiting, onClose]);
  return <main className="review-entry">
    <section>
      <p className="muted">{t('review.externalAiProposal', { workspaceName })}</p>
      <h1>{waiting ? t('review.confirmSimilarTest') : t('review.reviewTestProposal')}</h1>
      {loading && <Loading text={t('review.loadingProposal')} />}
      {(error || problem) && <Notice message={error || problem} retry={() => { setProblem(''); retry(); }} />}
      {data && <>
        <h2>{data.name}</h2>
        <p>{data.description}</p>
        {waiting ? <>
          <p>{t('review.similarTest', { value: data.similarName || data.similarTestId })}</p>
          <p>{t('review.usingTheExistingTestOpensIt')}</p>
          <div className="action-row">
            <button className="button secondary" disabled={pending || !!problem || !data.similarTestId} onClick={() => void choose('reuse')}>{t('review.useExistingTest')}</button>
            <button className="button secondary" disabled={pending || !!problem} onClick={() => void choose('continue')}>{t('review.continueWithNewDraft')}</button>
          </div>
        </> : data.testId && (data.status === 'reused' || data.editingSessionId) ?
          data.status === 'reused' ? <button className="button secondary" onClick={() => onClose(data)}>{t('review.openExistingTest')}</button>
            : <Loading text={t('review.openingDraft')} />
          : <Notice message={t('review.theTestOrDraftInformationIs')} retry={retry} />}
      </>}
      <button className="button quiet" disabled={pending} onClick={() => onClose()}>{t('review.backToWorkspace')}</button>
    </section>
  </main>;
}

const externalLabels = () => new Map([
  ['waiting_module', t('review.waitingForExternalAuthoring')], ['waiting_approval', t('review.candidateWaitingForValidationApproval')], ['validating', t('review.formalValidationInProgress')],
  ['waiting_summary', t('review.waitingForExternalSummary')], ['completed', t('review.externalDeliveryComplete')], ['expired', t('review.expired')],
  ['stopped', t('review.stopped')], ['cancelled', t('common.canceled')],
]);

const effects = () => new Map([
  ['module-authoring', t('review.writeSharedSteps')], ['module-validation', t('review.validateSharedSteps')],
  ['e2e', t('review.runEndToEndTest')], ['acceptance-summary', t('review.generateAcceptanceSummary')],
]);

export function usePlanReview(api: WhippetApi, session: EditingSession, plan: Plan | null | undefined, visible: boolean, locked: boolean, refreshPlan: () => void) {
  const { userId, reviewSession, reviewEpoch, refreshReviews } = useContext(ReviewContext);
  const { id, testId, workspaceId } = session;
  const expected = reviewSession === id;
  const stage = plan?.stages.find(item => item.status !== 'ready');
  const key = visible && plan !== undefined ? JSON.stringify([reviewEpoch, userId, workspaceId, id, plan?.id,
    plan?.revision, plan?.status, stage?.id, stage?.status, plan?.workflow?.phase, session.contextRevision, session.draft?.revision]) : '';
  const load = useCallback(async (signal: AbortSignal) => {
    if (!key) return null;
    try {
      const review = await api.interactiveReview(workspaceId, userId, { editingSessionId: id }, signal);
      if (review.testId !== testId) throw new Error(t('review.theReviewDoesNotMatchThe'));
      return { key, review };
    } catch (cause) {
      if (!expected && cause instanceof ApiError && cause.status === 404) return { key, review: null };
      throw cause;
    }
  }, [api, workspaceId, userId, id, testId, expected, key]);
  const { data, error, retry } = useResource(load);
  const request = useRef<AbortController | null>(null);
  const [pending, setPending] = useState(false);
  const [problem, setProblem] = useState(false);
  useEffect(() => {
    setProblem(false);
    setPending(false);
    return () => request.current?.abort();
  }, [key]);
  if (!key) return { blocked: false, content: null };
  if (error) return { blocked: true, content: <Notice message={error} retry={retry} /> };
  if (data?.key !== key) return { blocked: true, content: <p>{t('review.checkingProposalSource')}</p> };
  const review = data.review;
  if (!review) return { blocked: false, content: null };
  const mismatch = plan && (review.planId !== plan.id || review.planRevision !== plan.revision ||
    review.revision !== session.draft?.revision || review.contextRevision !== session.contextRevision);
  const missing = review.missing.map(item => item === 'qa-author' ? t('review.noTestAuthoringSourceQaAuthor') : item);
  const status = review.externalStatus;
  const actions = review.externalActions ?? [];
  const active = !!status && status !== 'completed' && status !== 'cancelled';
  const canApprove = status === 'waiting_approval' && !!review.candidateId && !review.approvalId;
  const canAct = !locked && !pending && !problem && !mismatch && !!plan;
  const reload = () => { setProblem(false); refreshReviews?.(); refreshPlan(); };
  async function execute(action: ExternalAction) {
    if (!canAct || !review || !plan || request.current || !actions.includes(action)) return;
    if (action === 'approve_validation' && (!canApprove || !(Date.parse(review.expiresAt ?? '') > Date.now()))) {
      reload();
      return;
    }
    const controller = new AbortController();
    request.current = controller;
    setPending(true);
    try {
      await api.interactiveReview(workspaceId, userId, { reviewId: review.reviewId, execution: {
        action, planId: plan.id, planRevision: plan.revision, revision: plan.baseRevision, contextRevision: plan.contextRevision,
        ...(action === 'approve_validation' ? { candidateId: review.candidateId } : {}),
      } }, controller.signal);
      if (!controller.signal.aborted) reload();
    } catch {
      if (!controller.signal.aborted) setProblem(true);
    } finally {
      request.current = null;
      if (!controller.signal.aborted) setPending(false);
    }
  }
  return {
    waitingLabel: !mismatch && status?.startsWith('waiting_') ? externalLabels().get(status) : undefined,
    blocked: !!mismatch || pending || problem || active || (status !== 'completed' && missing.length > 0),
    canSave: !mismatch && !pending && !problem && !active,
    content: <section className="plan-review" aria-label={t('review.externalAiProposal2')}>
      <h3>{t('review.externalAiProposal3', { name: review.name })}</h3>
      <p>{review.description}</p>
      <p>{t('review.proposedBy', { profileId: review.profileId })}</p>
      {review.sources.map(source => <p key={source.role + source.sourceId}>
        {t('review.valueNameKindFormat', { value: source.role === 'qa-author' ? t('review.testAuthoring') : source.role, name: source.name, kind: source.kind })}
      </p>)}
      {missing.map(item => <p key={item} className="blocked-hint">{actions.length || status ? t('review.backgroundSource') : ''}{t('review.missing', { item })}</p>)}
      {!!missing.length && <button className="button secondary" disabled={pending || problem} onClick={retry}>{t('review.checkSourceAgain')}</button>}
      {mismatch ? <Notice message={t('review.theProposalAndPlanVersionsDiffer')} retry={retry} /> : plan ? <>
        {plan.stages.every(stage => stage.action === 'reuse') && <p>{t('review.everythingIsReusedSoSharedStep')}</p>}
        <p>{t('review.planWork', { value: review.effects.map(item => effects().get(item) ?? item).join(t('common.format')) || t('review.notListed') })}</p>
        <p>{t('review.theTestMayWriteToThe')}</p>
        {(actions.length > 0 || status) && <>
          {status && <p role="status">{t('review.externalMode', { value: externalLabels().get(status) ?? t('review.checkAgain') })}
            {review.stageId && <>{t('review.stage', { value: plan.stages.find(s => s.id === review.stageId)?.title ?? review.stageId })}</>}
            {review.expiresAt && <>{t('review.due', { date: formatDate(review.expiresAt) })}</>}</p>}
          {review.candidateId && <p>{t('review.candidate')}<code>{review.candidateId}</code></p>}
          {review.validationRunId && <p>{t('review.validationRun')}<code>{review.validationRunId}</code></p>}
          {actions.includes('confirm') && <p>{t('review.onceExternalModeIsConfirmedDelivers', { profileId: review.profileId })}</p>}
          {actions.includes('background') && <p>{t('review.switchingBackToTheBackgroundSource')}</p>}
          {actions.includes('approve_validation') && canApprove && <p>{t('review.afterApprovalGiveTheApprovalId', { profileId: review.profileId })}</p>}
          {problem && <Notice message={t('review.couldNotConfirmTheResultCheck')} />}
          <div className="action-row">
            {actions.includes('confirm') && <button className="button secondary" disabled={!canAct} onClick={() => execute('confirm')}>{t('review.confirmExternalAuthoringAndSummary')}</button>}
            {actions.includes('approve_validation') && canApprove && <button className="button secondary"
              disabled={!canAct || !(Date.parse(review.expiresAt ?? '') > Date.now())}
              onClick={() => execute('approve_validation')}>{t('review.approveValidationOfThisDraft')}</button>}
            {actions.includes('cancel') && <button className="button secondary" disabled={!canAct} onClick={() => execute('cancel')}>{t('review.cancelExternalDelivery')}</button>}
            {actions.includes('background') && <button className="button secondary" disabled={!canAct || !!missing.length} onClick={() => execute('background')}>{t('review.switchBackToBackgroundSource')}</button>}
            <button className="button quiet" disabled={pending} onClick={reload}>{t('review.viewToDos')}</button>
          </div>
          {status === 'waiting_approval' && review.approvalId && review.approvalExpiresAt && review.candidateId && !pending && !problem &&
            <ApprovalDelivery key={review.approvalId} approvalId={review.approvalId} approvalExpiresAt={review.approvalExpiresAt} />}
        </>}
      </> : <p>{t('review.noPlanYetSubmitItFrom')}</p>}
    </section>,
  };
}
