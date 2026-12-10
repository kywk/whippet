import { useCallback, useId, useReducer, useState } from 'react';
import { ApiError, isProtectedCredentialTransport } from './api';
import type { AiPage } from './aiTeamTypes';
import { AiHeading, AiLink, engineLabels, outcomeUncertain, useAiMutation, useAiRefresh } from './TeamManagementUI';
import type { AiNavigate, AiWorkspaceDirectory } from './TeamManagementUI';
import { canCancelAttempt, canSetAccepting, canStopWorker, TeamAccessDialog, TeamAssignmentDialog, TeamCredentialReceipt, TeamEnrollmentDialog, TeamWorkerActionDialog } from './AiTeamResourceDialogs';
import type { TeamAccessRequest, TeamEnrollment, TeamReceipt, TeamWorkerAction } from './AiTeamResourceDialogs';
import { AiTeamRouting, teamRunKindLabels } from './AiTeamRouting';
import type { AiSupervisorApi, AiSupervisorConnection, AiSupervisorReason } from './aiSupervisorTypes';
import type { AiTeamApi, TeamNode, TeamWorker } from './aiTeamTypes';
import { Loading, Notice, RunStatusBadge, formatDate } from './components';
import { useResource } from './hooks';
import { PlusIcon, RefreshIcon } from './icons';
import { TeamRunFacts } from './TeamRunFacts';
import { holdsTeamAttempt, useTeamRuns } from './teamRuns';
import type { TeamRunApi } from './teamRuns';
import { AGENT_RUNTIME_SKILL_LABELS, STATUS_LABELS, SUPERVISOR_REASON_LABELS } from './types';
import type { Run } from './types';

const connectionLabels: Record<AiSupervisorConnection, string> = {
  waiting_connection: '等待報到', reconciling: '同步中', online: '已連線', offline: '離線',
};
const nodeControlLabels = { enabled: '已啟用', paused: '暫停派工', draining: '排空中', removed: '已移出' };
const nodeOperationLabels = { supervisor_probe: '主管模型驗證', launch: '啟動 Worker', stop: '停止程序' };
const workerProcessLabels = { starting: '啟動中', ready: '就緒', stopping: '停止中', failed: '啟動失敗', stopped: '已停止' };
const teamEngineLabels = { ...engineLabels, codex: 'Codex' };

type TeamDialog = TeamEnrollment | TeamAccessRequest | { action: 'assign'; worker: TeamWorker } | TeamWorkerAction;

function canAssign(worker: TeamWorker) {
  return worker.allowedActions.includes('assign');
}

function canConfirmWorkerAction(request: TeamWorkerAction, worker: TeamWorker, run?: Run) {
  if (request.action === 'accepting') return worker.accepting !== request.accepting && canSetAccepting(worker);
  if (request.action === 'stop') return canStopWorker(worker);
  return !!run && run.team?.attempt?.attemptId === request.attemptId && canCancelAttempt(worker, run);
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

type TeamResourcesProps = {
  api: AiTeamApi; supervisors: AiSupervisorApi; runApi: TeamRunApi; apiBase: string; workspaceId?: string; workspaces: AiWorkspaceDirectory;
  onNavigate: AiNavigate; onAccessChanged: () => void;
};

async function loadTeamPage<T>(list: (after: string | null, signal: AbortSignal, workspaceId?: string) => Promise<AiPage<T>>,
  after: string | null, signal: AbortSignal, workspaceId: string | undefined, onAccessChanged: () => void) {
  try { return await list(after, signal, workspaceId); }
  catch (cause) {
    if (!signal.aborted && cause instanceof ApiError) {
      if (cause.status === 404) return null;
      if (cause.status === 401 || cause.status === 403) onAccessChanged();
    }
    throw cause;
  }
}

function useTeamInventoryPage<T>(list: (after: string | null, signal: AbortSignal, workspaceId?: string) => Promise<AiPage<T>>,
  workspaceId: string | undefined, onAccessChanged: () => void) {
  const [cursors, setCursors] = useState<Array<string | null>>([null]);
  const after = cursors.at(-1) ?? null;
  const load = useCallback(async (signal: AbortSignal) => ({
    after, page: await loadTeamPage(list, after, signal, workspaceId, onAccessChanged),
  }), [list, after, workspaceId, onAccessChanged]);
  const { data, ...resource } = useResource(load, true);
  const page = data?.after === after ? data.page : undefined;
  const nextAfter = page?.nextAfter;
  return {
    ...resource, page, loading: resource.loading || (page === undefined && !resource.error),
    pageNumber: cursors.length,
    previous: cursors.length > 1 ? () => setCursors(cursors.slice(0, -1)) : undefined,
    next: nextAfter && !cursors.includes(nextAfter) ? () => setCursors([...cursors, nextAfter]) : undefined,
  };
}

export function AiTeamResources(props: TeamResourcesProps) {
  // Together with the cursors, discard dialogs and abort the old scope's requests.
  return <ScopedTeamResources key={props.workspaceId ?? ''} {...props} />;
}

function ScopedTeamResources({ api, supervisors, runApi, apiBase, workspaceId, workspaces, onNavigate, onAccessChanged }: TeamResourcesProps) {
  const nodeList = useTeamInventoryPage(api.listNodes, workspaceId, onAccessChanged);
  const workerList = useTeamInventoryPage(api.listWorkers, workspaceId, onAccessChanged);
  const loadSupervisorNames = useCallback((signal: AbortSignal) =>
    loadTeamPage(supervisors.list, null, signal, workspaceId, onAccessChanged), [supervisors, workspaceId, onAccessChanged]);
  const supervisorDirectory = useResource(loadSupervisorNames, true);
  const teamRuns = useTeamRuns(runApi, onAccessChanged, workspaceId);
  const { retry: refreshNodes } = nodeList;
  const { retry: refreshWorkers } = workerList;
  const { retry: refreshRuns } = teamRuns;
  const refresh = useCallback(() => { refreshNodes(); refreshWorkers(); refreshRuns(); }, [refreshNodes, refreshWorkers, refreshRuns]);
  const [dialog, setDialog] = useState<TeamDialog>();
  const [assignmentReload, reloadAssignment] = useReducer((value: number) => value + 1, 0);
  const [assignedSupervisorNames, setAssignedSupervisorNames] = useState(() => new Map<string, string>());
  const mutation = useAiMutation(onAccessChanged, () => {
    refresh();
    if (dialog?.action === 'assign') reloadAssignment();
  });
  const [receipt, setReceipt] = useState<TeamReceipt>();
  const [retryOnly, setRetryOnly] = useState(false);
  const [conflict, setConflict] = useState(false);
  const [note, setNote] = useState('');
  const supported = nodeList.page !== null && workerList.page !== null;
  const busy = nodeList.loading || workerList.loading || mutation.busy;
  const transport = isProtectedCredentialTransport(apiBase, window.location.href);
  const filterId = useId();
  useAiRefresh(refresh, supported && !busy && !teamRuns.loading && !dialog && !receipt);
  const workspaceNames = new Map(workspaces.data?.map(({ id, name }) => [id, name]));
  const activeWorkspaces = (workspaces.data ?? []).filter((workspace) => workspace.management.state === 'active');
  const activeWorkspace = activeWorkspaces.some((workspace) => workspace.id === workspaceId);
  const supervisorNames = new Map(assignedSupervisorNames);
  for (const supervisor of supervisorDirectory.data?.items ?? []) {
    if (!workspaceId || supervisor.workspaceIds.includes(workspaceId)) supervisorNames.set(supervisor.id, supervisor.name);
  }
  const nodes = nodeList.page?.items.filter((node) => !workspaceId || node.workspaceIds === null || node.workspaceIds.includes(workspaceId));
  const workers = workerList.page?.items.filter((worker) => !workspaceId || worker.workspaceId === workspaceId);
  const runsByWorker = new Map<string, Run[]>();
  for (const run of teamRuns.runs) {
    const workerId = run.team?.attempt?.workerId;
    if (!workerId) continue;
    const runs = runsByWorker.get(workerId);
    if (runs) runs.push(run);
    else runsByWorker.set(workerId, [run]);
  }

  function open(next: TeamDialog) {
    setRetryOnly(false);
    setConflict(false);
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
        refresh();
      } catch (cause) {
        if (!signal.aborted && cause instanceof ApiError) {
          if (outcomeUncertain(cause)) {
            if (idempotent) setRetryOnly(true);
            refresh();
          } else if (cause.code === 'stale_assignment' || cause.code === 'stale_attempt' || cause.status === 404) {
            setConflict(true);
            if (cause.status === 404) refresh();
          }
        }
        throw cause;
      }
    });
  }

  function create(action: TeamEnrollment['action']) {
    open({ action, requestId: crypto.randomUUID(), workspaceId: activeWorkspace ? workspaceId ?? '' : '' });
  }

  function updateWorker(worker: TeamWorker, signal: AbortSignal) {
    if (signal.aborted) return;
    workerList.updateData((current) => current?.page ? {
      ...current, page: { ...current.page, items: current.page.items.map((item) =>
        item.id === worker.id && item.workspaceId === worker.workspaceId ? worker : item) },
    } : current);
  }

  function applyWorkerAction(request: TeamWorkerAction) {
    perform(async (signal) => {
      if (request.action === 'cancel') {
        const { run, attemptId, requestId, worker } = request;
        const result = await api.cancelAttempt(worker, { runId: run.id, attemptId, requestId }, signal);
        if (!signal.aborted) teamRuns.remember({ ...run, status: result.status, team: result.team });
        if (result.status === 'cancelling') return '已送出指定任務的取消要求。';
        if (result.status === 'cancelled') return '指定任務已取消。';
        if (result.status === 'succeeded') return '指定任務已先完成，已保留完成結果。';
        return `指定任務已結案，結果為「${STATUS_LABELS[result.status]}」。`;
      }
      if (request.action === 'stop') {
        const worker = await api.stopWorker(request.worker, request.requestId, signal);
        updateWorker(worker, signal);
        return worker.process?.reclaimed ? `已回收 ${worker.name} 的程序。` : `已送出 ${worker.name} 的停止要求。`;
      }
      const worker = await api.setAccepting(request.worker, request.accepting, signal);
      updateWorker(worker, signal);
      return `${worker.name} 已${worker.accepting ? '恢復' : '停用'}接單。`;
    }, request.action !== 'accepting');
  }

  const issue = dialog?.action === 'issueNode' || dialog?.action === 'issueWorker' ? dialog : undefined;
  const currentNode = issue?.action === 'issueNode' ? nodes?.find((node) => node.id === issue.node.id) : undefined;
  const workerAction = dialog?.action === 'accepting' || dialog?.action === 'cancel' || dialog?.action === 'stop' ? dialog : undefined;
  const targetWorker = dialog?.action === 'assign' || dialog?.action === 'issueWorker' ? dialog.worker : workerAction?.worker;
  const currentWorker = targetWorker && workers?.find((worker) => worker.id === targetWorker.id && worker.workspaceId === targetWorker.workspaceId);
  const staleAccess = issue?.action === 'issueNode'
    ? !currentNode || currentNode.control === 'removed' || (!retryOnly && currentNode.accessTokenId !== issue.node.accessTokenId)
    : issue?.action === 'issueWorker' && (!currentWorker || !canIssueWorker(currentWorker) || (!retryOnly && currentWorker.accessTokenId !== issue.worker.accessTokenId));
  const staleAssignment = conflict || !currentWorker || currentWorker.assignmentVersion !== targetWorker?.assignmentVersion;
  const currentRun = workerAction?.action === 'cancel' ? teamRuns.runs.find((run) => run.id === workerAction.run.id) : undefined;
  const staleWorkerAction = workerAction && (conflict || !currentWorker ||
    (!retryOnly && (staleAssignment || !canConfirmWorkerAction(workerAction, currentWorker, currentRun))));

  return <>
    <AiHeading title="團隊資源" actions={<button type="button" className="button secondary" disabled={busy || teamRuns.loading} onClick={() => {
      refresh();
      supervisorDirectory.retry();
    }}>
      <RefreshIcon />重新載入
    </button>} />
    <search className="settings-field ai-filter"><label htmlFor={filterId}>依 Workspace 篩選</label>
      <select id={filterId} className="text-input" value={workspaceId ?? ''} disabled={mutation.busy}
        onChange={(event) => onNavigate({ view: 'team', workspaceId: event.target.value || undefined })}>
        <option value="">所有 Workspace</option>
        {workspaceId && !workspaceNames.has(workspaceId) ? <option value={workspaceId}>{workspaceId}</option> : null}
        {workspaces.data?.map(({ id, name }) => <option key={id} value={id}>{name}</option>)}
      </select>
    </search>
    {workspaces.error ? <Notice message={workspaces.error} retry={workspaces.retry} /> : null}
    {!supported ? <p className="muted">目前 Server 尚未開放團隊資源管理。</p> : null}
    {!dialog && mutation.error ? <Notice message={mutation.error} /> : null}
    <p className="access-note" role="status">{note}</p>
    {supported ? <>
      {!transport ? <p className="muted">專用憑證需要 HTTPS 或雙端 loopback 連線。</p> : null}
      {supervisorDirectory.error ? <Notice message={supervisorDirectory.error} retry={supervisorDirectory.retry} /> : null}
      <section className="ai-panel ai-stack">
        <header className="ai-heading"><h3>執行節點</h3>
          <button type="button" className="button primary" disabled={busy || !transport || !activeWorkspaces.length}
            onClick={() => create('createNode')}><PlusIcon />建立執行節點</button>
        </header>
        <TeamPagination label="執行節點分頁" {...nodeList} disabled={mutation.busy} />
        {nodeList.error ? <Notice message={nodeList.error} retry={refreshNodes} /> : null}
        {nodeList.loading && !nodes ? <Loading text="正在載入執行節點…" /> : null}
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
        </li>)}</ul> : nodes ? <p className="muted">目前沒有符合條件的節點。</p> : null}
      </section>
      <section className="ai-panel ai-stack">
        <header className="ai-heading"><h3>Worker 名冊</h3>
          <button type="button" className="button primary" disabled={busy || !transport || !activeWorkspaces.length}
            onClick={() => create('createWorker')}><PlusIcon />登錄外部 Worker</button>
        </header>
        <TeamPagination label="Worker 名冊分頁" {...workerList} disabled={mutation.busy} />
        {workerList.error ? <Notice message={workerList.error} retry={refreshWorkers} /> : null}
        {workerList.loading && !workers ? <Loading text="正在載入 Worker 名冊…" /> : null}
        {workspaceId && workers?.length ? <TeamRunLookup disabled={busy || teamRuns.loading}
          onLookup={(runId) => { setNote(''); void mutation.submit((signal) => teamRuns.lookup(runId, signal)); }} /> : null}
        {teamRuns.error ? <Notice message={teamRuns.error} retry={refreshRuns} /> : null}
        {workers?.length ? <ul className="access-list ai-list ai-team-list" role="list">{workers.map((worker) => {
          const origin = worker.origin;
          const reasons = [...new Set([...worker.reasons, ...(worker.process?.reason ? [worker.process.reason] : [])])];
          const runs = runsByWorker.get(worker.id) ?? [];
          const handover = runs.some((run) => {
            const attempt = run.team?.attempt;
            return attempt && attempt.assignmentVersion < worker.assignmentVersion && holdsTeamAttempt(run);
          });
          const assignLabel = worker.supervisorId ? '改派 Worker' : '指派 Worker';
          const acceptingLabel = worker.accepting ? '停用接單' : '恢復接單';
          return <li key={worker.id}>
            <div className="ai-row-info">
              <h4>{worker.name}</h4>
              <p className="identifier">{worker.id}</p>
              <p>{workspaceNames.get(worker.workspaceId) ?? worker.workspaceId} · {worker.supervisorId ? `直屬主管 ${supervisorNames.get(worker.supervisorId) ?? worker.supervisorId}` : '待指派'}</p>
              <p>指派版本 {worker.assignmentVersion}</p>
              {handover ? <p><span className="chip warm">交接中</span> 原執行嘗試仍占用名額。</p> : null}
              {origin.kind === 'managed' ? <>
                <p>受管 Worker · 節點 {origin.nodeId} · 建立者 {supervisorNames.get(origin.createdBySupervisorId) ?? origin.createdBySupervisorId}</p>
                <p className="identifier">啟動識別 {origin.launchId}</p>
              </> : <p>外部 Worker · {worker.accessTokenId ? '已核發專用憑證' : '尚未核發專用憑證'}</p>}
              {worker.process ? <p>{workerProcessLabels[worker.process.state]}{worker.process.reclaimed ? ' · 已回收' : ''}</p> : null}
              {worker.process?.state === 'stopping' && !worker.process.reclaimed ? <p>等待節點確認程序回收。</p> : null}
              <p>{worker.accepting ? '接單已開啟' : '接單已暫停'}</p>
              {worker.capabilities ? <p>{[teamEngineLabels[worker.capabilities.engine],
                ...worker.capabilities.runKinds.map((kind) => teamRunKindLabels[kind]),
                ...worker.capabilities.skillIds.map((skill) => AGENT_RUNTIME_SKILL_LABELS[skill])].join(' · ')}</p> : null}
              {reasons.map((reason) => <p key={reason}>{workerReasonLabel(reason)}</p>)}
              <CapacityDetails capacity={worker.capacity} lastActivityAt={worker.lastActivityAt} />
              {runs.length ? <ul className="ai-team-run-list" aria-label="團隊執行紀錄" role="list">
                {runs.map((run) => {
                  const attempt = run.team?.attempt;
                  if (!attempt) return null;
                  return <li key={run.id}>
                    <RunStatusBadge run={run} />
                    <p>Run ID <code className="identifier">{run.id}</code></p>
                    <p>Attempt ID <code className="identifier">{attempt.attemptId}</code></p>
                    <TeamRunFacts team={run.team} supervisorName={supervisorNames.get(attempt.supervisorId)} />
                    {canCancelAttempt(worker, run) ? <button type="button" className="button danger-outline ai-fit" disabled={busy || teamRuns.loading}
                      aria-label={`取消指定任務（${run.id}）`} onClick={() => open({ action: 'cancel', worker, run, attemptId: attempt.attemptId, requestId: crypto.randomUUID() })}>
                      取消指定任務
                    </button> : null}
                  </li>;
                })}
              </ul> : null}
            </div>
            <div className="action-row ai-actions">
              <ConnectionStatus connection={worker.connection} />
              {canAssign(worker) ? <button type="button" className="button secondary" disabled={busy} aria-label={`${assignLabel}（${worker.name}）`}
                onClick={() => open({ action: 'assign', worker })}>{assignLabel}</button> : null}
              {worker.allowedActions.includes('set_accepting') ? <button type="button" className="button secondary" disabled={busy || !canSetAccepting(worker)}
                aria-label={`${acceptingLabel}（${worker.name}）`} onClick={() => open({ action: 'accepting', worker, accepting: !worker.accepting })}>
                {acceptingLabel}
              </button> : null}
              {canStopWorker(worker) ? <button type="button" className="button danger-outline" disabled={busy} aria-label={`停止受管程序（${worker.name}）`}
                onClick={() => open({ action: 'stop', worker, requestId: crypto.randomUUID() })}>停止受管程序</button> : null}
              {!workspaceId && (worker.capacity.occupied > 0 || worker.allowedActions.includes('cancel')) ? <AiLink className="button secondary"
                route={{ view: 'team', workspaceId: worker.workspaceId }} onNavigate={onNavigate} aria-label={`查看團隊任務（${worker.name}）`}>查看團隊任務</AiLink> : null}
              {canIssueWorker(worker) ? <CredentialButton tokenId={worker.accessTokenId} name={worker.name} disabled={busy || !transport}
                onClick={() => open({ action: 'issueWorker', worker, requestId: crypto.randomUUID() })} /> : null}
            </div>
          </li>;
        })}</ul> : workers ? <p className="muted">目前沒有符合條件的 Worker。</p> : null}
      </section>
      {workspaceId ? <AiTeamRouting api={api} workspaceId={workspaceId} active={activeWorkspace}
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
    {dialog?.action === 'assign' ? <TeamAssignmentDialog worker={dialog.worker} api={supervisors}
      reload={assignmentReload} onAccessChanged={onAccessChanged}
      busy={busy} saving={mutation.busy} error={mutation.error} onClose={close}
      stale={staleAssignment || !currentWorker || !canAssign(currentWorker)}
      onAssign={(supervisor) => perform(async (signal) => {
        const worker = await api.assignWorker(dialog.worker, supervisor.id, signal);
        if (!signal.aborted) setAssignedSupervisorNames((current) => new Map(current).set(supervisor.id, supervisor.name));
        updateWorker(worker, signal);
        return `已${dialog.worker.supervisorId ? '改派' : '指派'} ${worker.name} 給 ${supervisor.name}。`;
      })} /> : null}
    {workerAction ? <TeamWorkerActionDialog request={workerAction} busy={busy || (workerAction.action === 'cancel' && teamRuns.loading)} saving={mutation.busy}
      error={mutation.error} stale={Boolean(staleWorkerAction)} retryOnly={retryOnly} onClose={close} onConfirm={() => applyWorkerAction(workerAction)} /> : null}
    {receipt ? <TeamCredentialReceipt receipt={receipt} onClose={() => setReceipt(undefined)}
      onClear={() => setReceipt((current) => current && { ...current, token: undefined })} /> : null}
  </>;
}

function TeamPagination({ label, pageNumber, previous, next, disabled }: {
  label: string; pageNumber: number; previous?: () => void; next?: () => void; disabled: boolean;
}) {
  if (!previous && !next) return null;
  return <nav className="action-row ai-actions" aria-label={label}>
    <button type="button" className="button secondary" disabled={disabled || !previous} onClick={previous}>上一頁</button>
    <span className="muted" role="status">第 {pageNumber} 頁</span>
    <button type="button" className="button secondary" disabled={disabled || !next} onClick={next}>下一頁</button>
  </nav>;
}

function TeamRunLookup({ disabled, onLookup }: { disabled: boolean; onLookup: (runId: string) => void }) {
  const id = useId();
  const [value, setValue] = useState('');
  return <form className="ai-routing-form" onSubmit={(event) => {
    event.preventDefault();
    if (!disabled) onLookup(value.trim().toLowerCase());
  }}>
    <div className="settings-field">
      <label htmlFor={id}>依 Run ID 查詢團隊任務</label>
      <input id={id} className="text-input" value={value} required autoComplete="off" spellCheck={false}
        pattern="\s*[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}\s*"
        onChange={(event) => setValue(event.target.value)} />
    </div>
    <button type="submit" className="button secondary" disabled={disabled}>查詢</button>
  </form>;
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
