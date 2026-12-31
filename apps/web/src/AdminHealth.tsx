import { useEffect, useState } from 'react';
import { formatDate } from './time';

const labels = {
  server: 'Server', db: '資料庫', flyway: 'Flyway 基線', storage: '報告儲存', vault: '保管庫',
  manager: 'Manager 連線', capacity: '執行席位', worker: 'Worker', site: '測試站連線',
};
const statuses = { healthy: '正常', warning: '警告', blocked: '阻塞', unknown: '未知' };
const reasons: Record<string, string> = {
  ok: '', busy: '忙碌', offline: '離線', expired: '已到期', expiring: '14 天內到期',
  stale: '證據已過期', no_evidence: '缺少證據', timeout: '查詢逾時', unavailable: '無法使用',
};

export type AdminHealthItem = {
  component: keyof typeof labels;
  status: keyof typeof statuses;
  checkedAt: string;
  reasonCode: string;
  action: string;
  affectedCapabilities: string[];
};

async function readHealth(signal: AbortSignal, apiBase: string): Promise<AdminHealthItem[]> {
  const response = await fetch(`${apiBase.replace(/\/+$/, '')}/admin/health`, { signal, cache: 'no-store', redirect: 'error' });
  if (!response.ok) throw new Error();
  const { items } = await response.json();
  if (!Array.isArray(items) || items.length !== Object.keys(labels).length ||
      new Set(items.map(item => item.component)).size !== items.length ||
      !items.every(item => Object.hasOwn(labels, item.component) && Object.hasOwn(statuses, item.status) &&
        Number.isFinite(Date.parse(item.checkedAt)) && Array.isArray(item.affectedCapabilities))) throw new Error();
  return items;
}

export function AdminHealth({ apiBase, load = readHealth }: {
  apiBase: string;
  load?: (signal: AbortSignal, apiBase: string) => Promise<AdminHealthItem[]>;
}) {
  const [items, setItems] = useState<AdminHealthItem[]>([]);
  const [failed, setFailed] = useState(false);
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    let pending = false;
    async function refresh() {
      if (pending) return;
      pending = true;
      try {
        const result = await load(signal, apiBase);
        if (!signal.aborted) { setItems(result); setFailed(false); }
      } catch {
        if (!signal.aborted) { setFailed(true); setItems([]); }
      } finally {
        pending = false;
      }
    }
    void refresh();
    const poll = window.setInterval(refresh, 30000);
    const clock = window.setInterval(() => setNow(Date.now()), 1000);
    return () => { controller.abort(); window.clearInterval(poll); window.clearInterval(clock); };
  }, [load, apiBase]);
  return <section className="access-view" aria-labelledby="health-title"><div className="ds-panel">
    <div className="ds-panel-head"><h2 id="health-title">系統健康狀態</h2></div>
    <p className="muted">每 30 秒更新。模型服務中斷時，符合條件的正式腳本仍可執行。</p>
    {failed ? <p role="alert">無法取得狀態，請確認管理權限與服務連線。</p> :
      items.length === 0 ? <p role="status">正在讀取檢查結果…</p> :
      <div style={{ overflowX: 'auto', marginTop: 12 }} tabIndex={0} role="region" aria-labelledby="health-title">
        <table>
          <thead><tr>{['元件', '狀態', '檢查時間', '受影響功能', '建議操作'].map(title =>
            <th key={title} scope="col">{title}</th>)}</tr></thead>
          <tbody>{items.map(item => {
            const stale = now - Date.parse(item.checkedAt) > 90000;
            const reason = reasons[stale ? 'stale' : item.reasonCode];
            return <tr key={item.component}>
              <th scope="row">{labels[item.component]}</th>
              <td>{statuses[stale ? 'unknown' : item.status]}{reason && ' · ' + reason}</td>
              <td><time dateTime={item.checkedAt}>{formatDate(item.checkedAt)}</time></td>
              <td>{stale ? '待確認' : item.affectedCapabilities.join('、') || '—'}</td>
              <td>{stale ? '確認證據來源是否持續更新' : item.action}</td>
            </tr>;
          })}</tbody>
        </table>
      </div>}
  </div></section>;
}
