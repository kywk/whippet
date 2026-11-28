import { useCallback, useId, useState } from 'react';
import { ApiError, isProtectedCredentialTransport } from './api';
import { AiHeading, collectAiPages, engineLabels, outcomeUncertain, useAiMutation, useAiRefresh } from './AiManagerUI';
import type { AiNavigate, AiWorkspaceDirectory } from './AiManagerUI';
import { TeamAccessDialog, TeamAssignmentDialog, TeamCredentialReceipt, TeamEnrollmentDialog } from './AiTeamResourceDialogs';
import type { TeamAccessRequest, TeamEnrollment, TeamReceipt } from './AiTeamResourceDialogs';
import { AiTeamRouting, teamRunKindLabels } from './AiTeamRouting';
import type { AiSupervisorApi, AiSupervisorConnection, AiSupervisorReason } from './aiSupervisorTypes';
import type { AiTeamApi, TeamNode, TeamWorker } from './aiTeamTypes';
import { Loading, Notice, formatDate } from './components';
import { useResource } from './hooks';
import { PlusIcon, RefreshIcon } from './icons';
import { AGENT_RUNTIME_SKILL_LABELS, SUPERVISOR_REASON_LABELS } from './types';

const connectionLabels: Record<AiSupervisorConnection, string> = {
  waiting_connection: '等待報到', reconciling: '同步中', online: '已連線', offline: '離線',
};
const nodeControlLabels = { enabled: '已啟用', paused: '暫停派工', draining: '排空中', removed: '已移出' };
const nodeOperationLabels = { supervisor_probe: '主管模型驗證', launch: '啟動 Worker', stop: '停止程序' };
const workerProcessLabels = { starting: '啟動中', ready: '就緒', stopping: '停止中', failed: '啟動失敗', stopped: '已停止' };
const teamEngineLabels = { ...engineLabels, codex: 'Codex' };

type TeamDialog = TeamEnrollment | TeamAccessRequest | { action: 'assign'; worker: TeamWorker };

function canInitiallyAssign(worker: TeamWorker) {
  return worker.supervisorId === null && worker.allowedActions.includes('assign');
}

function canIssueWorker(worker: TeamWorker) {
  return worker.origin.kind === 'external' && !worker.reasons.includes('workspace_archiving') && !worker.reasons.includes('workspace_archived');
}

function workerReasonLabel(reason: AiSupervisorReason) {
  if (reason === 'not_assigned') return '尚未指派主管。';
  if (reason === 'waiting_connection') return '等待 Worker 報到。';
  if (reason === 'heartbeat_timeout') return 'Worker 心跳已逾時。';
  if (reason === 'reconciling') return 'Worker 正在同步連線狀態。';
  return SUPERVISOR_REASON_LABELS[reason];
}

export function AiTeamResources({ api, supervisors, apiBase, workspaceId, workspaces, onNavigate, onAccessChanged }: {
  api: AiTeamApi; supervisors: AiSupervisorApi; apiBase: string; workspaceId?: string; workspaces: AiWorkspaceDirectory;
  onNavigate: AiNavigate; onAccessChanged: () => void;
}) {
  const load = useCallback(async (signal: AbortSignal) => {
    try {
      const [nodes, workers, roster] = await Promise.all([
        collectAiPages((after) => api.listNodes(after, signal)),
        collectAiPages((after) => api.listWorkers(after, signal)),
        collectAiPages((after) => supervisors.list(after, signal)),
      ]);
      return { nodes, workers, roster };
    } catch (cause) {
      if (!signal.aborted && cause instanceof ApiError) {
        if (cause.status === 404) return null;
        if (cause.status === 401 || cause.status === 403) onAccessChanged();
      }
      throw cause;
    }
  }, [api, supervisors, onAccessChanged]);
  const inventory = useResource(load, true);
  const mutation = useAiMutation(onAccessChanged, inventory.retry);
  const [dialog, setDialog] = useState<TeamDialog>();
  const [receipt, setReceipt] = useState<TeamReceipt>();
  const [retryOnly, setRetryOnly] = useState(false);
  const [note, setNote] = useState('');
  const busy = inventory.loading || mutation.busy;
  const transport = isProtectedCredentialTransport(apiBase, window.location.href);
  const filterId = useId();
  useAiRefresh(inventory.retry, Boolean(inventory.data) && !busy && !dialog && !receipt);
  const workspaceNames = new Map(workspaces.data?.map(({ id, name }) => [id, name]));
  const activeWorkspaces = (workspaces.data ?? []).filter((workspace) => workspace.management.state === 'active');
  const activeWorkspace = activeWorkspaces.some((workspace) => workspace.id === workspaceId);
  const supervisorNames = new Map(inventory.data?.roster.map(({ id, name }) => [id, name]));
  const nodes = inventory.data?.nodes.filter((node) => !workspaceId || node.workspaceIds === null || node.workspaceIds.includes(workspaceId));
  const workers = inventory.data?.workers.filter((worker) => !workspaceId || worker.workspaceId === workspaceId);

  function open(next: TeamDialog) {
    setRetryOnly(false);
    mutation.setError(undefined);
    setDialog(next);
  }

  function close() {
    mutation.setError(undefined);
    setDialog(undefined);
  }

  function perform(task: (signal: AbortSignal) => Promise<string>, idempotent = false) {
    if (busy) return;
    setNote('');
    void mutation.submit(async (signal) => {
      try {
        const result = await task(signal);
        if (signal.aborted) return;
        setNote(result);
        close();
        inventory.retry();
      } catch (cause) {
        if (!signal.aborted && outcomeUncertain(cause)) {
          if (idempotent) setRetryOnly(true);
          inventory.retry();
        }
        throw cause;
      }
    });
  }

  function create(action: TeamEnrollment['action']) {
    open({ action, requestId: crypto.randomUUID(), workspaceId: activeWorkspace ? workspaceId ?? '' : '' });
  }

  const issue = dialog?.action === 'issueNode' || dialog?.action === 'issueWorker' ? dialog : undefined;
  const currentNode = issue?.action === 'issueNode' ? inventory.data?.nodes.find((node) => node.id === issue.node.id) : undefined;
  const targetWorker = dialog?.action === 'assign' || dialog?.action === 'issueWorker' ? dialog.worker : undefined;
  const currentWorker = targetWorker && inventory.data?.workers.find((worker) => worker.id === targetWorker.id);
  const staleAccess = issue?.action === 'issueNode'
    ? !currentNode || currentNode.control === 'removed' || (!retryOnly && currentNode.accessTokenId !== issue.node.accessTokenId)
    : issue?.action === 'issueWorker' && (!currentWorker || !canIssueWorker(currentWorker) || (!retryOnly && currentWorker.accessTokenId !== issue.worker.accessTokenId));

  return <>
    <AiHeading title="團隊資源" actions={<button type="button" className="button secondary" disabled={busy} onClick={inventory.retry}>
      <RefreshIcon />重新載入
    </button>} />
    <search className="settings-field ai-filter"><label htmlFor={filterId}>依 Workspace 篩選</label>
      <select id={filterId} className="text-input" value={workspaceId ?? ''}
        onChange={(event) => onNavigate({ view: 'team', workspaceId: event.target.value || undefined })}>
        <option value="">所有 Workspace</option>
        {workspaceId && !workspaceNames.has(workspaceId) ? <option value={workspaceId}>{workspaceId}</option> : null}
        {workspaces.data?.map(({ id, name }) => <option key={id} value={id}>{name}</option>)}
      </select>
    </search>
    {workspaces.error ? <Notice message={workspaces.error} retry={workspaces.retry} /> : null}
    {inventory.error ? <Notice message={inventory.error} retry={inventory.retry} /> : null}
    {inventory.loading && !inventory.data ? <Loading text="正在載入團隊資源…" /> : null}
    {inventory.data === null ? <p className="muted">目前 Server 尚未開放團隊資源管理。</p> : null}
    {!dialog && mutation.error ? <Notice message={mutation.error} /> : null}
    <p className="access-note" role="status">{note}</p>
    {inventory.data ? <>
      {!transport ? <p className="muted">專用憑證需要 HTTPS 或雙端 loopback 連線。</p> : null}
      <section className="ai-panel ai-stack">
        <header className="ai-heading"><h3>執行節點</h3>
          <button type="button" className="button primary" disabled={busy || !transport || !activeWorkspaces.length}
            onClick={() => create('createNode')}><PlusIcon />建立執行節點</button>
        </header>
        {nodes?.length ? <ul className="access-list ai-list ai-team-list" role="list">{nodes.map((node) => <li key={node.id}>
          <div className="ai-row-info">
            <h4>{node.id}</h4>
            <p>{node.workspaceIds === null ? '所有 Workspace' : node.workspaceIds.map((id) => workspaceNames.get(id) ?? id).join('、') || '尚未配置服務 Workspace'}</p>
            <p>{nodeControlLabels[node.control]} · {node.operations.map((operation) => nodeOperationLabels[operation]).join('、') || '尚未宣告團隊能力'}</p>
            <p>{node.accessTokenId ? '已核發專用憑證' : '尚未核發專用憑證'}</p>
            <CapacityDetails capacity={node.capacity} lastActivityAt={node.lastActivityAt} />
          </div>
          <div className="action-row ai-actions">
            <ConnectionStatus connection={node.connection} />
            {node.control !== 'removed' ? <CredentialButton tokenId={node.accessTokenId} name={node.id} disabled={busy || !transport}
              onClick={() => open({ action: 'issueNode', node, requestId: crypto.randomUUID() })} /> : null}
          </div>
        </li>)}</ul> : <p className="muted">目前沒有符合條件的節點。</p>}
      </section>
      <section className="ai-panel ai-stack">
        <header className="ai-heading"><h3>Worker 名冊</h3>
          <button type="button" className="button primary" disabled={busy || !transport || !activeWorkspaces.length}
            onClick={() => create('createWorker')}><PlusIcon />登錄外部 Worker</button>
        </header>
        {workers?.length ? <ul className="access-list ai-list ai-team-list" role="list">{workers.map((worker) => {
          const origin = worker.origin;
          const reasons = [...new Set([...worker.reasons, ...(worker.process?.reason ? [worker.process.reason] : [])])];
          return <li key={worker.id}>
            <div className="ai-row-info">
              <h4>{worker.name}</h4>
              <p className="identifier">{worker.id}</p>
              <p>{workspaceNames.get(worker.workspaceId) ?? worker.workspaceId} · {worker.supervisorId ? `直屬主管 ${supervisorNames.get(worker.supervisorId) ?? worker.supervisorId}` : '待指派'}</p>
              {origin.kind === 'managed' ? <>
                <p>受管 Worker · 節點 {origin.nodeId} · 建立者 {supervisorNames.get(origin.createdBySupervisorId) ?? origin.createdBySupervisorId}</p>
                <p className="identifier">啟動識別 {origin.launchId}</p>
              </> : <p>外部 Worker · {worker.accessTokenId ? '已核發專用憑證' : '尚未核發專用憑證'}</p>}
              {worker.process ? <p>{workerProcessLabels[worker.process.state]}{worker.process.reclaimed ? ' · 已回收' : ''}</p> : null}
              <p>{worker.accepting ? '接單已開啟' : '接單已暫停'}</p>
              {worker.capabilities ? <p>{[teamEngineLabels[worker.capabilities.engine],
                ...worker.capabilities.runKinds.map((kind) => teamRunKindLabels[kind]),
                ...worker.capabilities.skillIds.map((skill) => AGENT_RUNTIME_SKILL_LABELS[skill])].join(' · ')}</p> : null}
              {reasons.map((reason) => <p key={reason}>{workerReasonLabel(reason)}</p>)}
              <CapacityDetails capacity={worker.capacity} lastActivityAt={worker.lastActivityAt} />
            </div>
            <div className="action-row ai-actions">
              <ConnectionStatus connection={worker.connection} />
              {canInitiallyAssign(worker) ? <button type="button" className="button secondary" disabled={busy} aria-label={`指派 Worker（${worker.name}）`}
                onClick={() => open({ action: 'assign', worker })}>指派 Worker</button> : null}
              {canIssueWorker(worker) ? <CredentialButton tokenId={worker.accessTokenId} name={worker.name} disabled={busy || !transport}
                onClick={() => open({ action: 'issueWorker', worker, requestId: crypto.randomUUID() })} /> : null}
            </div>
          </li>;
        })}</ul> : <p className="muted">目前沒有符合條件的 Worker。</p>}
      </section>
      {workspaceId ? <AiTeamRouting key={workspaceId} api={api} workspaceId={workspaceId} active={activeWorkspace}
        onAccessChanged={onAccessChanged} /> : <p className="muted">選擇 Workspace 後可調整團隊路由。</p>}
    </> : null}
    {dialog?.action === 'createNode' || dialog?.action === 'createWorker' ? <TeamEnrollmentDialog
      enrollment={dialog} workspaces={activeWorkspaces} busy={busy} saving={mutation.busy} retryOnly={retryOnly}
      error={mutation.error} onError={mutation.setError} onClose={close}
      onCreateNode={(input) => perform(async (signal) => {
        const { node, access } = await api.createNode(input, signal);
        if (!signal.aborted) setReceipt({ kind: 'node', title: node.id, id: node.id, token: access?.token, url: access?.url });
        return `已建立節點 ${node.id}。`;
      }, true)}
      onCreateWorker={(input) => perform(async (signal) => {
        const { worker, access } = await api.createWorker(input, signal);
        if (!signal.aborted) setReceipt({ kind: 'worker', title: worker.name, id: worker.id, token: access?.token, url: access?.url });
        return `已登錄外部 Worker ${worker.name}。`;
      }, true)} /> : null}
    {issue ? <TeamAccessDialog request={issue} busy={busy} saving={mutation.busy} stale={Boolean(staleAccess)}
      error={mutation.error} onClose={close} onConfirm={() => perform(async (signal) => {
        const node = issue.action === 'issueNode';
        const target = node ? issue.node : issue.worker;
        const kind = node ? 'node' : 'worker';
        const title = node ? issue.node.id : issue.worker.name;
        const access = await api.issueAccess(kind, target.id, { requestId: issue.requestId, expectedTokenId: target.accessTokenId }, signal);
        if (!signal.aborted) setReceipt({ kind, title, id: target.id, token: access.token, url: access.url });
        return `已取得 ${title} 的憑證收據。`;
      }, true)} /> : null}
    {dialog?.action === 'assign' ? <TeamAssignmentDialog worker={dialog.worker} supervisors={inventory.data?.roster ?? []}
      busy={busy} saving={mutation.busy} error={mutation.error} onClose={close}
      stale={!currentWorker || !canInitiallyAssign(currentWorker) || currentWorker.assignmentVersion !== dialog.worker.assignmentVersion}
      onAssign={(supervisorId) => perform(async (signal) => {
        const worker = await api.assignWorker(dialog.worker, supervisorId, signal);
        return `已指派 ${worker.name} 給 ${supervisorNames.get(supervisorId) ?? supervisorId}。`;
      })} /> : null}
    {receipt ? <TeamCredentialReceipt receipt={receipt} onClose={() => setReceipt(undefined)}
      onClear={() => setReceipt((current) => current && { ...current, token: undefined })} /> : null}
  </>;
}

function ConnectionStatus({ connection }: { connection: AiSupervisorConnection }) {
  return <span className={`chip ${connection === 'online' ? 'ok' : 'neutral'}`}>{connectionLabels[connection]}</span>;
}

function CapacityDetails({ capacity, lastActivityAt }: { capacity: TeamNode['capacity']; lastActivityAt: string | null }) {
  return <dl className="ai-meta">
    <div><dt>容量／占用</dt><dd>{capacity.total ?? '未知'}／{capacity.occupied}</dd></div>
    <div><dt>可用名額</dt><dd>{capacity.available === 0 ? '無可用名額（0）' : capacity.available ?? '未知'}</dd></div>
    <div><dt>最近活動</dt><dd>{lastActivityAt ? formatDate(lastActivityAt) : '尚無紀錄'}</dd></div>
  </dl>;
}

function CredentialButton({ tokenId, name, disabled, onClick }: { tokenId: string | null; name: string; disabled: boolean; onClick: () => void }) {
  const label = tokenId ? '換發專用憑證' : '核發專用憑證';
  return <button type="button" className="button secondary" disabled={disabled} aria-label={`${label}（${name}）`} onClick={onClick}>{label}</button>;
}
