import { useCallback, useEffect, useRef, useState } from 'react';
import { formatDate, Notice } from './components';
import { useResource } from './hooks';
import type { ExternalApproval, WhippetApi } from './types';
import './interactive-review.css';

export function ApprovalDelivery({ approvalId, approvalExpiresAt }: ExternalApproval) {
  const [shown, setShown] = useState(false);
  const expires = Date.parse(approvalExpiresAt);
  const [expired, setExpired] = useState(false);
  useEffect(() => {
    const timer = setTimeout(() => setExpired(true), Math.max(0, expires - Date.now()));
    return () => clearTimeout(timer);
  }, [expires]);
  useEffect(() => {
    if (!shown) return;
    const hide = () => setShown(false);
    const timer = setTimeout(hide, 30000);
    document.addEventListener('visibilitychange', hide);
    return () => { clearTimeout(timer); document.removeEventListener('visibilitychange', hide); };
  }, [shown]);
  if (expired || !(expires > Date.now())) return <p>核准已失效，請重新查詢。</p>;
  return <>
    <p>核准有效至 {formatDate(approvalExpiresAt)}。請只交給本人原入口，勿貼入網址或公開對話。</p>
    <button className="button secondary" onClick={() => setShown(!shown)}>{shown ? '隱藏' : '顯示'}核准 ID</button>
    {shown && <p><code>{approvalId}</code>（30 秒後隱藏）</p>}
  </>;
}

export function RunApprovals({ api, workspaceId, testId, versionId, disabled }: {
  api: WhippetApi; workspaceId: string; testId: string; versionId: string; disabled: boolean;
}) {
  const load = useCallback((signal: AbortSignal) => api.interactiveApprovals(workspaceId, signal), [api, workspaceId]);
  const { data, retry, error, updateData, loading } = useResource(load, true);
  const [open, setOpen] = useState(false);
  const [profileId, select] = useState('');
  const [pending, setPending] = useState(false);
  const [problem, setProblem] = useState(false);
  const request = useRef<AbortController | null>(null);
  useEffect(() => () => request.current?.abort(), []);
  const items = data?.items.filter(item =>
    item.tool === 'run_request' && item.testId === testId && item.versionId === versionId) ?? [];
  const allowed = data?.runProfiles.includes(profileId) && !items.some(item => item.profileId === profileId);
  async function approve() {
    if (request.current || loading || !allowed || disabled || problem) return;
    const controller = new AbortController();
    request.current = controller;
    setPending(true);
    try {
      const approval = await api.approveRun(workspaceId, { profileId, testId, versionId }, controller.signal);
      if (!controller.signal.aborted) {
        select('');
        updateData(current => current && { ...current, items: [...current.items,
          { ...approval, testId, versionId, profileId, tool: 'run_request' }] });
      }
    } catch {
      if (!controller.signal.aborted) setProblem(true);
    } finally {
      request.current = null;
      if (!controller.signal.aborted) setPending(false);
    }
  }
  if (!data?.runProfiles.length && !items.length && !problem) return null;
  return <details className="plan-review" onToggle={event => setOpen(event.currentTarget.open)}>
    <summary>外部 AI 執行核准與待辦</summary>
    <p>案例 <code>{testId}</code> · 正式版本 <code>{versionId}</code></p>
    <p>只授權所選入口在 15 分鐘內執行此版本一次。測試可能寫入目標網站並產生額外費用。核准後仍須由原入口送出執行請求。</p>
    {problem || error ? <Notice message="尚未確認核准結果，請先查詢待辦。系統不會自動重送。" /> : null}
    {!!data?.runProfiles.length && <div className="action-row">
      <select className="text-input" aria-label="外部 AI 入口" value={profileId} disabled={pending} onChange={event => select(event.target.value)}>
        <option value="">選擇外部 AI 入口</option>
        {data.runProfiles.map(id => <option key={id} value={id}>{id}</option>)}
      </select>
      <button className="button secondary" disabled={disabled || !allowed || pending || loading || problem} onClick={approve}>核准單次執行</button>
    </div>}
    <button className="button quiet" disabled={loading || pending} onClick={() => { setProblem(false); retry(); }}>查看待辦</button>
    {open && !loading && items.map(item => <div key={item.approvalId}>
      <p>待執行 · {item.profileId}</p>
      <ApprovalDelivery {...item} />
    </div>)}
  </details>;
}
