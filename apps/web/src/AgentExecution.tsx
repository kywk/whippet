import { useCallback, useEffect, useId, useState } from 'react';
import { ApiError, errorMessage } from './api';
import { EXEC_STAGES, EXEC_STAGE_LABELS } from './agentExecutionTypes';
import type { AgentExecutionApi, ExecAccount, ExecCredentialMode, ExecDirectory, ExecProbe, ExecStage, ExecutionView } from './agentExecutionTypes';
import { CHECK_TEXT, reasonText } from './agentExecutionText';
import { Notice, formatDate } from './components';
import { useResource } from './hooks';

interface Props { api: AgentExecutionApi; workspaceId: string; instanceId: string; instanceName: string; canManage: boolean }

const PROBE_STATUS: Record<ExecProbe['status'], string> = { pending: '等待個體執行', passed: '已通過', failed: '未通過', expired: '已作廢或逾期' };
const MODE_TEXT: Record<ExecCredentialMode, string> = { managed: '受管登入（Whippet 代登入）', agent_tool: '登入元件（agent_tool）', agent_direct: 'Agent 直接取用（agent_direct）' };

/** 「執行環境」：政策、逐階段資格、最近一次檢查結果。檢查只會看到事實，不顯示目錄清單或頁面內容。 */
export function AgentExecution({ api, workspaceId, instanceId, instanceName, canManage }: Props) {
  const load = useCallback((signal: AbortSignal) => api.getExecution(workspaceId, instanceId, signal), [api, workspaceId, instanceId]);
  const { data, error, loading, retry } = useResource(load, true);
  const pending = data?.latestProbe?.status === 'pending';
  useEffect(() => {
    if (!pending) return;
    const t = window.setInterval(() => { if (!document.hidden) retry(); }, 4_000);
    return () => window.clearInterval(t);
  }, [pending, retry]);
  const [notice, setNotice] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [dirty, setDirty] = useState(false);

  async function recheck() {
    setBusy(true); setNotice(undefined);
    try { await api.startProbe(workspaceId, instanceId); setNotice('已發出檢查挑戰（5 分鐘內有效）。個體會在下次報到（約 30 秒內）實際啟動 Chromium、驗證目錄並逐站開啟。'); retry(); }
    catch (cause) { setNotice(cause instanceof ApiError && cause.code === 'not_configured' ? '請先儲存執行政策，且個體需至少報到一次。' : errorMessage(cause)); }
    finally { setBusy(false); }
  }

  return <section className="agent-exec" aria-label={`${instanceName} 的執行環境`}>
    <h5>執行環境</h5>
    <p className="hint">委派資格 ＝ 指派 ∩ 階段政策 ∩ 能力 ∩ 有效檢查。目錄、站台、環境或配對變更會讓舊檢查結果作廢。檢查只回報事實，不會顯示目錄清單或頁面內容。</p>
    <div role="status" aria-live="polite">
      {notice ? <Notice message={notice} /> : null}
      {error ? <Notice message={error} retry={retry} /> : null}
      {loading && !data ? <span className="muted">正在載入執行環境…</span> : null}
    </div>
    {data ? <>
      <Eligibility view={data} />
      <ProbeResult probe={data.latestProbe} />
      {canManage ? <div className="action-row">
        <button type="button" className="button secondary" disabled={busy || !data.configured || dirty || pending} onClick={() => void recheck()}
          aria-label={`重新檢查執行環境（${instanceName}）`}>{busy ? '發出中…' : pending ? '等待個體回報…' : '重新檢查'}</button>
        {!data.configured ? <span className="muted">先儲存政策後才能檢查。</span> : dirty ? <span className="muted">政策有未儲存的變更。</span> : null}
      </div> : null}
      {canManage ? <PolicyForm key={data.policy.revision} api={api} workspaceId={workspaceId} instanceId={instanceId} view={data} onDirty={setDirty}
        onSaved={(scopeChanged) => { setNotice(scopeChanged ? '政策已儲存；目錄或站台範圍已變更，舊檢查結果已作廢，請重新檢查。' : '政策已儲存。'); retry(); }} /> : <p className="hint">只有具管理權的人可修改政策或發起檢查。</p>}
    </> : null}
  </section>;
}

function Eligibility({ view }: { view: ExecutionView }) {
  return <div className="agent-grid-scroll"><table className="agent-grid">
    <caption className="muted">各階段委派資格</caption>
    <thead><tr><th scope="col">階段</th><th scope="col">資格</th><th scope="col">說明</th></tr></thead>
    <tbody>{EXEC_STAGES.map((stage) => {
      const e = view.eligibility.find((x) => x.stage === stage);
      const ok = e?.eligible === true;
      return <tr key={stage}>
        <th scope="row">{EXEC_STAGE_LABELS[stage]}</th>
        <td><span className={`chip ${ok ? 'ok' : 'warm'}`}>{ok ? '可委派' : '不可委派'}</span></td>
        <td>{ok ? (e!.requireManagedRecheck ? '可委派；結果須經受管複驗才可作發佈證據。' : '資格符合。')
          : <>{(e?.reasons ?? ['probe_missing']).map((r) => reasonText(r)).join('；')}
            <span className="hint agent-work-note">{e?.managedAlternative.available ? '可改用受管執行，但需你明確選擇；系統不會自動切換。' : ''}</span></>}</td>
      </tr>;
    })}</tbody>
  </table></div>;
}

function ProbeResult({ probe }: { probe?: ExecProbe }) {
  if (!probe) return <p className="muted">尚未做過環境檢查。</p>;
  return <div className="agent-probe-result">
    <strong>最近一次檢查</strong>{' '}
    <span className={`chip ${probe.status === 'passed' ? 'ok' : probe.status === 'pending' ? 'neutral' : 'warm'}`}>{PROBE_STATUS[probe.status]}</span>
    <span className="muted"> {probe.completedAt ? formatDate(probe.completedAt) : `挑戰到期 ${formatDate(probe.expiresAt)}`}{probe.browser ? ` · ${probe.browser}` : ''}</span>
    {probe.items.length ? <ul className="agent-probe">{probe.items.map((i, n) => <li key={n}>
      {CHECK_TEXT[i.check] ?? i.check}{i.target ? `（${i.target}）` : ''}：<strong>{i.status === 'ok' ? '通過' : '未通過'}</strong>{i.reason ? ` — ${reasonText(i.reason)}` : ''}
    </li>)}</ul> : null}
  </div>;
}

function PolicyForm({ api, workspaceId, instanceId, view, onSaved, onDirty }: { api: AgentExecutionApi; workspaceId: string; instanceId: string; view: ExecutionView; onSaved: (scopeChanged: boolean) => void; onDirty: (d: boolean) => void }) {
  const uid = useId();
  const p = view.policy;
  const [dir, setDir] = useState<ExecDirectory>(p.directory);
  const [origins, setOrigins] = useState(p.origins.join('\n'));
  const [checks, setChecks] = useState<Record<string, { path: string; marker: string }>>(() => Object.fromEntries(p.siteChecks.map((c) => [c.origin, { path: c.path ?? '', marker: c.marker ?? '' }])));
  const [stages, setStages] = useState<ExecStage[]>(p.stages);
  const [accounts, setAccounts] = useState<ExecAccount[]>(p.accounts);
  const [recheck, setRecheck] = useState(p.requireManagedRecheck);
  const [confirm, setConfirm] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const originList = origins.split('\n').map((s) => s.trim()).filter(Boolean);
  const needsDisclosure = accounts.some((a) => a.credentialMode === 'agent_direct' && !a.disclosure);
  const valid = stages.length > 0 && (dir.mode === 'isolated' || (dir.rootId ?? '') !== '') && (!needsDisclosure || confirm);
  const toggle = (s: ExecStage) => { setStages((x) => x.includes(s) ? x.filter((y) => y !== s) : [...x, s]); onDirty(true); };
  const touch = <T,>(set: (v: T) => void) => (v: T) => { set(v); onDirty(true); };

  async function save() {
    setBusy(true); setError(undefined);
    try {
      const saved = await api.putExecution(workspaceId, instanceId, {
        expectedRevision: p.revision, directory: dir.mode === 'isolated' ? { mode: 'isolated', access: 'read_write' } : { mode: 'existing', rootId: dir.rootId, relativePath: dir.relativePath || undefined, access: dir.access },
        origins: originList, siteChecks: originList.filter((o) => checks[o]?.path || checks[o]?.marker).map((o) => ({ origin: o, path: checks[o]?.path || undefined, marker: checks[o]?.marker || undefined })),
        stages, accounts: accounts.map(({ accountId, origin, credentialMode }) => ({ accountId, origin, credentialMode })), requireManagedRecheck: recheck, confirmDirectDisclosure: confirm,
      });
      onDirty(false); onSaved(saved.scopeRevision !== p.scopeRevision);
    } catch (cause) {
      setError(cause instanceof ApiError && cause.code === 'revision_conflict' ? '政策已被其他人更新，已重新載入最新內容，請重新確認後再儲存。' : errorMessage(cause));
      if (cause instanceof ApiError && cause.code === 'revision_conflict') onSaved(false);
    } finally { setBusy(false); }
  }

  return <details className="agent-exec-policy" open={!view.configured}>
    <summary>執行政策{view.configured ? `（版本 ${p.revision}）` : '（尚未設定）'}</summary>
    <form className="agent-form" onSubmit={(e) => { e.preventDefault(); if (valid && !busy) void save(); }}>
      <fieldset><legend>目錄</legend>
        <label className="agent-check"><input type="radio" name={`${uid}-mode`} checked={dir.mode === 'existing'} onChange={() => touch(setDir)({ mode: 'existing', rootId: dir.rootId, relativePath: dir.relativePath, access: 'read' })} />既有目錄（依個體登記的根目錄）</label>
        <label className="agent-check"><input type="radio" name={`${uid}-mode`} checked={dir.mode === 'isolated'} onChange={() => touch(setDir)({ mode: 'isolated', access: 'read_write' })} />隔離目錄（每次嘗試的臨時目錄，回收時清理）</label>
      </fieldset>
      {dir.mode === 'existing' ? <div className="row">
        <label className="settings-field">根目錄代號（rootId）<input className="text-input" value={dir.rootId ?? ''} maxLength={32} onChange={(e) => touch(setDir)({ ...dir, rootId: e.target.value.trim() })} /></label>
        <label className="settings-field">相對路徑<input className="text-input" value={dir.relativePath ?? ''} placeholder="例如 shop" onChange={(e) => touch(setDir)({ ...dir, relativePath: e.target.value.trim() })} /></label>
        <label className="settings-field">存取<select className="text-input" value={dir.access} onChange={(e) => touch(setDir)({ ...dir, access: e.target.value as ExecDirectory['access'] })}><option value="read">唯讀（檢查不會寫入）</option><option value="read_write">可寫（檢查只建立並回收專用測試檔）</option></select></label>
      </div> : null}
      <p className="hint">只接受個體安裝時登記的根目錄代號；相對路徑不可為絕對路徑或含「..」，連結超出根目錄會被個體拒絕。</p>
      <label className="settings-field">核准的站台（每行一個 origin）
        <textarea className="text-input" rows={3} value={origins} placeholder="https://shop.example.test" onChange={(e) => touch(setOrigins)(e.target.value)} /></label>
      {originList.length ? <fieldset><legend>檢查頁面（選填：預設開啟「/」）</legend>
        {originList.map((o) => <div className="row" key={o}>
          <span className="agent-instance-id">{o}</span>
          <label className="settings-field">無副作用頁面路徑<input className="text-input" value={checks[o]?.path ?? ''} placeholder="/health" onChange={(e) => { setChecks({ ...checks, [o]: { path: e.target.value.trim(), marker: checks[o]?.marker ?? '' } }); onDirty(true); }} /></label>
          <label className="settings-field">預期頁面標記<input className="text-input" value={checks[o]?.marker ?? ''} maxLength={128} onChange={(e) => { setChecks({ ...checks, [o]: { path: checks[o]?.path ?? '', marker: e.target.value } }); onDirty(true); }} /></label>
        </div>)}
      </fieldset> : null}
      <fieldset><legend>委派階段（未勾選者不會委派）</legend>
        {EXEC_STAGES.map((s) => <label key={s} className="agent-check"><input type="checkbox" checked={stages.includes(s)} onChange={() => toggle(s)} />{EXEC_STAGE_LABELS[s]}</label>)}
      </fieldset>
      <fieldset><legend>帳號與登入模式</legend>
        {accounts.map((a, i) => <div className="row" key={i}>
          <label className="settings-field">帳號 ID<input className="text-input" value={a.accountId} onChange={(e) => { setAccounts(accounts.map((x, j) => j === i ? { ...x, accountId: e.target.value.trim() } : x)); onDirty(true); }} /></label>
          <label className="settings-field">站台<select className="text-input" value={a.origin} onChange={(e) => { setAccounts(accounts.map((x, j) => j === i ? { ...x, origin: e.target.value } : x)); onDirty(true); }}>{originList.map((o) => <option key={o}>{o}</option>)}</select></label>
          <label className="settings-field">模式<select className="text-input" value={a.credentialMode} onChange={(e) => { setAccounts(accounts.map((x, j) => j === i ? { accountId: x.accountId, origin: x.origin, credentialMode: e.target.value as ExecCredentialMode } : x)); onDirty(true); }}>{(Object.keys(MODE_TEXT) as ExecCredentialMode[]).map((m) => <option key={m} value={m}>{MODE_TEXT[m]}</option>)}</select></label>
          <button type="button" className="button secondary" onClick={() => { setAccounts(accounts.filter((_, j) => j !== i)); onDirty(true); }} aria-label={`移除帳號 ${a.accountId || i + 1}`}>移除</button>
          {a.disclosure ? <span className="hint">已由 {a.disclosure.approvedBy} 於 {formatDate(a.disclosure.approvedAt)} 核准直接揭露。</span> : null}
        </div>)}
        <button type="button" className="button secondary" disabled={originList.length === 0} onClick={() => { setAccounts([...accounts, { accountId: '', origin: originList[0]!, credentialMode: 'managed' }]); onDirty(true); }}>新增帳號</button>
      </fieldset>
      {accounts.some((a) => a.credentialMode === 'agent_direct') ? <label className="agent-check agent-status-bad"><input type="checkbox" checked={confirm} onChange={(e) => setConfirm(e.target.checked)} />我確認 agent_direct 會把登入欄位交給此指定個體，並記錄核准人、環境與時間。</label> : null}
      <label className="agent-check"><input type="checkbox" checked={recheck} onChange={(e) => touch(setRecheck)(e.target.checked)} />正式驗證須強制受管複驗</label>
      {error ? <div role="alert"><Notice message={error} /></div> : null}
      <div className="action-row"><button type="submit" className="button primary" disabled={!valid || busy}>{busy ? '儲存中…' : '儲存政策'}</button>
        {!valid ? <span className="muted">請選至少一個階段、填寫根目錄代號{needsDisclosure ? '並勾選揭露確認' : ''}。</span> : null}</div>
    </form>
  </details>;
}
