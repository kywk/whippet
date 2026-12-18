import { useState } from 'react';
import { errorMessage } from './api';
import type { AgentAdminApi, AgentSource, CorgiParentReport } from './agentTypes';
import { Notice, formatDate } from './components';

const ACTIONS = [
  { id: 'validate', label: '驗證 Manifest', hint: '離線檢查兩個需求與八份技能' },
  { id: 'plan', label: '握手與預覽', hint: '與 Gateway 比對，不送出任何申請' },
  { id: 'register', label: '補送申請', hint: '補送缺少的資源與需求；仍須 Corgi 管理員核准' },
] as const;
const STATUS_TEXT = { ok: '通過', failed: '失敗', pending: '待處理', skipped: '略過' } as const;

export function CorgiParentPanel({ api, source, canManage }: { api: AgentAdminApi; source: AgentSource; canManage: boolean }) {
  const [busy, setBusy] = useState<string>();
  const [report, setReport] = useState<CorgiParentReport>();
  const [error, setError] = useState<string>();
  if (!canManage) return null;
  async function run(action: 'validate' | 'plan' | 'register') {
    setBusy(action); setError(undefined);
    try { setReport(await api.corgiParent(source.id, action)); }
    catch (cause) { setError(errorMessage(cause)); }
    finally { setBusy(undefined); }
  }
  return <div className="agent-section" aria-label={`母案診斷（${source.name}）`}>
    <h4>母案握手與註冊</h4>
    <div className="action-row">
      {ACTIONS.map((a) => <button key={a.id} type="button" className="button secondary" disabled={Boolean(busy) || !source.configured} title={a.hint}
        onClick={() => void run(a.id)} aria-label={`${a.label}（${source.name}）`}>{busy === a.id ? '處理中…' : a.label}</button>)}
    </div>
    {!source.configured ? <p className="hint">請先完成 Gateway 位址、母案與 Workspace API Key 設定。</p> : null}
    <div role="status" aria-live="polite">
      {error ? <Notice message={error} /> : null}
      {report ? <>
        <p><strong>{report.ok ? '全部通過' : '尚有項目未通過'}</strong>（{ACTIONS.find((a) => a.id === report.operation)?.label} · {formatDate(report.checkedAt)}）</p>
        <ul className="agent-probe" aria-label="逐項診斷">
          {report.checks.map((c, i) => <li key={`${c.check}-${i}`} className={c.status === 'failed' ? 'agent-status-bad' : undefined}>
            {c.check}：{STATUS_TEXT[c.status]}{c.reason ? `（${c.reason}）` : ''}{c.detail ? ` — ${c.detail}` : ''}</li>)}
          {report.manifestHash ? <li>Manifest {report.manifestHash}</li> : null}
          {report.accessClient ? <li>Access Client {report.accessClient}</li> : null}
          {report.registrationId ? <li>申請 {report.registrationId}</li> : null}
          {report.traceId ? <li>追蹤碼 {report.traceId}</li> : null}
        </ul>
      </> : null}
    </div>
  </div>;
}
