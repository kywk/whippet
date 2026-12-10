import { useCallback, useId, useRef, useState } from 'react';
import { AI_AGENT_MODEL_PATTERN, ApiError, isProtectedCredentialTransport } from './api';
import { AiDialog, AiHeading, AiKeyInput, collectAiPages, engineLabels, outcomeUncertain, providerLabels, useAiMutation, useAiRefresh, validAiKey } from './TeamManagementUI';
import type { AiWorkspaceDirectory } from './TeamManagementUI';
import { SupervisorCredentialDialog, SupervisorCredentialReceipt, SupervisorEnrollmentDialog, supervisorOperationLabels } from './AiSupervisorEnrollment';
import type { SupervisorCredentialRequest, SupervisorEnrollment, SupervisorReceipt } from './AiSupervisorEnrollment';
import { canIssueSupervisorAccess, canProbeSupervisor } from './aiSupervisorTypes';
import type { AiSupervisor, AiSupervisorApi, AiSupervisorChange, AiSupervisorModelSettings, AiSupervisorWorkspace } from './aiSupervisorTypes';
import { formatDate, Loading, Notice } from './components';
import { useResource } from './hooks';
import { PlusIcon, RefreshIcon } from './icons';
import { SUPERVISOR_ENGINES, SUPERVISOR_REASON_LABELS } from './types';

const connectionLabels = { waiting_connection: '等待報到', reconciling: '同步中', online: '已連線', offline: '離線' };
const readinessLabels = { needs_configuration: '待配置', needs_probe: '待驗證', verifying: '驗證中', ready: '就緒', failed: '驗證失敗' };
const modeLabels = { managed: '平台代管', self_managed: '主管自帶' };
const supervisorEngineLabels = { ...engineLabels, codex: 'Codex' };
const fieldLabels = { engine: '引擎', provider: '模型供應商', model: '模型', profileId: '部署設定 ID', probeNodeId: '探測節點 ID', apiKey: '模型金鑰' };
const editLabels = { configure: '設定模型', setKey: '更新模型金鑰', revokeKey: '撤銷模型金鑰' };

type Edit = { supervisor: AiSupervisor; action: keyof typeof editLabels };
type SupervisorDialog = Edit | SupervisorEnrollment | SupervisorCredentialRequest;
type ProbeRequest = { fingerprint: string; requestId: string };

export function AiSupervisors({ api, apiBase, workspaces, onAccessChanged }: {
  api: AiSupervisorApi; apiBase: string; workspaces: AiWorkspaceDirectory; onAccessChanged: () => void;
}) {
  const load = useCallback(async (signal: AbortSignal) => {
    try { return await collectAiPages((after) => api.list(after, signal)); }
    catch (cause) {
      if (cause instanceof ApiError) {
        if (cause.status === 404 && !signal.aborted) return null;
        if (!signal.aborted && (cause.status === 401 || cause.status === 403)) onAccessChanged();
      }
      throw cause;
    }
  }, [api, onAccessChanged]);
  const roster = useResource(load, true);
  const mutation = useAiMutation(onAccessChanged, roster.retry);
  const [workspaceId, setWorkspaceId] = useState('');
  const [dialog, setDialog] = useState<SupervisorDialog>();
  const [receipt, setReceipt] = useState<SupervisorReceipt>();
  const [createUncertain, setCreateUncertain] = useState(false);
  const [note, setNote] = useState('');
  const probeRequests = useRef(new Map<string, ProbeRequest>());
  const filterId = useId();
  const busy = roster.loading || mutation.busy;
  const protectedTransport = isProtectedCredentialTransport(apiBase, window.location.href);
  useAiRefresh(roster.retry, Boolean(roster.data) && !busy && !dialog && !receipt, 5000);

  const workspaceNames = new Map(workspaces.data?.map(({ id, name }) => [id, name]));
  const workspaceIds = [...new Set(roster.data?.flatMap((supervisor) => supervisor.workspaceIds))];
  const visible = roster.data?.filter((supervisor) => !workspaceId || supervisor.workspaceIds.includes(workspaceId));
  const target = dialog && 'supervisor' in dialog ? dialog.supervisor : undefined;
  const current = target && roster.data?.find(({ id }) => id === target.id);
  const accessWorkspace = dialog?.action === 'access' ? dialog.workspace : undefined;
  const currentWorkspace = accessWorkspace && current?.workspaces.find((workspace) => workspace.workspaceId === accessWorkspace.workspaceId);

  function openDialog(next: SupervisorDialog) {
    mutation.setError(undefined);
    setCreateUncertain(false);
    setDialog(next);
  }

  function closeDialog() {
    mutation.setError(undefined);
    setDialog(undefined);
  }

  function perform(task: (signal: AbortSignal) => Promise<string>, onUncertain?: () => void) {
    if (busy) return;
    setNote('');
    void mutation.submit(async (signal) => {
      try {
        const result = await task(signal);
        if (signal.aborted) return;
        setNote(result);
        setDialog(undefined);
        roster.retry();
      } catch (cause) {
        if (!signal.aborted && outcomeUncertain(cause)) {
          onUncertain?.();
          roster.retry();
        }
        throw cause;
      }
    });
  }

  function submit(supervisor: AiSupervisor, change: AiSupervisorChange, reconcile?: ProbeRequest & { key: string }) {
    if ((change.action === 'setKey' || change.action === 'revokeKey') && !protectedTransport) return;
    perform(async (signal) => {
      if (reconcile) probeRequests.current.delete(reconcile.key);
      await api.change(supervisor, change, signal);
      const result = change.action === 'retry' ? '已更新模型驗證狀態，請查看該 Workspace 的結果。'
        : change.action === 'revokeKey' ? '模型金鑰已撤銷。' : '已儲存，請依 Workspace 的狀態完成模型驗證。';
      return `${supervisor.name}：${result}`;
    }, reconcile ? () => probeRequests.current.set(reconcile.key, reconcile) : undefined);
  }

  function probe(supervisor: AiSupervisor, workspace: AiSupervisorWorkspace) {
    if (busy || !canProbeSupervisor(supervisor, workspace)) return;
    const key = JSON.stringify([supervisor.id, workspace.workspaceId]);
    const fingerprint = JSON.stringify([workspace.registrationId, supervisor.model.configVersion, workspace.probeId]);
    const previous = probeRequests.current.get(key);
    const requestId = previous?.fingerprint === fingerprint ? previous.requestId : crypto.randomUUID();
    submit(supervisor, { action: 'retry', workspaceId: workspace.workspaceId, requestId }, { key, fingerprint, requestId });
  }

  return <>
    <AiHeading title="AI 主管名冊" actions={<>
      <button type="button" className="button secondary" disabled={busy} onClick={roster.retry}><RefreshIcon />重新載入</button>
      {roster.data ? <button type="button" className="button primary" disabled={busy}
        onClick={() => openDialog({ action: 'create', requestId: crypto.randomUUID() })}><PlusIcon />建立 AI 主管</button> : null}
    </>} />
    {workspaceIds.length ? <search className="settings-field ai-filter">
      <label htmlFor={filterId}>依 Workspace 篩選</label>
      <select id={filterId} className="text-input" value={workspaceId} onChange={(event) => setWorkspaceId(event.target.value)}>
        <option value="">所有 Workspace</option>
        {workspaceId && !workspaceIds.includes(workspaceId) ? <option value={workspaceId}>{workspaceNames.get(workspaceId) ?? workspaceId}</option> : null}
        {workspaceIds.map((id) => <option key={id} value={id}>{workspaceNames.get(id) ?? id}</option>)}
      </select>
    </search> : null}
    {roster.error ? <Notice message={roster.error} retry={roster.retry} /> : null}
    {roster.loading && !visible ? <Loading text="正在載入 AI 主管…" /> : null}
    {roster.data === null ? <p className="muted">目前 Server 尚未開放 AI 主管管理。</p> : null}
    {!dialog && mutation.error ? <Notice message={mutation.error} /> : null}
    <p className="access-note" role="status">{note}</p>
    {visible?.length ? <ul className="ai-supervisor-list" role="list">{visible.map((supervisor) => <SupervisorCard key={supervisor.id}
      supervisor={supervisor} workspaceId={workspaceId} workspaceNames={workspaceNames} busy={busy} protectedTransport={protectedTransport}
      onEdit={(action) => openDialog({ supervisor, action })}
      onAccess={(workspace) => openDialog({ action: 'access', supervisor, workspace, requestId: crypto.randomUUID() })}
      onProbe={(workspace) => probe(supervisor, workspace)} />)}</ul>
      : visible ? <p className="muted">目前沒有符合條件的 AI 主管。</p> : null}
    {dialog?.action === 'create' || dialog?.action === 'workspaces' ? <SupervisorEnrollmentDialog
      enrollment={dialog} directory={workspaces} busy={busy} saving={mutation.busy} retryOnly={createUncertain}
      stale={dialog.action === 'workspaces' && current?.revision !== dialog.supervisor.revision}
      error={mutation.error} onClose={closeDialog} onError={mutation.setError}
      onCreate={(input) => perform(async (signal) => {
        const created = await api.create(input, signal);
        if (!signal.aborted) setWorkspaceId('');
        return `已建立 ${created.name}。`;
      }, () => setCreateUncertain(true))}
      onSavePolicy={(supervisor, settings) => perform(async (signal) => {
        await api.setPolicy(supervisor, settings, signal);
        return `已更新 ${supervisor.name} 的 Workspace 配置與配額。`;
      })} />
      : dialog?.action === 'access' ? <SupervisorCredentialDialog request={dialog}
        workspaceName={workspaceNames.get(dialog.workspace.workspaceId) ?? dialog.workspace.workspaceId}
        busy={busy} saving={mutation.busy} error={mutation.error} onClose={closeDialog}
        stale={!current || !currentWorkspace || currentWorkspace.tokenId !== dialog.workspace.tokenId || !canIssueSupervisorAccess(current, currentWorkspace)}
        onConfirm={() => {
          if (!protectedTransport) return;
          const { supervisor, workspace, requestId } = dialog;
          perform(async (signal) => {
            const access = await api.issueAccess(supervisor.id, workspace.workspaceId, { requestId, expectedTokenId: workspace.tokenId }, signal);
            if (!signal.aborted) {
              const workspaceName = workspaceNames.get(workspace.workspaceId) ?? workspace.workspaceId;
              setReceipt({ supervisorName: supervisor.name, workspaceName, access });
            }
            return `已取得 ${supervisor.name} 的憑證收據。`;
          });
        }} />
        : dialog ? <SupervisorModelDialog edit={dialog} busy={busy} saving={mutation.busy} protectedTransport={protectedTransport}
          stale={current?.model.configVersion !== dialog.supervisor.model.configVersion}
          error={mutation.error} onClose={closeDialog} onError={mutation.setError} onSubmit={(change) => submit(dialog.supervisor, change)} /> : null}
    {receipt ? <SupervisorCredentialReceipt receipt={receipt} onClose={() => setReceipt(undefined)}
      onClear={() => setReceipt((current) => current && { ...current, access: { url: current.access.url } })} /> : null}
  </>;
}

function SupervisorCard({ supervisor, workspaceId, workspaceNames, busy, protectedTransport, onEdit, onAccess, onProbe }: {
  supervisor: AiSupervisor; workspaceId: string; workspaceNames: Map<string, string>; busy: boolean; protectedTransport: boolean;
  onEdit: (action: Edit['action'] | 'workspaces') => void;
  onAccess: (workspace: AiSupervisorWorkspace) => void; onProbe: (workspace: AiSupervisorWorkspace) => void;
}) {
  const { id, name, enabled, model } = supervisor;
  const key = model.key;
  const keyActionLabel = key?.configured ? '輪替模型金鑰' : '設定模型金鑰';
  const workspaces = supervisor.workspaces.filter((workspace) => !workspaceId || workspace.workspaceId === workspaceId);
  return <li className="ai-panel ai-stack">
    <header className="ai-heading"><h3>{name}</h3><span className={`chip ${enabled ? 'ok' : 'neutral'}`}>{enabled ? '已啟用' : '已停用'}</span></header>
    <dl className="ai-meta">
      <div><dt>主管 ID</dt><dd className="identifier">{id}</dd></div>
      <div><dt>管理／啟動上限</dt><dd>{supervisor.limits.workers}／{supervisor.limits.launches}</dd></div>
      <div><dt>後台操作授權</dt><dd>{supervisor.operations.map((operation) => supervisorOperationLabels[operation]).join('、') || '尚未授權'}</dd></div>
      <div><dt>模型來源與引擎</dt><dd>{modeLabels[model.mode]} · {model.engine ? supervisorEngineLabels[model.engine] : '待配置'}</dd></div>
      <div><dt>模型供應商</dt><dd>{model.provider ? providerLabels[model.provider] : '待配置'}</dd></div>
      <div><dt>模型</dt><dd>{model.model ?? '待配置'}</dd></div>
      <div><dt>模型金鑰</dt><dd>{key ? key.configured ? '已配置' : key.version ? '已撤銷' : '尚未配置' : '由主管端管理'}</dd></div>
      {model.mode === 'managed' ? <>
        <div><dt>部署設定 ID</dt><dd>{model.profileId ?? '待配置'}</dd></div>
        <div><dt>探測節點 ID</dt><dd>{model.probeNodeId ?? '自動選擇'}</dd></div>
      </> : null}
    </dl>
    {model.missingFields.length ? <p>尚缺 {model.missingFields.map((field) => fieldLabels[field]).join('、')}。</p> : null}
    {key && !protectedTransport ? <p className="muted">金鑰管理需要 HTTPS 或雙端 loopback 連線。</p> : null}
    <div className="action-row ai-actions">
      <button type="button" className="button secondary" disabled={busy} aria-label={`配置 Workspace（${name}）`}
        onClick={() => onEdit('workspaces')}>配置 Workspace</button>
      <button type="button" className="button secondary" disabled={busy} aria-label={`設定模型（${name}）`}
        onClick={() => onEdit('configure')}>設定模型</button>
      {key ? <button type="button" className="button secondary" disabled={busy || !protectedTransport} aria-label={`${keyActionLabel}（${name}）`}
        onClick={() => onEdit('setKey')}>{keyActionLabel}</button> : null}
      {key?.configured ? <button type="button" className="button danger-outline" disabled={busy || !protectedTransport} aria-label={`撤銷模型金鑰（${name}）`}
        onClick={() => onEdit('revokeKey')}>撤銷模型金鑰</button> : null}
    </div>
    {workspaces.length ? <ul className="ai-supervisor-workspaces" role="list" aria-label={`${name} 的服務 Workspace`}>{workspaces.map((workspace) => {
      const workspaceName = workspaceNames.get(workspace.workspaceId) ?? workspace.workspaceId;
      const retryLabel = workspace.readiness === 'needs_probe' ? '驗證模型' : '重新驗證模型';
      const accessLabel = workspace.tokenId ? '換發主管憑證' : '核發主管憑證';
      const canIssue = canIssueSupervisorAccess(supervisor, workspace);
      return <li key={workspace.workspaceId}>
        <header className="ai-heading">
          <h4>{workspaceName}</h4>
          <div className="action-row ai-actions">
            <span className={`chip ${workspace.connection === 'online' ? 'ok' : 'neutral'}`}>{connectionLabels[workspace.connection]}</span>
            <span className={`chip ${workspace.readiness === 'ready' ? 'ok' : 'warm'}`}>{readinessLabels[workspace.readiness]}</span>
          </div>
        </header>
        <dl className="ai-meta">
          <div><dt>最近活動</dt><dd>{workspace.lastActivityAt ? formatDate(workspace.lastActivityAt) : '尚無紀錄'}</dd></div>
          <div><dt>最近驗證</dt><dd>{workspace.verifiedAt ? formatDate(workspace.verifiedAt) : '尚未驗證'}</dd></div>
          <div><dt>主管憑證</dt><dd>{workspace.tokenId ? '已核發' : '尚未核發'}</dd></div>
          <div><dt>已指派／尚未回收的自啟 Worker</dt><dd>{workspace.capacity.assignedWorkers}／{workspace.capacity.retainedLaunches}</dd></div>
          <div><dt>執行中任務</dt><dd>{workspace.capacity.running}</dd></div>
          <div><dt>可啟動 Worker</dt><dd>{workspace.capacity.launchable ?? '未知'}</dd></div>
          <div><dt>可派工任務</dt><dd>{workspace.capacity.dispatchable ?? '未知'}</dd></div>
          <div><dt>目前可用操作</dt><dd>{workspace.allowedOperations.map((operation) => supervisorOperationLabels[operation]).join('、') || '無'}</dd></div>
          {workspace.capabilities ? <>
            <div><dt>報到引擎</dt><dd>{workspace.capabilities.engines.map((engine) => supervisorEngineLabels[engine]).join('、') || '尚未宣告'}</dd></div>
            <div><dt>報到管理／啟動上限</dt><dd>{workspace.capabilities.maxWorkers}／{workspace.capabilities.maxLaunches}</dd></div>
          </> : null}
        </dl>
        {workspace.reasons.map((reason) => <p key={reason}>{SUPERVISOR_REASON_LABELS[reason]}</p>)}
        {model.mode === 'self_managed' && workspace.readiness === 'verifying' ? <p>等待主管端透過 MCP 完成驗證。</p> : null}
        {canIssue && !protectedTransport ? <p className="muted">核發憑證需要 HTTPS 或雙端 loopback 連線。</p> : null}
        <div className="action-row ai-actions">
          {canIssue ? <button type="button" className="button secondary" disabled={busy || !protectedTransport}
            aria-label={`${accessLabel}（${name}，${workspaceName}）`} onClick={() => onAccess(workspace)}>{accessLabel}</button> : null}
          {canProbeSupervisor(supervisor, workspace) ? <button type="button" className="button secondary" disabled={busy}
            aria-label={`${retryLabel}（${name}，${workspaceName}）`} onClick={() => onProbe(workspace)}>{retryLabel}</button> : null}
        </div>
      </li>;
    })}</ul> : <p className="muted">尚未指派 Workspace。</p>}
  </li>;
}

function SupervisorModelDialog({ edit, busy, saving, stale, protectedTransport, error, onClose, onError, onSubmit }: {
  edit: Edit; busy: boolean; saving: boolean; stale: boolean; protectedTransport: boolean; error?: string;
  onClose: () => void; onError: (error: string) => void; onSubmit: (change: AiSupervisorChange) => void;
}) {
  const { action, supervisor } = edit;
  const keyInput = useRef<HTMLInputElement>(null);
  const [mode, setMode] = useState(supervisor.model.mode);
  const ids = useId();
  const locked = busy || stale || (action !== 'configure' && !protectedTransport);
  return <AiDialog title={editLabels[action]}
    text={action === 'revokeKey' ? `撤銷後，${supervisor.name} 的代管模型需要重新配置及驗證。`
      : `設定會套用至 ${supervisor.name}，變更後需要重新驗證。`}
    busy={saving} error={stale ? '主管的設定已變更，請關閉表單並重新開啟。' : error} onClose={onClose}>
    <form method="post" className="ai-dialog-form" onSubmit={(event) => {
      event.preventDefault();
      if (locked) return;
      if (action === 'configure') {
        const data = new FormData(event.currentTarget);
        const value = (field: string) => String(data.get(field) ?? '').trim() || null;
        const settings: AiSupervisorModelSettings = {
          mode, engine: value('engine') as AiSupervisorModelSettings['engine'], provider: value('provider') as AiSupervisorModelSettings['provider'],
          model: value('model'), profileId: value('profileId'), probeNodeId: value('probeNodeId'),
        };
        if (settings.model && !AI_AGENT_MODEL_PATTERN.test(settings.model)) {
          onError('請輸入有效的模型識別，最多 128 字元。');
          event.currentTarget.querySelector<HTMLInputElement>('input[name="model"]')?.focus();
          return;
        }
        onSubmit({ action, settings });
      } else if (action === 'setKey') {
        const input = keyInput.current;
        if (!input || !validAiKey(input.value)) {
          onError('請輸入 1 至 4096 個可列印且不含空白的 ASCII 字元。');
          input?.focus();
          return;
        }
        const apiKey = input.value;
        input.value = '';
        onSubmit({ action, apiKey });
      } else {
        onSubmit({ action });
      }
    }}>
      {action === 'configure' ? <>
        <div className="ai-fields">
          <div className="settings-field"><label htmlFor={`${ids}-mode`}>模型來源</label>
            <select id={`${ids}-mode`} className="text-input" value={mode} disabled={locked}
              onChange={(event) => setMode(event.target.value === 'managed' ? 'managed' : 'self_managed')}>
              <option value="managed">{modeLabels.managed}</option><option value="self_managed">{modeLabels.self_managed}</option>
            </select>
          </div>
          <div className="settings-field"><label htmlFor={`${ids}-engine`}>{fieldLabels.engine}</label>
            <select key={mode} id={`${ids}-engine`} name="engine" className="text-input" disabled={locked}
              defaultValue={mode === 'managed' && supervisor.model.engine === 'codex' ? '' : supervisor.model.engine ?? ''}>
              <option value="">待配置</option>
              {SUPERVISOR_ENGINES.filter((engine) => mode === 'self_managed' || engine !== 'codex')
                .map((engine) => <option key={engine} value={engine}>{supervisorEngineLabels[engine]}</option>)}
            </select>
          </div>
          <div className="settings-field"><label htmlFor={`${ids}-provider`}>{fieldLabels.provider}</label>
            <select id={`${ids}-provider`} name="provider" className="text-input" defaultValue={supervisor.model.provider ?? ''} disabled={locked}>
              <option value="">待配置</option>
              {Object.entries(providerLabels).map(([provider, label]) => <option key={provider} value={provider}>{label}</option>)}
            </select>
          </div>
          <div className="settings-field"><label htmlFor={`${ids}-model`}>{fieldLabels.model}</label>
            <input id={`${ids}-model`} name="model" className="text-input" defaultValue={supervisor.model.model ?? ''}
              autoCapitalize="none" spellCheck={false} maxLength={128} disabled={locked} />
          </div>
          {mode === 'managed' ? (['profileId', 'probeNodeId'] as const).map((field) => <div className="settings-field" key={field}>
            <label htmlFor={`${ids}-${field}`}>{fieldLabels[field]}{field === 'probeNodeId' ? '（選填）' : ''}</label>
            <input id={`${ids}-${field}`} name={field} className="text-input" defaultValue={supervisor.model[field] ?? ''}
              autoCapitalize="none" spellCheck={false} disabled={locked} />
          </div>) : null}
        </div>
        {mode === 'self_managed' && supervisor.model.key?.configured ? <p>切換為主管自帶模型會撤銷這位主管的代管金鑰。</p> : null}
      </> : action === 'setKey' ? <AiKeyInput inputRef={keyInput} disabled={locked} /> : null}
      <div className="action-row ai-actions">
        <button type="button" data-dialog-cancel className="button secondary" disabled={saving} onClick={onClose}>返回</button>
        <button type="submit" className={`button ${action === 'revokeKey' ? 'danger-button' : 'primary'}`} disabled={locked}>
          {saving ? '送出中…' : action === 'revokeKey' ? '確認撤銷' : '儲存'}
        </button>
      </div>
    </form>
  </AiDialog>;
}
