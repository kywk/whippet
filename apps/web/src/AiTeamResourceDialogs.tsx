import { useCallback, useId, useState } from 'react';
import { ApiError } from './api';
import { AiDialog, AiOneTimeToken, collectAiPages } from './TeamManagementUI';
import type { AiSupervisor, AiSupervisorApi } from './aiSupervisorTypes';
import type { NewTeamNode, NewTeamWorker, TeamNode, TeamWorker } from './aiTeamTypes';
import { Loading, Notice } from './components';
import { useResource } from './hooks';
import { isActiveRun } from './types';
import type { Run, WorkspaceDetail } from './types';

export type TeamEnrollment = { action: 'createNode' | 'createWorker'; requestId: string; workspaceId: string };
export type TeamAccessRequest = { action: 'issueNode'; node: TeamNode; requestId: string }
  | { action: 'issueWorker'; worker: TeamWorker; requestId: string };
export type TeamReceipt = { kind: 'node' | 'worker'; title: string; id: string; token?: string; url?: string };
export type TeamWorkerAction = { action: 'accepting'; worker: TeamWorker; accepting: boolean }
  | { action: 'cancel'; worker: TeamWorker; run: Run; attemptId: string; requestId: string }
  | { action: 'stop'; worker: TeamWorker; requestId: string };

export function canSetAccepting(worker: TeamWorker) {
  return worker.allowedActions.includes('set_accepting') && (worker.accepting ||
    (worker.connection === 'online' && (worker.origin.kind === 'external' || worker.process?.state === 'ready')));
}

export function canStopWorker(worker: TeamWorker) {
  return worker.allowedActions.includes('stop') && worker.origin.kind === 'managed' && !!worker.process &&
    !worker.process.reclaimed && worker.process.state !== 'stopping';
}

export function canCancelAttempt(worker: TeamWorker, run: Run) {
  const attempt = run.team?.attempt;
  return worker.allowedActions.includes('cancel') && attempt?.workerId === worker.id && attempt.workspaceId === worker.workspaceId &&
    attempt.assignmentVersion <= worker.assignmentVersion &&
    isActiveRun(run) && run.status !== 'queued' && run.status !== 'cancelling' && run.team?.cancellation?.state !== 'requested';
}

export function TeamEnrollmentDialog({ enrollment, workspaces, busy, saving, retryOnly, error, onError, onClose, onCreateNode, onCreateWorker }: {
  enrollment: TeamEnrollment; workspaces: WorkspaceDetail[]; busy: boolean; saving: boolean; retryOnly: boolean; error?: string;
  onError: (message: string) => void; onClose: () => void;
  onCreateNode: (input: NewTeamNode) => void; onCreateWorker: (input: NewTeamWorker) => void;
}) {
  const node = enrollment.action === 'createNode';
  const [name, setName] = useState('');
  const [workspaceId, setWorkspaceId] = useState(enrollment.workspaceId);
  const [workspaceIds, setWorkspaceIds] = useState(enrollment.workspaceId ? [enrollment.workspaceId] : []);
  const id = useId();
  const disabled = busy || retryOnly;
  const title = node ? '建立執行節點' : '登錄外部 Worker';
  return <AiDialog title={title} text={node ? '選擇節點可服務的 Workspace，建立後會核發專用 Bearer。'
    : '為一個 Workspace 登錄外部 Worker，建立後會核發專用 MCP 憑證。'}
    busy={saving} error={error} onClose={onClose}>
    <form className="ai-dialog-form" method="post" onSubmit={(event) => {
      event.preventDefault();
      if (busy) return;
      if (node) {
        if (!workspaceIds.length || workspaceIds.length > 100 || !workspaceIds.every((id) => workspaces.some((workspace) => workspace.id === id))) {
          onError('請選擇 1 至 100 個使用中的 Workspace。');
          return;
        }
        onCreateNode({ requestId: enrollment.requestId, nodeId: name, workspaceIds });
        return;
      }
      const trimmed = name.trim();
      if (!trimmed || new TextEncoder().encode(trimmed).length > 200) {
        onError('Worker 名稱去除前後空白後須為 1 至 200 UTF-8 bytes。');
        return;
      }
      if (!workspaces.some((workspace) => workspace.id === workspaceId)) { onError('請選擇使用中的 Workspace。'); return; }
      onCreateWorker({ requestId: enrollment.requestId, name: trimmed, workspaceId });
    }}>
      <div className="settings-field">
        <label htmlFor={`${id}-name`}>{node ? '節點 ID' : 'Worker 名稱'}</label>
        {node ? <p id={`${id}-hint`} className="muted">以英數字開頭，最多 128 字元。可使用英數字、句點、底線及連字號。</p> : null}
        <input id={`${id}-name`} className="text-input" required autoComplete="off" disabled={disabled}
          pattern={node ? '[A-Za-z0-9][A-Za-z0-9._\\-]{0,127}' : undefined} aria-describedby={node ? `${id}-hint` : undefined}
          value={name} onChange={(event) => setName(event.target.value)} />
      </div>
      {node ? <fieldset className="ai-fieldset" disabled={disabled}>
        <legend>服務 Workspace</legend>
        <div className="ai-workspace-options">{workspaces.map((workspace) => <label key={workspace.id}>
          <input type="checkbox" checked={workspaceIds.includes(workspace.id)} onChange={(event) => {
            const checked = event.target.checked;
            setWorkspaceIds((current) => checked ? [...current, workspace.id] : current.filter((entry) => entry !== workspace.id));
          }} />{workspace.name}
        </label>)}</div>
      </fieldset> : <div className="settings-field">
        <label htmlFor={`${id}-workspace`}>Workspace</label>
        <select id={`${id}-workspace`} className="text-input" required disabled={disabled}
          value={workspaceId} onChange={(event) => setWorkspaceId(event.target.value)}>
          <option value="">選擇 Workspace</option>
          {workspaces.map((workspace) => <option key={workspace.id} value={workspace.id}>{workspace.name}</option>)}
        </select>
      </div>}
      {!workspaces.length ? <p className="muted">目前沒有使用中的 Workspace。</p> : null}
      <div className="action-row ai-actions">
        <button type="button" data-dialog-cancel className="button secondary" disabled={saving} onClick={onClose}>返回</button>
        <button type="submit" className="button primary" disabled={busy || workspaces.length === 0}>
          {saving ? '送出中…' : retryOnly ? '以相同請求確認結果' : title}
        </button>
      </div>
    </form>
  </AiDialog>;
}

export function TeamAccessDialog({ request, busy, saving, stale, error, onConfirm, onClose }: {
  request: TeamAccessRequest; busy: boolean; saving: boolean; stale: boolean; error?: string;
  onConfirm: () => void; onClose: () => void;
}) {
  const tokenId = request.action === 'issueNode' ? request.node.accessTokenId : request.worker.accessTokenId;
  const name = request.action === 'issueNode' ? request.node.id : request.worker.name;
  const title = tokenId ? '換發專用憑證' : '核發專用憑證';
  const consequence = tokenId ? '換發後原憑證會失效，執行端須重新報到。'
    : request.action === 'issueNode' ? '切換後，舊共用 Bearer 對此節點失效。' : '';
  return <AiDialog title={title} text={`為 ${name} ${title}。${consequence}`}
    busy={saving} error={stale ? '資源或目前憑證已變更，請關閉後重新確認。' : error} onClose={onClose}>
    <div className="action-row ai-actions">
      <button type="button" data-dialog-cancel className="button secondary" disabled={saving} onClick={onClose}>返回</button>
      <button type="button" className="button primary" disabled={busy || stale} onClick={onConfirm}>{saving ? '送出中…' : title}</button>
    </div>
  </AiDialog>;
}

export function managementSeats(supervisor: AiSupervisor, workspaceId: string): number | null {
  const workspace = supervisor.workspaces.find((entry) => entry.workspaceId === workspaceId);
  if (!workspace) return null;
  const registered = workspace.registrationId && (workspace.connection === 'online' || workspace.connection === 'reconciling');
  const limit = Math.min(supervisor.limits.workers, registered ? workspace.capabilities?.maxWorkers ?? supervisor.limits.workers : supervisor.limits.workers);
  return Math.max(0, limit - workspace.capacity.assignedWorkers);
}

export function TeamAssignmentDialog({ worker, api, reload, busy: workerBusy, saving, stale, error, onAccessChanged, onAssign, onClose }: {
  worker: TeamWorker; api: AiSupervisorApi; reload: number; busy: boolean; saving: boolean; stale: boolean; error?: string;
  onAccessChanged: () => void; onAssign: (supervisor: AiSupervisor) => void; onClose: () => void;
}) {
  const id = useId();
  const [selected, setSelected] = useState('');
  const { workspaceId } = worker;
  const load = useCallback(async (signal: AbortSignal) => {
    try {
      const items = await collectAiPages((after) => {
        signal.throwIfAborted();
        return api.list(after, signal, workspaceId);
      });
      return { reload, items };
    } catch (cause) {
      if (!signal.aborted && cause instanceof ApiError && (cause.status === 401 || cause.status === 403)) onAccessChanged();
      throw cause;
    }
  }, [api, onAccessChanged, reload, workspaceId]);
  const roster = useResource(load, true);
  const supervisors = roster.data?.reload === reload ? roster.data.items : undefined;
  const busy = workerBusy || roster.loading || (!supervisors && !roster.error);
  const reassign = worker.supervisorId !== null;
  const eligible = (supervisors ?? []).filter((supervisor) => supervisor.id !== worker.supervisorId && supervisor.enabled && supervisor.workspaceIds.includes(workspaceId))
    .map((supervisor) => ({ supervisor, seats: managementSeats(supervisor, workspaceId) }));
  const available = eligible.some(({ seats }) => seats !== null && seats > 0);
  const target = eligible.find(({ supervisor }) => supervisor.id === selected);
  return <AiDialog title={reassign ? '改派 Worker' : '指派 Worker'} text={`為 ${worker.name} 選擇同一 Workspace 的主管。${reassign ? '進行中的任務繼續使用原主管的指派。' : ''}`}
    busy={saving} error={error ?? (stale ? 'Worker 指派狀態已變更，請關閉後重新確認。' : undefined)} onClose={onClose}>
    {roster.error ? <Notice message={roster.error} retry={roster.retry} /> : null}
    {!supervisors && !roster.error ? <Loading text="正在載入主管選項…" /> : null}
    <form className="ai-dialog-form" method="post" onSubmit={(event) => {
      event.preventDefault();
      if (busy || stale || !target?.seats) return;
      onAssign(target.supervisor);
    }}>
      <div className="settings-field">
        <label htmlFor={id}>直屬主管</label>
        <select id={id} className="text-input" value={selected} required disabled={busy || stale || !available}
          onChange={(event) => setSelected(event.target.value)}>
          <option value="">選擇主管</option>
          {eligible.map(({ supervisor, seats }) => <option key={supervisor.id} value={supervisor.id} disabled={!seats}>
            {supervisor.name} · {seats === null ? '管理名額未知' : seats ? `剩餘 ${seats} 席` : '無可用管理名額'}
          </option>)}
        </select>
      </div>
      {supervisors && !available ? <p className="muted">{eligible.length ? '目前沒有可指派的主管名額。' : '此 Workspace 尚無已啟用的主管。'}</p> : null}
      <div className="action-row ai-actions">
        <button type="button" data-dialog-cancel className="button secondary" disabled={saving} onClick={onClose}>返回</button>
        <button type="submit" className="button primary" disabled={busy || stale || !available}>{saving ? '送出中…' : reassign ? '確認改派' : '確認指派'}</button>
      </div>
    </form>
  </AiDialog>;
}

export function TeamWorkerActionDialog({ request, busy, saving, stale, retryOnly, error, onConfirm, onClose }: {
  request: TeamWorkerAction; busy: boolean; saving: boolean; stale: boolean; retryOnly: boolean; error?: string;
  onConfirm: () => void; onClose: () => void;
}) {
  const { worker } = request;
  const title = request.action === 'cancel' ? '取消指定任務' : request.action === 'stop' ? '停止受管程序' : request.accepting ? '恢復接單' : '停用接單';
  const message = request.action === 'cancel' ? '將向這筆執行嘗試要求取消。若執行端離線，會保留取消要求並等待確認。'
    : request.action === 'stop' ? '將停用接單並要求節點停止指定程序。節點確認回收後才會釋放名額。'
      : request.accepting ? '恢復後，Worker 就緒且有可用名額時可接收新工作。'
        : '提交後即停用新派工與接單。進行中的任務可繼續執行。';
  const confirmLabel = request.action === 'cancel' ? '確認取消任務' : request.action === 'stop' ? '確認停止程序' : `確認${title}`;
  return <AiDialog title={title} text={`${worker.name}。${message}`} busy={saving}
    error={error ?? (stale ? '操作目標的指派或執行狀態已更新，請關閉後重新確認。' : undefined)} onClose={onClose}>
    {request.action === 'cancel' ? <dl className="ai-meta">
      <div><dt>Run ID</dt><dd className="identifier">{request.run.id}</dd></div>
      <div><dt>Attempt ID</dt><dd className="identifier">{request.attemptId}</dd></div>
    </dl> : null}
    {request.action === 'stop' && worker.origin.kind === 'managed' ? <dl className="ai-meta">
      <div><dt>執行節點</dt><dd>{worker.origin.nodeId}</dd></div>
      <div><dt>啟動識別</dt><dd className="identifier">{worker.origin.launchId}</dd></div>
    </dl> : null}
    <div className="action-row ai-actions">
      <button type="button" data-dialog-cancel className="button secondary" disabled={saving} onClick={onClose}>返回</button>
      <button type="button" className={request.action === 'accepting' ? 'button primary' : 'button danger-button'} disabled={busy || stale} onClick={onConfirm}>
        {saving ? '送出中…' : retryOnly ? '以相同請求確認結果' : confirmLabel}
      </button>
    </div>
  </AiDialog>;
}

export function TeamCredentialReceipt({ receipt, onClear, onClose }: { receipt: TeamReceipt; onClear: () => void; onClose: () => void }) {
  const node = receipt.kind === 'node';
  const serverUrl = node ? receipt.url?.replace(/^wss:/, 'https:').replace(/\/api\/manager\/connect$/, '') : undefined;
  return <AiDialog title="專用憑證收據" text={receipt.title} busy={false} onClose={onClose}>
    <div className="ai-stack">
      {receipt.url ? <p>連線 URL <code className="identifier">{receipt.url}</code></p> : null}
      {serverUrl ? <p>將 <code>SERVER_URL</code> 設為 <code className="identifier">{serverUrl}</code>，<code>MANAGER_ID</code> 設為
        {' '}<code>{receipt.id}</code>，並以 <code>MANAGER_TOKEN</code> 提供憑證。</p> : null}
      {!node && receipt.url ? <p>將 <code>WHIPPET_MCP_URL</code> 設為上述 URL，以 <code>WHIPPET_AGENT_TOKEN</code> 提供專用 Worker 憑證。</p> : null}
      <AiOneTimeToken token={receipt.token} onClear={onClear} reissueHint="如需新的憑證，可在名冊換發。" />
      <button type="button" data-dialog-cancel className="button secondary ai-fit" onClick={onClose}>完成</button>
    </div>
  </AiDialog>;
}
