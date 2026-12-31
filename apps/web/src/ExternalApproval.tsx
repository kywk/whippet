import { t } from './i18n';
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
  if (expired || !(expires > Date.now())) return <p>{t('review.theApprovalIsNoLongerValid')}</p>;
  return <>
    <p>{t('review.approvedUntilShareItOnlyWith', { date: formatDate(approvalExpiresAt) })}</p>
    <button className="button secondary" onClick={() => setShown(!shown)}>{t('review.approvalId', { value: shown ? t('review.hide') : t('review.show') })}</button>
    {shown && <p><code>{approvalId}</code>{t('review.hidesAfter30Seconds')}</p>}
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
    <summary>{t('review.externalAiRunApprovalsAndTo')}</summary>
    <p>{t('review.test')}<code>{testId}</code>{t('review.publishedVersion')}<code>{versionId}</code></p>
    <p>{t('review.thisAllowsTheSelectedClientTo')}</p>
    {problem || error ? <Notice message={t('review.theApprovalResultIsNotConfirmed')} /> : null}
    {!!data?.runProfiles.length && <div className="action-row">
      <select className="text-input" aria-label={t('review.externalAiClient')} value={profileId} disabled={pending} onChange={event => select(event.target.value)}>
        <option value="">{t('review.chooseAnExternalAiClient')}</option>
        {data.runProfiles.map(id => <option key={id} value={id}>{id}</option>)}
      </select>
      <button className="button secondary" disabled={disabled || !allowed || pending || loading || problem} onClick={approve}>{t('review.approveOneRun')}</button>
    </div>}
    <button className="button quiet" disabled={loading || pending} onClick={() => { setProblem(false); retry(); }}>{t('review.viewToDos')}</button>
    {open && !loading && items.map(item => <div key={item.approvalId}>
      <p>{t('review.waitingToRun', { profileId: item.profileId })}</p>
      <ApprovalDelivery {...item} />
    </div>)}
  </details>;
}
