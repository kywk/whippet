import { useId, useState } from 'react';
import { AiDialog, AiOneTimeToken } from './TeamManagementUI';
import type { AiWorkspaceDirectory } from './TeamManagementUI';
import type { AiSupervisor, AiSupervisorAccess, AiSupervisorOperation, AiSupervisorWorkspace, NewAiSupervisor, SupervisorPolicySettings } from './aiSupervisorTypes';

export const supervisorOperationLabels: Record<AiSupervisorOperation, string> = {
  launch: '啟動 Worker', dispatch: '派工', set_accepting: '切換接單', cancel: '取消任務', stop: '停止程序',
};
const editableOperations = ['launch', 'dispatch'] as const;

export type SupervisorEnrollment =
  | { action: 'create'; requestId: string }
  | { action: 'workspaces'; supervisor: AiSupervisor };

export type SupervisorCredentialRequest = {
  action: 'access';
  supervisor: AiSupervisor;
  workspace: AiSupervisorWorkspace;
  requestId: string;
};

export type SupervisorReceipt = {
  supervisorName: string;
  workspaceName: string;
  access: Pick<AiSupervisorAccess, 'token' | 'url'>;
};

export function SupervisorEnrollmentDialog({ enrollment, directory, busy, saving, stale, retryOnly, error, onError, onClose, onCreate, onSavePolicy }: {
  enrollment: SupervisorEnrollment; directory: AiWorkspaceDirectory; busy: boolean; saving: boolean; stale: boolean; retryOnly: boolean; error?: string;
  onError: (message: string) => void; onClose: () => void;
  onCreate: (input: NewAiSupervisor) => void; onSavePolicy: (supervisor: AiSupervisor, settings: SupervisorPolicySettings) => void;
}) {
  const supervisor = enrollment.action === 'workspaces' ? enrollment.supervisor : undefined;
  const [name, setName] = useState('');
  const [modelMode, setModelMode] = useState<NewAiSupervisor['modelMode']>('managed');
  const [assigned, setAssigned] = useState(supervisor?.workspaceIds ?? []);
  const [operations, setOperations] = useState(supervisor?.operations ?? []);
  const [workers, setWorkers] = useState(String(supervisor?.limits.workers ?? 0));
  const [launches, setLaunches] = useState(String(supervisor?.limits.launches ?? 0));
  const ids = useId();
  const currentIds = supervisor?.workspaceIds ?? [];
  const available = (directory.data ?? []).filter((workspace) => workspace.management.state === 'active' || currentIds.includes(workspace.id));
  const choices = [
    ...available.map(({ id, name }) => ({ id, name })),
    ...currentIds.filter((id) => !available.some((workspace) => workspace.id === id)).map((id) => ({ id, name: id })),
  ];

  return <AiDialog title={supervisor ? '配置 Workspace' : '建立 AI 主管'}
    text={supervisor ? `調整 ${supervisor.name} 的服務範圍、操作授權與配額。移除 Workspace 授權會使該 Workspace 的主管憑證及登錄失效。`
      : '建立主管身分並選擇可服務的 Workspace，接著可在名冊核發專用憑證。'}
    busy={saving} error={stale ? '主管政策已變更，請關閉表單並重新開啟。' : error} onClose={onClose}>
    <form method="post" className="ai-dialog-form" onSubmit={(event) => {
      event.preventDefault();
      if (busy || stale) return;
      if (assigned.length > 100) { onError('每位主管最多可服務 100 個 Workspace。'); return; }
      if (enrollment.action === 'workspaces') {
        onSavePolicy(enrollment.supervisor, { workspaceIds: assigned, operations, limits: { workers: Number(workers), launches: Number(launches) } });
        return;
      }
      const trimmed = name.trim();
      if (!trimmed || new TextEncoder().encode(trimmed).length > 200) {
        onError('主管名稱去除前後空白後須為 1 至 200 UTF-8 bytes。');
        event.currentTarget.querySelector<HTMLInputElement>('input[name="name"]')?.focus();
        return;
      }
      onCreate({ name: trimmed, modelMode, workspaceIds: assigned, requestId: enrollment.requestId });
    }}>
      {!supervisor ? <>
        <div className="settings-field">
          <label htmlFor={`${ids}-name`}>主管名稱</label>
          <input id={`${ids}-name`} name="name" className="text-input" value={name} required
            disabled={busy || retryOnly} onChange={(event) => setName(event.target.value)} />
        </div>
        <div className="settings-field">
          <label htmlFor={`${ids}-mode`}>模型來源</label>
          <select id={`${ids}-mode`} name="modelMode" className="text-input" value={modelMode} disabled={busy || retryOnly}
            onChange={(event) => setModelMode(event.target.value === 'managed' ? 'managed' : 'self_managed')}>
            <option value="managed">平台代管</option><option value="self_managed">主管自帶</option>
          </select>
        </div>
      </> : null}
      <fieldset className="ai-fieldset" disabled={busy || stale || retryOnly}>
        <legend>服務 Workspace</legend>
        {choices.length ? <div className="ai-workspace-options">{choices.map(({ id, name }) => <label key={id}>
          <input type="checkbox" name="workspaceIds" value={id} checked={assigned.includes(id)}
            onChange={(event) => {
              const selected = event.target.checked;
              setAssigned((current) => selected ? [...current, id] : current.filter((workspaceId) => workspaceId !== id));
            }} />{name}
        </label>)}</div> : <p className="muted">{directory.loading ? '正在載入 Workspace…' : '目前沒有可選擇的 Workspace。'}</p>}
      </fieldset>
      {supervisor ? <fieldset className="ai-fieldset ai-stack" disabled={busy || stale}>
        <legend>團隊操作與配額</legend>
        <div>{editableOperations.map((operation) => <label key={operation}>
          <input type="checkbox" checked={operations.includes(operation)} onChange={(event) => {
            const checked = event.target.checked;
            setOperations((current) => checked ? [...current, operation] : current.filter((entry) => entry !== operation));
          }} />{supervisorOperationLabels[operation]}
        </label>)}</div>
        <div className="ai-fields">
          <div className="settings-field">
            <label htmlFor={`${ids}-workers`}>Worker 管理上限</label>
            <input id={`${ids}-workers`} className="text-input" type="number" min={0} max={100} step={1} required
              value={workers} onChange={(event) => setWorkers(event.target.value)} />
          </div>
          <div className="settings-field">
            <label htmlFor={`${ids}-launches`}>Worker 啟動上限</label>
            <input id={`${ids}-launches`} className="text-input" type="number" min={0} max={Number(workers)} step={1} required
              value={launches} onChange={(event) => setLaunches(event.target.value)} aria-describedby={`${ids}-limits-hint`} />
            <p id={`${ids}-limits-hint`} className="muted">啟動上限須小於或等於管理上限。</p>
          </div>
        </div>
      </fieldset> : null}
      {directory.error ? <p className="muted">{directory.error}</p> : null}
      <div className="action-row ai-actions">
        <button type="button" data-dialog-cancel className="button secondary" disabled={saving} onClick={onClose}>返回</button>
        <button type="submit" className="button primary" disabled={busy || stale}>
          {saving ? '送出中…' : retryOnly ? '以相同請求確認結果' : supervisor ? '儲存 Workspace 配置' : '建立主管'}
        </button>
      </div>
    </form>
  </AiDialog>;
}

export function SupervisorCredentialDialog({ request, workspaceName, busy, saving, stale, error, onClose, onConfirm }: {
  request: SupervisorCredentialRequest; workspaceName: string; busy: boolean; saving: boolean; stale: boolean; error?: string;
  onClose: () => void; onConfirm: () => void;
}) {
  const label = request.workspace.tokenId ? '換發主管憑證' : '核發主管憑證';
  return <AiDialog title={label}
    text={`為 ${request.supervisor.name} 核發 ${workspaceName} 的專用 MCP 憑證。${request.workspace.tokenId ? '換發後，原憑證及登錄會失效。' : ''}`}
    busy={saving} error={stale ? '目前憑證或 Workspace 授權已變更，請關閉表單並重新確認。' : error} onClose={onClose}>
    <div className="action-row ai-actions">
      <button type="button" data-dialog-cancel className="button secondary" disabled={saving} onClick={onClose}>返回</button>
      <button type="button" className="button primary" disabled={busy || stale} onClick={onConfirm}>{saving ? '送出中…' : label}</button>
    </div>
  </AiDialog>;
}

export function SupervisorCredentialReceipt({ receipt, onClear, onClose }: {
  receipt: SupervisorReceipt; onClear: () => void; onClose: () => void;
}) {
  return <AiDialog title="主管憑證收據" text={`${receipt.supervisorName} · ${receipt.workspaceName}`} busy={false} onClose={onClose}>
    <div className="ai-stack">
      {receipt.access.url ? <p>將 <code>WHIPPET_MCP_URL</code> 設為 <code className="identifier">{receipt.access.url}</code>，以
        {' '}<code>WHIPPET_SUPERVISOR_TOKEN</code> 提供憑證，再從 Codex 執行 <code>$whippet-manager</code> 報到。</p> : null}
      <AiOneTimeToken token={receipt.access.token} onClear={onClear} reissueHint="如需新的憑證，可在名冊換發。" />
      <div className="action-row ai-actions">
        <button type="button" data-dialog-cancel className="button secondary" onClick={onClose}>完成</button>
      </div>
    </div>
  </AiDialog>;
}
