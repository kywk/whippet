import { useLayoutEffect, useRef, useState } from 'react';
import { ApiError, errorMessage } from './api';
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
  alias_not_published: '尚未發布或目前金鑰無權使用',
  alias_paused: '別名暫停，請稍後重新核對',
  alias_status_unknown: '無法確認別名狀態，請檢查 Gateway 版本',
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
  const [busy, setBusy] = useState(false);
  const [denied, setDenied] = useState(false);
  const pending = useRef(new Set<string>());
  const session = useRef<{
    workspaceId: string;
    read: () => void;
    write: (send: () => Promise<CorgiLink>) => void;
  } | null>(null);

  useLayoutEffect(() => {
    setLink(undefined);
    setError(undefined);
    setDenied(false);
    if (!active) return;

    // 每次啟用都有自己的閉包。切回同區也不會沿用舊世代。
    let generation = 0;
    let timer: number | undefined;
    let controller: AbortController | undefined;
    let creating = false;

    function invalidate() {
      generation++;
      window.clearTimeout(timer);
      controller?.abort();
      controller = undefined;
    }

    function fail(cause: unknown) {
      setError(errorMessage(cause));
      const forbidden = cause instanceof ApiError && (cause.status === 401 || cause.status === 403);
      if (forbidden) {
        creating = false;
        setLink(undefined);
        setDenied(true);
      }
      return forbidden;
    }

    async function read() {
      if (document.visibilityState !== 'visible' || pending.current.has(workspaceId) || controller) return;
      window.clearTimeout(timer);
      const current = generation;
      controller = new AbortController();
      try {
        const result = await api.getCorgiLink(workspaceId, controller.signal);
        if (current !== generation) return;
        creating = result?.status === 'creating';
        setLink(result);
        setError(undefined);
        setDenied(false);
      } catch (cause) {
        if (current === generation) fail(cause);
      } finally {
        if (current === generation) {
          controller = undefined;
          if (creating) timer = window.setTimeout(read, 5000);
        }
      }
    }

    async function write(send: () => Promise<CorgiLink>) {
      if (pending.current.has(workspaceId)) return;
      invalidate();
      const current = generation;
      pending.current.add(workspaceId);
      setBusy(true);
      let forbidden = false;
      try {
        const result = await send();
        if (current !== generation) return;
        creating = result.status === 'creating';
        setLink(result);
        setError(undefined);
      } catch (cause) {
        if (current === generation) forbidden = fail(cause);
      } finally {
        pending.current.delete(workspaceId);
        // 寫入無法撤回。若已切回原區，只喚醒新世代讀取，不套用舊結果。
        if (session.current?.workspaceId === workspaceId) {
          setBusy(false);
          if (!forbidden) session.current.read();
        }
      }
    }

    function visibilityChanged() {
      invalidate();
      void read();
    }

    setBusy(pending.current.has(workspaceId));
    session.current = { workspaceId, read, write };
    document.addEventListener('visibilitychange', visibilityChanged);
    void read();
    return () => {
      session.current = null;
      document.removeEventListener('visibilitychange', visibilityChanged);
      invalidate();
    };
  }, [active, api, workspaceId, refreshKey]);

  return { link, error, busy, denied, session };
}

export function WorkspaceCorgiLink(props: Props) {
  const { api, workspaceId, canManage } = props;
  const { link, error, busy, denied, session } = useCorgiLink(props);

  function archive(projectId: string) {
    const reason = window.prompt(`將永久封存 Corgi 子案 ${projectId}，封存後無法復原或接收新工作。請輸入原因以確認。`)?.trim();
    if (!reason) return;
    session.current?.write(() => api.archiveCorgiLink(workspaceId, projectId, reason));
  }

  function reconcile() {
    session.current?.write(() => api.reconcileCorgiLink(workspaceId));
  }

  if (!link && !error) return null;
  return <section className="agent-section" aria-label="Corgi 子案">
    <h3>Corgi 子案</h3>
    {error ? <div role="alert"><Notice message={error} /></div> : null}
    {error && !link && !denied ? <button type="button" className="button secondary" onClick={() => session.current?.read()}>重試</button> : null}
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
        {link.aliases.map((r) => <li key={r.name}>{r.name}：{r.available ? '可用' : `不可用${r.reason ? `（${REASON_TEXT[r.reason] ?? r.reason}）` : ''}`}</li>)}
      </ul> : null}
      {canManage ? <div className="action-row">
        <button type="button" className="button secondary" disabled={busy} onClick={() => void reconcile()}>{busy ? '核對中…' : '重新核對'}</button>
        {link.projectId && link.status !== 'archived' ? <button type="button" className="button secondary" disabled={busy} onClick={() => link.projectId && void archive(link.projectId)}>永久封存子案</button> : null}
        <span className="muted">重新核對沿用既有映射與原請求，不會另建子案。</span>
      </div> : null}
    </> : null}
  </section>;
}
