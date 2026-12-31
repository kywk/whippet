import { useCallback, useEffect, useId, useRef, useState } from 'react';
import { ApiError, errorMessage } from './api';
import { AGENT_ROLE_LABELS } from './agentTypes';
import type { AgentBridgeApi, AgentRole, AgentSource } from './agentTypes';
import type { AgentInstance, AgentPairing } from './agentBridgeTypes';
import { instanceStatus, phaseText, redispatchText, statusText } from './agentBridgeStatus';
import { Notice, formatDate } from './components';
import { useResource } from './hooks';
import { AgentExecution } from './AgentExecution';
import { AgentAccountModes } from './AgentAccountModes';

const REFRESH_MS = 15_000;

interface Props {
  api: AgentBridgeApi;
  source: AgentSource;
  /** 工作區來源面板傳入；全站面板省略並以 workspaces 供選。 */
  workspaceId?: string;
  workspaces?: { id: string; name: string }[];
  canManage: boolean;
}

function useNow(ms: number) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => { const t = window.setInterval(() => setNow(Date.now()), ms); return () => window.clearInterval(t); }, [ms]);
  return now;
}

const statusTones = { ok: 'success', warm: 'warning', bad: 'danger', neutral: undefined } as const;

export function AgentInstances({ api, source, workspaceId, workspaces, canManage }: Props) {
  const load = useCallback((signal: AbortSignal) => api.listInstances(workspaceId, source.id, signal), [api, workspaceId, source.id]);
  const { data, error, loading, retry } = useResource(load, true);
  const now = useNow(5_000);
  const [notice, setNotice] = useState<string>();
  const [revoking, setRevoking] = useState<AgentInstance>();
  const [revokeBusy, setRevokeBusy] = useState(false);
  const [revokeError, setRevokeError] = useState<string>();

  // 輪詢不阻塞：分頁隱藏時暫停，回到前景立即重查。
  useEffect(() => {
    const tick = () => { if (!document.hidden) retry(); };
    const t = window.setInterval(tick, REFRESH_MS);
    document.addEventListener('visibilitychange', tick);
    return () => { window.clearInterval(t); document.removeEventListener('visibilitychange', tick); };
  }, [retry]);

  async function confirmRevoke() {
    if (!revoking) return;
    setRevokeBusy(true); setRevokeError(undefined);
    try {
      await api.revokeInstance(workspaceId, source.id, revoking.id);
      setNotice(`已撤銷「${revoking.name ?? revoking.id}」：停止新領件、續租與取密，進行中的工作轉入回收與對帳。`);
      setRevoking(undefined); retry();
    } catch (cause) { setRevokeError(cause instanceof ApiError && cause.status === 404 ? '找不到此個體，可能已被撤銷。' : errorMessage(cause)); }
    finally { setRevokeBusy(false); }
  }

  const list = data ?? [];
  return <section className="agent-instances" aria-label={`${source.name} 的配對與個體`}>
    <h4>配對與個體</h4>
    {canManage ? <PairingPanel api={api} source={source} workspaceId={workspaceId} workspaces={workspaces} onIssued={retry} /> : <p className="hint">只有具管理權的人可簽發配對碼或撤銷個體。</p>}
    <div role="status" aria-live="polite">
      {notice ? <Notice message={notice} /> : null}
      {error ? <Notice message={error} retry={retry} /> : null}
      {loading && !data ? <span className="muted">正在載入個體…</span> : null}
    </div>
    <div className="action-row">
      <button type="button" className="button secondary" disabled={loading} onClick={retry} aria-label={`重新整理個體（${source.name}）`}>{loading ? '更新中…' : '重新整理'}</button>
      <span className="muted">每 {REFRESH_MS / 1000} 秒自動更新</span>
    </div>
    {data && list.length === 0 ? <p className="muted">尚無配對個體。簽發一次性碼並在外部主機執行安裝指令後，個體會出現在這裡。</p> : null}
    <ul className="agent-instance-list">
      {list.map((instance) => <InstanceCard key={instance.id} api={api} workspaceId={workspaceId} instance={instance} now={now} canManage={canManage} onRevoke={() => { setRevoking(instance); setRevokeError(undefined); }} />)}
    </ul>
    <details className="agent-rotation">
      <summary>憑證輪替與失聯處理</summary>
      <p className="hint">Bridge 會以目前憑證自動輪替（舊世代立即失效），不需要在這裡操作，也不會再顯示任何秘密。個體失聯或憑證遺失時無法輪替：請簽發新的一次性碼重新配對，並撤銷舊個體。配對碼 10 分鐘內有效、只能兌換一次；回應遺失請撤銷後重新配對。</p>
    </details>
    {revoking ? <RevokeDialog instance={revoking} busy={revokeBusy} error={revokeError} onCancel={() => setRevoking(undefined)} onConfirm={() => void confirmRevoke()} /> : null}
  </section>;
}

function InstanceCard({ api, workspaceId, instance, now, canManage, onRevoke }: { api: AgentBridgeApi; workspaceId?: string; instance: AgentInstance; now: number; canManage: boolean; onRevoke: () => void }) {
  const status = instanceStatus(instance, now);
  const text = statusText[status];
  const title = instance.name ?? instance.id;
  return <li className="agent-instance">
    <div className="agent-source-head">
      <strong>{title}</strong>
      <span className="ds-status" data-tone={statusTones[text.tone]}>{text.label}</span>
      {instance.name ? <span className="muted agent-instance-id">{instance.id}</span> : null}
    </div>
    <p className={`hint${status === 'offline' ? ' agent-status-bad' : ''}`}>{text.hint}</p>
    <dl className="agent-facts">
      <div><dt>版本</dt><dd>{instance.version ?? '—'}{instance.generation !== undefined ? ` · 憑證世代 ${instance.generation}` : ''}</dd></div>
      <div><dt>容量</dt><dd>{instance.activeAttempts} / {instance.capacity} 席位使用中</dd></div>
      <div><dt>最後心跳</dt><dd>{instance.lastSeenAt ? formatDate(instance.lastSeenAt) : '尚未回報'}</dd></div>
      <div><dt>配對時間</dt><dd>{instance.pairedAt ? formatDate(instance.pairedAt) : '—'}{instance.revokedAt ? ` · 撤銷於 ${formatDate(instance.revokedAt)}` : ''}</dd></div>
      <div><dt>能力</dt><dd>
        {instance.playwright ? `Playwright ${instance.playwright}` : 'Playwright 未回報'}
        {instance.browsers.length ? ` · 瀏覽器：${instance.browsers.join('、')}` : ''}
        {instance.skills.length ? ` · 技能：${instance.skills.join('、')}` : ''}
      </dd></div>
    </dl>
    <div>
      <strong className="agent-work-title">當前工作</strong>
      {instance.work.length === 0 ? <p className="muted">目前沒有工作。</p> : <ul className="agent-work">
        {instance.work.map((w) => <li key={w.attemptId}>
          <span className="ds-status" data-tone={w.phase === 'reconciling' ? 'warning' : undefined}>{phaseText[w.phase]}</span>
          {' '}嘗試 {w.attemptId}{w.runId ? ` · 執行 ${w.runId}` : ''}{w.stage ? ` · 階段 ${w.stage}` : ''}
          {w.leaseExpiresAt && w.phase !== 'closed' ? ` · 租約至 ${formatDate(w.leaseExpiresAt)}` : ''}
          <span className="hint agent-work-note">{w.phase === 'reconciling' ? '對帳中，不會自動改派、切模型或換執行位置。' : ''}{redispatchText(w.phase, w.reclaimed)}</span>
        </li>)}
      </ul>}
    </div>
    {workspaceId && instance.state === 'connected' ? <AgentExecution api={api} workspaceId={workspaceId} instanceId={instance.id} instanceName={title} canManage={canManage} /> : null}
    {workspaceId && instance.state === 'connected' ? <AgentAccountModes api={api} workspaceId={workspaceId} instanceId={instance.id} instanceName={title} canManage={canManage} /> : null}
    {canManage && instance.state !== 'revoked' ? <div className="action-row">
      <button type="button" className="button danger-button" onClick={onRevoke} aria-label={`撤銷個體（${title}）`}>撤銷</button>
    </div> : null}
  </li>;
}

function RevokeDialog({ instance, busy, error, onCancel, onConfirm }: { instance: AgentInstance; busy: boolean; error?: string; onCancel: () => void; onConfirm: () => void }) {
  const dialog = useRef<HTMLDialogElement>(null);
  const cancelButton = useRef<HTMLButtonElement>(null);
  useEffect(() => { const el = dialog.current; el?.showModal(); cancelButton.current?.focus(); return () => el?.close(); }, []);
  const active = instance.work.filter((w) => w.phase !== 'closed').length;
  return <dialog ref={dialog} className="discard-dialog" aria-labelledby="revoke-title" onCancel={(e) => { if (busy) e.preventDefault(); else onCancel(); }}>
    <h2 id="revoke-title">確認撤銷「{instance.name ?? instance.id}」？</h2>
    <p>撤銷後此個體立即不能領取新工作、續租、呼叫工具或取得帳密，且無法復原；要再接單必須重新配對。</p>
    <p>{active > 0 ? `目前有 ${active} 件進行中的工作，會進入回收與對帳；舊嘗試確認終止並回收前不能手動另派。` : '目前沒有進行中的工作。'}</p>
    {error ? <div role="alert"><Notice message={error} /></div> : null}
    <div className="action-row">
      <button type="button" className="button danger-button" disabled={busy} onClick={onConfirm}>{busy ? '撤銷中…' : '確認撤銷'}</button>
      <button ref={cancelButton} type="button" className="button secondary" disabled={busy} onClick={onCancel}>取消</button>
    </div>
  </dialog>;
}

interface PairingProps { api: AgentBridgeApi; source: AgentSource; workspaceId?: string; workspaces?: { id: string; name: string }[]; onIssued: () => void }

/** 一次性碼只存在於這個元件的 state：不寫入 storage／URL，關閉、過期或卸載即清除，重新整理不會重發。 */
function PairingPanel({ api, source, workspaceId, workspaces, onIssued }: PairingProps) {
  const uid = useId();
  const [roles, setRoles] = useState<AgentRole[]>(source.roles);
  const [picked, setPicked] = useState<string[]>(workspaceId ? [workspaceId] : []);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [pairing, setPairing] = useState<AgentPairing>();
  const [copied, setCopied] = useState<string>();
  const now = useNow(1_000);
  const expired = pairing ? Date.parse(pairing.expiresAt) <= now : false;
  const remaining = pairing ? Math.max(0, Math.ceil((Date.parse(pairing.expiresAt) - now) / 1000)) : 0;
  useEffect(() => { if (expired) setPairing(undefined); }, [expired]);

  const toggle = <T extends string>(list: T[], v: T) => list.includes(v) ? list.filter((x) => x !== v) : [...list, v];
  const valid = roles.length > 0 && picked.length > 0;

  async function issue() {
    setBusy(true); setError(undefined); setCopied(undefined);
    try { setPairing(await api.createPairing(workspaceId, source.id, { roles, workspaceIds: picked })); onIssued(); }
    catch (cause) { setError(errorMessage(cause)); }
    finally { setBusy(false); }
  }
  async function copy(label: string, value: string) {
    try { await navigator.clipboard.writeText(value); setCopied(`已複製${label}`); } catch { setCopied('無法自動複製，請手動選取文字。'); }
  }

  return <div className="agent-pairing">
    <form className="agent-form" onSubmit={(e) => { e.preventDefault(); if (valid && !busy) void issue(); }}>
      <fieldset><legend>此配對碼可服務的角色</legend>
        {source.roles.map((role) => <label key={role} className="agent-check"><input type="checkbox" checked={roles.includes(role)} onChange={() => setRoles((r) => toggle(r, role))} />{AGENT_ROLE_LABELS[role]}</label>)}
      </fieldset>
      {workspaceId ? <p className="hint">此工作區來源的個體只能服務本工作區。</p> : <fieldset><legend>可服務的工作區</legend>
        {(workspaces ?? []).length === 0 ? <span className="muted">沒有可選的工作區。</span> : workspaces!.map((w) => <label key={w.id} className="agent-check"><input type="checkbox" checked={picked.includes(w.id)} onChange={() => setPicked((p) => toggle(p, w.id))} />{w.name}</label>)}
      </fieldset>}
      <div className="action-row">
        <button type="submit" className="button primary" disabled={!valid || busy} aria-describedby={`${uid}-once`}>{busy ? '簽發中…' : pairing ? '再簽發一組新碼' : '簽發一次性配對碼'}</button>
      </div>
      <p id={`${uid}-once`} className="hint">配對碼只顯示一次，10 分鐘內有效、只能兌換一次；重新整理或關閉後無法再查看。</p>
    </form>
    {error ? <div role="alert"><Notice message={error} /></div> : null}
    {pairing ? <div className="agent-secret" role="group" aria-label="一次性配對碼">
      <p className="agent-status-bad"><strong>請現在複製：</strong>此碼不會再次顯示。{expired ? '' : `剩餘 ${Math.floor(remaining / 60)} 分 ${String(remaining % 60).padStart(2, '0')} 秒（到期時間 ${formatDate(pairing.expiresAt)}）。`}</p>
      <label className="settings-field">一次性碼
        <input className="text-input agent-code" readOnly value={pairing.code} onFocus={(e) => e.currentTarget.select()} autoComplete="off" /></label>
      <label className="settings-field">安裝指令
        <textarea className="text-input agent-code" readOnly rows={3} value={pairing.installCommand} onFocus={(e) => e.currentTarget.select()} /></label>
      {pairing.installSteps.length ? <ol className="agent-steps">{pairing.installSteps.map((s, i) => <li key={i}>{s}</li>)}</ol> : null}
      <div className="action-row">
        <button type="button" className="button secondary" onClick={() => void copy('一次性碼', pairing.code)}>複製碼</button>
        <button type="button" className="button secondary" onClick={() => void copy('安裝指令', pairing.installCommand)}>複製安裝指令</button>
        <button type="button" className="button secondary" onClick={() => { setPairing(undefined); setCopied(undefined); }}>我已保存，關閉並清除</button>
      </div>
      <div role="status" aria-live="polite">{copied ? <span className="muted">{copied}</span> : null}</div>
    </div> : null}
  </div>;
}
