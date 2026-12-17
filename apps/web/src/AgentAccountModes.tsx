import { useCallback, useId, useState } from 'react';
import { ApiError, errorMessage } from './api';
import type { AgentExecutionApi, AgentLoginSite, ExecAccount, ExecCredentialMode, ExecutionView } from './agentExecutionTypes';
import { CREDENTIAL_OUTCOME_TEXT, CREDENTIAL_REASON_TEXT } from './agentExecutionText';
import { Notice, formatDate } from './components';
import { useResource } from './hooks';

interface Props { api: AgentExecutionApi; workspaceId: string; instanceId: string; instanceName: string; canManage: boolean }

const MODE_TEXT: Record<ExecCredentialMode, string> = {
  managed: '受管登入（預設，Whippet 代登入，帳密不離開平台）',
  agent_tool: '登入元件（agent_tool，只由 Bridge 登記的登入元件取用，模型只看到結果）',
  agent_direct: 'Agent 直接取用（agent_direct，帳密交給此指定個體）',
};
const RECIPIENT_TEXT: Record<string, string> = { login_tool: '登入元件', agent_private_channel: '私有通道' };
const key = (accountId: string, origin: string) => `${accountId}|${origin}`;

/** 「帳號登入模式」：逐帳號、逐站台選擇登入模式，並列出交付稽核。頁面不顯示也不取得任何帳密值。 */
export function AgentAccountModes({ api, workspaceId, instanceId, instanceName, canManage }: Props) {
  const load = useCallback(async (signal: AbortSignal) => {
    const [view, creds] = await Promise.all([api.getExecution(workspaceId, instanceId, signal), api.getCredentials(workspaceId, instanceId, signal)]);
    return { view, creds };
  }, [api, workspaceId, instanceId]);
  const { data, error, loading, retry } = useResource(load, true);
  return <section className="agent-exec" aria-label={`${instanceName} 帳號登入模式`}>
    <h4>帳號登入模式</h4>
    {loading && !data ? <p className="muted">載入中…</p> : null}
    {error ? <div role="alert"><Notice message={errorMessage(error)} /></div> : null}
    {data ? <ModeForm key={data.view.policy.revision} api={api} workspaceId={workspaceId} instanceId={instanceId} view={data.view} sites={data.creds.sites} canManage={canManage} onSaved={retry} /> : null}
    {data ? <AuditTable rows={data.creds.audit} /> : null}
  </section>;
}

function ModeForm({ api, workspaceId, instanceId, view, sites, canManage, onSaved }: { api: AgentExecutionApi; workspaceId: string; instanceId: string; view: ExecutionView; sites: AgentLoginSite[]; canManage: boolean; onSaved: () => void }) {
  const uid = useId();
  const p = view.policy;
  const current = new Map(p.accounts.map((a) => [key(a.accountId, a.origin), a]));
  const [modes, setModes] = useState<Record<string, ExecCredentialMode>>(() => Object.fromEntries(sites.map((s) => [key(s.accountId, s.targetOrigin), current.get(key(s.accountId, s.targetOrigin))?.credentialMode ?? 'managed'])));
  const [confirm, setConfirm] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [saved, setSaved] = useState(false);
  const inPolicy = (s: AgentLoginSite) => p.origins.includes(s.targetOrigin) && (s.loginOrigin === '' || p.origins.includes(s.loginOrigin));
  const newDirect = sites.filter((s) => modes[key(s.accountId, s.targetOrigin)] === 'agent_direct' && !current.get(key(s.accountId, s.targetOrigin))?.disclosure);
  const dirty = sites.some((s) => (modes[key(s.accountId, s.targetOrigin)] ?? 'managed') !== (current.get(key(s.accountId, s.targetOrigin))?.credentialMode ?? 'managed'));
  const valid = dirty && (newDirect.length === 0 || confirm) && view.configured;

  async function save() {
    setBusy(true); setError(undefined); setSaved(false);
    const accounts: ExecAccount[] = sites.filter((s) => (modes[key(s.accountId, s.targetOrigin)] ?? 'managed') !== 'managed')
      .map((s) => ({ accountId: s.accountId, origin: s.targetOrigin, credentialMode: modes[key(s.accountId, s.targetOrigin)]! }));
    try {
      await api.putExecution(workspaceId, instanceId, {
        expectedRevision: p.revision, directory: p.directory.mode === 'isolated' ? { mode: 'isolated', access: 'read_write' } : { mode: 'existing', rootId: p.directory.rootId, relativePath: p.directory.relativePath, access: p.directory.access },
        origins: p.origins, siteChecks: p.siteChecks, stages: p.stages, accounts, requireManagedRecheck: p.requireManagedRecheck, confirmDirectDisclosure: confirm,
      });
      setSaved(true); onSaved();
    } catch (cause) {
      setError(cause instanceof ApiError && cause.code === 'revision_conflict' ? '政策已被其他人更新，已重新載入最新內容，請重新確認後再儲存。' : errorMessage(cause));
      if (cause instanceof ApiError && cause.code === 'revision_conflict') onSaved();
    } finally { setBusy(false); }
  }

  if (!view.configured) return <p className="muted">請先在「執行環境」儲存執行政策（目錄、站台、階段），再設定帳號模式。</p>;
  if (sites.length === 0) return <p className="muted">此工作區尚無需登入的站台帳號。只測訪客流程的站台不會交付帳密。</p>;
  return <form className="agent-form" onSubmit={(e) => { e.preventDefault(); if (valid && !busy) void save(); }}>
    <p className="muted">未設定者一律使用受管登入。委派模式只在帳號於該站已有有效登入成功紀錄、且站台在執行政策範圍內才會實際交付；憑證輪替後須重新驗證。</p>
    {sites.map((s) => {
      const k = key(s.accountId, s.targetOrigin), id = `${uid}-${k.replace(/[^a-z0-9]/gi, '')}`, mode = modes[k] ?? 'managed', disc = current.get(k)?.disclosure;
      const usable = canManage && s.verified && inPolicy(s);
      return <fieldset key={k}>
        <legend>{s.name || s.accountId} · {s.role || '未標角色'} · {s.targetOrigin}</legend>
        {s.purpose ? <p className="muted">{s.purpose}</p> : null}
        <label className="settings-field" htmlFor={id}>登入模式
          <select id={id} className="text-input" value={mode} disabled={!canManage || busy} onChange={(e) => { setModes({ ...modes, [k]: e.target.value as ExecCredentialMode }); setSaved(false); }}>
            {(Object.keys(MODE_TEXT) as ExecCredentialMode[]).map((m) => <option key={m} value={m} disabled={m !== 'managed' && !usable && mode !== m}>{MODE_TEXT[m]}</option>)}
          </select></label>
        {!s.verified ? <p className="hint">此帳號在這個站台尚無有效的登入成功紀錄，只能使用受管登入。</p> : null}
        {s.verified && !inPolicy(s) ? <p className="hint">站台或登入入口不在此個體的執行政策站台內；請先於「執行環境」加入（會使環境檢查重做）。</p> : null}
        {mode === 'agent_direct' ? <p role="note" className="agent-status-bad">警告：agent_direct 會把這組測試帳號的登入欄位交給此指定個體的私有通道。交付後無法由平台收回，個體可能把它寫進報告、截圖或附件；請改用登入元件，或僅限測試專用帳號。{disc ? ` 已由 ${disc.approvedBy} 於 ${formatDate(disc.approvedAt)} 核准（環境 ${disc.environmentHash.slice(0, 14)}）。` : ''}</p> : null}
      </fieldset>;
    })}
    {newDirect.length > 0 ? <label className="agent-check agent-status-bad"><input type="checkbox" checked={confirm} onChange={(e) => setConfirm(e.target.checked)} />我確認 agent_direct 會把登入欄位交給此指定個體，並記錄我的核准、當前環境與時間。</label> : null}
    {error ? <div role="alert"><Notice message={error} /></div> : null}
    {saved ? <p role="status" className="muted">已儲存。</p> : null}
    {canManage ? <div className="action-row"><button type="submit" className="button primary" disabled={!valid || busy}>{busy ? '儲存中…' : '儲存帳號模式'}</button>
      {!valid && dirty && newDirect.length > 0 && !confirm ? <span className="muted">請勾選揭露確認。</span> : null}</div> : <p className="muted">需要工作區管理權限才能變更。</p>}
  </form>;
}

function AuditTable({ rows }: { rows: AgentAccountAudit[] }) {
  if (rows.length === 0) return <p className="muted">尚無交付紀錄。</p>;
  return <details><summary>交付稽核（最近 {rows.length} 筆，不含帳密）</summary>
    <table className="data-table"><thead><tr><th scope="col">時間</th><th scope="col">結果</th><th scope="col">帳號／站台</th><th scope="col">模式</th><th scope="col">收件端</th><th scope="col">階段</th><th scope="col">原因</th></tr></thead>
      <tbody>{rows.map((r) => <tr key={r.id}>
        <td>{formatDate(r.createdAt)}</td><td>{CREDENTIAL_OUTCOME_TEXT[r.outcome]}</td><td>{r.accountId?.slice(0, 8)} · {r.origin}</td><td>{r.mode ?? ''}</td>
        <td>{r.recipient ? RECIPIENT_TEXT[r.recipient] ?? r.recipient : ''}</td><td>{r.stage ?? ''}</td><td>{r.reason ? CREDENTIAL_REASON_TEXT[r.reason] ?? r.reason : ''}</td></tr>)}</tbody></table></details>;
}
type AgentAccountAudit = import('./agentExecutionTypes').CredentialAuditRow;
