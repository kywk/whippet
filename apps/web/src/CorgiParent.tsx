import { useState } from 'react';
import { errorMessage } from './api';
import type { AgentAdminApi, AgentSource, CorgiParentReport } from './agentTypes';
import { Notice, formatDate } from './components';

const STATUS_TEXT = { ok: '通過', failed: '失敗' } as const;
const reasons: Record<string, string> = {
  discovery_failed: '無法讀取母案，請檢查位址與金鑰權限',
  alias_not_published: '尚未發布或目前金鑰無權使用',
  alias_paused: '別名暫停，請稍後再檢查連線',
  alias_status_unknown: '無法確認別名狀態，請檢查 Gateway 版本',
  verification_key_unavailable: '無法取得 Ed25519 回條驗簽公鑰',
  not_configured: '連線設定不完整',
};

export function CorgiParentPanel({ api, source, canManage }: { api: AgentAdminApi; source: AgentSource; canManage: boolean }) {
  const [busy, setBusy] = useState(false);
  const [report, setReport] = useState<CorgiParentReport>();
  const [error, setError] = useState<string>();
  if (!canManage) return null;
  async function run() {
    setBusy(true); setError(undefined); setReport(undefined);
    try { setReport(await api.corgiParent(source.id)); }
    catch (cause) { setError(errorMessage(cause)); }
    finally { setBusy(false); }
  }
  return <div className="agent-section" aria-label={`母案診斷（${source.name}）`}>
    <h4>母案連線診斷</h4>
    <p>檢查 A2A 別名 workspace-setup、qa-author 與回條驗簽公鑰。</p>
    <button type="button" className="button secondary" disabled={busy || !source.configured}
      onClick={() => void run()} aria-label={`檢查連線（${source.name}）`}>{busy ? '檢查中…' : '檢查連線'}</button>
    {!source.configured ? <p className="hint">請先完成 Gateway 位址、母案與 Workspace API Key 設定。</p> : null}
    <div role="status" aria-live="polite">
      {error ? <Notice message={error} /> : null}
      {report ? <>
        <p><strong>{report.ok ? '全部通過' : '尚有項目未通過'}</strong>（{report.projectId} · {formatDate(report.checkedAt)}）</p>
        <ul className="agent-probe" aria-label="逐項診斷">
          {report.checks.map((c, i) => <li key={`${c.check}-${i}`} className={c.status === 'failed' ? 'agent-status-bad' : undefined}>
            {c.check}：{STATUS_TEXT[c.status]}{c.reason ? `（${reasons[c.reason] ?? c.reason}）` : ''}{c.detail ? ` — ${c.detail}` : ''}</li>)}
        </ul>
      </> : null}
    </div>
  </div>;
}
