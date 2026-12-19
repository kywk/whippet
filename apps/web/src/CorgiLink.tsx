import { useCallback, useEffect, useState } from 'react';
import { errorMessage } from './api';
import type { AgentAdminApi, CorgiLink, CorgiLinkStatus } from './agentTypes';
import { Notice, formatDate } from './components';

export const CORGI_STATUS_TEXT: Record<CorgiLinkStatus, string> = {
  creating: '建立中', pending_setup: '待配置', partial: '部分可用', available: '可用',
  unavailable: '不可用', paused: '暫停', archived: '已封存', no_access: '無存取權',
};
const REASON_TEXT: Record<string, string> = {
  rate_limited: 'Corgi 要求稍後再試，將沿用原請求重送',
  unknown_result: '上次建立結果不明，已先查詢遠端；確認不存在後才會沿用原請求重試',
  create_forbidden: '母案沒有建立子案的權限，請聯絡 Corgi 管理員',
  parent_not_visible: '母案對此憑證不可見，請檢查 Workspace API Key 與母案設定',
  create_conflict: '子案外部代號衝突或超出上限，請聯絡 Corgi 管理員；不會自動重建',
  not_configured: 'Corgi 連線尚未設定完成',
  no_access: '子案對目前憑證不可見',
  discovery_failed: '無法讀取子案的 A2A 別名，請重新核對',
  invalid_status: 'Corgi 回傳未知狀態',
};
const STATUS_HINT: Partial<Record<CorgiLinkStatus, string>> = {
  creating: '已登記建立請求，Whippet 會在背景向 Corgi 建立專屬子案。',
  pending_setup: '子案已建立，等待 Corgi 管理員發布 A2A 別名。',
  partial: '只有已發布且可用的 A2A 別名可送件。',
  unavailable: '此子案目前不接受新工作；直連與外部來源不受影響。',
  paused: '子案被暫停，新工作會被阻擋。',
  archived: '子案已在 Corgi 封存；工作區封存不會自動觸發遠端封存。',
};

interface Props { api: AgentAdminApi; workspaceId: string; canManage: boolean; active: boolean; refreshKey: number }

function useCorgiLink({ api, workspaceId, active, refreshKey }: Props) {
  const [link, setLink] = useState<CorgiLink | null>();
  const [error, setError] = useState<string>();

  const load = useCallback(async (signal?: AbortSignal) => {
    try { setLink(await api.getCorgiLink(workspaceId, signal)); setError(undefined); }
    catch (cause) { if (!signal?.aborted) setError(errorMessage(cause)); }
  }, [api, workspaceId]);

  useEffect(() => {
    if (!active) return;
    const controller = new AbortController();
    void load(controller.signal);
    return () => controller.abort();
  }, [active, load, refreshKey]);

  // 建立中時定期重讀，讓背景結果自然出現。
  const creating = link?.status === 'creating';
  useEffect(() => {
    if (!active || !creating) return;
    const timer = window.setInterval(() => void load(), 5000);
    return () => window.clearInterval(timer);
  }, [active, creating, load]);

  return { link, error, setLink, setError };
}

export function WorkspaceCorgiLink(props: Props) {
  const { api, workspaceId, canManage } = props;
  const { link, error, setLink, setError } = useCorgiLink(props);
  const [busy, setBusy] = useState(false);

  async function archive(projectId: string) {
    const reason = window.prompt(`將永久封存 Corgi 子案 ${projectId}，封存後無法復原或接收新工作。請輸入原因以確認。`)?.trim();
    if (!reason) return;
    setBusy(true);
    try { setLink(await api.archiveCorgiLink(workspaceId, projectId, reason)); setError(undefined); }
    catch (cause) { setError(errorMessage(cause)); }
    finally { setBusy(false); }
  }

  async function reconcile() {
    setBusy(true);
    try { setLink(await api.reconcileCorgiLink(workspaceId)); setError(undefined); }
    catch (cause) { setError(errorMessage(cause)); }
    finally { setBusy(false); }
  }

  if (link === undefined && !error) return null;
  if (link === null && !error) return null; // 未選用 Corgi：零子案，不顯示
  return <section className="agent-section" aria-label="Corgi 子案">
    <h3>Corgi 子案</h3>
    {error ? <div role="alert"><Notice message={error} /></div> : null}
    {link ? <>
      <dl className="layers">
        <div><dt>狀態</dt><dd className={link.status === 'no_access' || link.status === 'unavailable' ? 'agent-status-bad' : undefined}>{CORGI_STATUS_TEXT[link.status]}</dd></div>
        <div><dt>外部代號</dt><dd>{link.externalProjectId}</dd></div>
        <div><dt>子案 ID</dt><dd>{link.projectId ?? '尚未建立'}</dd></div>
        <div><dt>可用 A2A 別名</dt><dd>{link.total ? `${link.available} / ${link.total}` : '尚無資料'}</dd></div>
        <div><dt>最近核對</dt><dd>{link.lastCheckedAt ? formatDate(link.lastCheckedAt) : '尚未核對'}</dd></div>
      </dl>
      {STATUS_HINT[link.status] ? <p className="hint">{STATUS_HINT[link.status]}</p> : null}
      {link.reason ? <p className="blocked-hint" role="status">{REASON_TEXT[link.reason] ?? link.reason}{link.traceId ? `（追蹤碼 ${link.traceId}）` : ''}{link.retryAt ? `；下次嘗試 ${formatDate(link.retryAt)}` : ''}</p> : null}
      {link.aliases.length ? <ul className="agent-probe" aria-label="A2A 別名狀態">
        {link.aliases.map((r) => <li key={r.name}>{r.name}：{r.available ? '可用' : `不可用${r.reason ? `（${r.reason}）` : ''}`}</li>)}
      </ul> : null}
      {canManage ? <div className="action-row">
        <button type="button" className="button secondary" disabled={busy} onClick={() => void reconcile()}>{busy ? '核對中…' : '重新核對'}</button>
        {link.projectId && link.status !== 'archived' ? <button type="button" className="button secondary" disabled={busy} onClick={() => link.projectId && void archive(link.projectId)}>永久封存子案</button> : null}
        <span className="muted">重新核對沿用既有映射與原請求，不會另建子案。</span>
      </div> : null}
    </> : null}
  </section>;
}
