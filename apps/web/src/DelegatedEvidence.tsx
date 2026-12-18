import { useCallback } from 'react';
import { Loading, Notice } from './components';
import { useResource } from './hooks';
import { BLOCKED_REASON, EVIDENCE_REASON, EVIDENCE_STATUS } from './delegatedEvidenceText';
import type { DelegatedEvidenceApi } from './delegatedEvidenceTypes';

/** Shows how Whippet judged a delegated formal validation. Nothing here can adopt or publish a result. */
export function DelegatedEvidence({ api, runId }: { api: DelegatedEvidenceApi; runId: string }) {
  const load = useCallback((signal: AbortSignal) => api.getRunEvidence ? api.getRunEvidence(runId, signal) : Promise.resolve(undefined), [api, runId]);
  const result = useResource(load);
  const view = result.data;
  if (result.loading) return <Loading text="讀取驗證證據" />;
  if (result.error) return <Notice message="無法讀取驗證證據。" />;
  if (!view || !view.delegated) return null;
  const ev = view.evidence;
  const blocked = !view.evidenceAllowsPublish;
  return <section className="delegated-evidence" aria-label="指定 Agent 的正式驗證證據">
    <h4>指定 Agent 的正式驗證</h4>
    {!ev ? <p>尚未收到證據。</p> : <>
      <p><strong>{EVIDENCE_STATUS[ev.status] ?? ev.status}</strong>{ev.reason ? `：${EVIDENCE_REASON[ev.reason] ?? '原因已記錄'}` : ''}</p>
      <p className="muted">修訂 {ev.revision}・{new Date(ev.createdAt).toLocaleString()}{ev.invalidated ? '・已失效' : ''}</p>
      {ev.tests.length ? <ul className="evidence-tests">{ev.tests.map((t) => <li key={t.id}>{t.id}：{t.status === 'passed' ? '通過' : t.status === 'failed' ? '失敗' : '略過'}
        <ul>{t.assertions.map((a) => <li key={a.id}>{a.id}：{a.status === 'passed' ? '通過' : a.status === 'failed' ? '失敗' : '略過'}</li>)}</ul></li>)}</ul> : null}
    </>}
    {view.recheck ? <p>受管複驗：{view.recheck.status === 'succeeded' ? '已通過' : view.recheck.status === 'queued' || view.recheck.status === 'running' ? '尚未完成' : '未通過'}</p> : null}
    {view.artifacts.length ? <p className="muted">附件 {view.artifacts.length} 個（{view.artifacts.filter((a) => a.state === 'released').length} 個已通過檢查）</p> : null}
    <p className={blocked ? 'blocked-hint' : 'muted'}>{blocked ? `目前不能以此證據發佈：${BLOCKED_REASON[view.blockedReason] ?? '條件不符'}` : '此證據符合發佈條件，仍需人工確認發佈。'}</p>
  </section>;
}
