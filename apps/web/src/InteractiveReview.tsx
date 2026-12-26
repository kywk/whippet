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
    if (!workspaceName) return Promise.reject(new Error('找不到工作區或沒有測試權限。'));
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
      if (!controller.signal.aborted) setProblem('無法確認選擇結果，請重新查詢。系統不會自動重送。');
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
      <p className="muted">{workspaceName} · 外部 AI 提案</p>
      <h1>{waiting ? '確認相似案例' : '審查測試提案'}</h1>
      {loading && <Loading text="正在查詢提案…" />}
      {(error || problem) && <Notice message={error || problem} retry={() => { setProblem(''); retry(); }} />}
      {data && <>
        <h2>{data.name}</h2>
        <p>{data.description}</p>
        {waiting ? <>
          <p>相似案例「{data.similarName || data.similarTestId}」</p>
          <p>沿用會開啟原案例。繼續新增只會建立草稿，不會啟動 AI 規劃或執行測試。</p>
          <div className="action-row">
            <button className="button secondary" disabled={pending || !!problem || !data.similarTestId} onClick={() => void choose('reuse')}>沿用既有案例</button>
            <button className="button secondary" disabled={pending || !!problem} onClick={() => void choose('continue')}>繼續新增草稿</button>
          </div>
        </> : data.testId && (data.status === 'reused' || data.editingSessionId) ?
          data.status === 'reused' ? <button className="button secondary" onClick={() => onClose(data)}>開啟既有案例</button>
            : <Loading text="正在開啟草稿…" />
          : <Notice message="缺少案例或草稿資料。" retry={retry} />}
      </>}
      <button className="button quiet" disabled={pending} onClick={() => onClose()}>返回工作區</button>
    </section>
  </main>;
}

const externalLabels = new Map([
  ['waiting_module', '等待外部撰稿'], ['waiting_approval', '候選稿待核准驗證'], ['validating', '正式驗證中'],
  ['waiting_summary', '等待外部摘要'], ['completed', '外部收件完成'], ['expired', '已逾期'],
  ['stopped', '已停止'], ['cancelled', '已取消'],
]);

const effects = new Map([
  ['module-authoring', '撰寫共用步驟'], ['module-validation', '驗證共用步驟'],
  ['e2e', '執行端對端測試'], ['acceptance-summary', '產生驗收摘要'],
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
      if (review.testId !== testId) throw new Error('審查與目前案例不符。');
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
  if (data?.key !== key) return { blocked: true, content: <p>正在核對提案來源…</p> };
  const review = data.review;
  if (!review) return { blocked: false, content: null };
  const mismatch = plan && (review.planId !== plan.id || review.planRevision !== plan.revision ||
    review.revision !== session.draft?.revision || review.contextRevision !== session.contextRevision);
  const missing = review.missing.map(item => item === 'qa-author' ? '未設定測試撰稿來源（qa-author），請聯絡工作區管理員。' : item);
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
    waitingLabel: !mismatch && status?.startsWith('waiting_') ? externalLabels.get(status) : undefined,
    blocked: !!mismatch || pending || problem || active || (status !== 'completed' && missing.length > 0),
    canSave: !mismatch && !pending && !problem && !active,
    content: <section className="plan-review" aria-label="外部 AI 提案">
      <h3>外部 AI 提案 · {review.name}</h3>
      <p>{review.description}</p>
      <p>提案來源　{review.profileId}</p>
      {review.sources.map(source => <p key={source.role + source.sourceId}>
        {source.role === 'qa-author' ? '測試撰稿' : source.role} · {source.name}（{source.kind}）
      </p>)}
      {missing.map(item => <p key={item} className="blocked-hint">{actions.length || status ? '背景來源' : ''}缺件 · {item}</p>)}
      {!!missing.length && <button className="button secondary" disabled={pending || problem} onClick={retry}>重新檢查來源</button>}
      {mismatch ? <Notice message="提案與計畫版本不同，請重新核對。" retry={retry} /> : plan ? <>
        {plan.stages.every(stage => stage.action === 'reuse') && <p>全部沿用，跳過共用步驟撰稿。</p>}
        <p>計畫工作　{review.effects.map(item => effects.get(item) ?? item).join('、') || '未列出'}</p>
        <p>測試可能寫入目標網站。撰稿、驗證與摘要可能產生額外 AI 費用，實際金額未知。發佈前需另行確認。</p>
        {(actions.length > 0 || status) && <>
          {status && <p role="status">外部模式 · {externalLabels.get(status) ?? '請重新查詢'}
            {review.stageId && <> · 階段 {plan.stages.find(s => s.id === review.stageId)?.title ?? review.stageId}</>}
            {review.expiresAt && <> · 期限 {formatDate(review.expiresAt)}</>}</p>}
          {review.candidateId && <p>候選稿 <code>{review.candidateId}</code></p>}
          {review.validationRunId && <p>驗證紀錄 <code>{review.validationRunId}</code></p>}
          {actions.includes('confirm') && <p>確認外部模式後，由 {review.profileId} 逐階段交稿與提供摘要。各階段限 24 小時，候選稿須另行核准驗證。</p>}
          {actions.includes('background') && <p>切回背景來源會作廢原收件資格。</p>}
          {actions.includes('approve_validation') && canApprove && <p>核准後，請將核准 ID 交給 {review.profileId}，由該入口送出本次正式驗證。</p>}
          {problem && <Notice message="無法確認操作結果，請查看待辦。系統不會自動重送。" />}
          <div className="action-row">
            {actions.includes('confirm') && <button className="button secondary" disabled={!canAct} onClick={() => execute('confirm')}>確認外部撰稿與摘要</button>}
            {actions.includes('approve_validation') && canApprove && <button className="button secondary"
              disabled={!canAct || !(Date.parse(review.expiresAt ?? '') > Date.now())}
              onClick={() => execute('approve_validation')}>核准此稿驗證</button>}
            {actions.includes('cancel') && <button className="button secondary" disabled={!canAct} onClick={() => execute('cancel')}>取消外部收件</button>}
            {actions.includes('background') && <button className="button secondary" disabled={!canAct || !!missing.length} onClick={() => execute('background')}>切回背景來源</button>}
            <button className="button quiet" disabled={pending} onClick={reload}>查看待辦</button>
          </div>
          {status === 'waiting_approval' && review.approvalId && review.approvalExpiresAt && review.candidateId && !pending && !problem &&
            <ApprovalDelivery key={review.approvalId} approvalId={review.approvalId} approvalExpiresAt={review.approvalExpiresAt} />}
        </>}
      </> : <p>尚未取得計畫。請在原用戶端提交計畫後重新查詢。</p>}
    </section>,
  };
}
