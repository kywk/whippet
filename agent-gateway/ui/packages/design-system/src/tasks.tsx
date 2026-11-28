import { useEffect, useId, useState } from 'react';
import type { ReactNode } from 'react';
import { Loading, Notice, StatusBadge } from './primitives.js';
import type { BadgeTone } from './primitives.js';

const states = {
  queued: { label: '排隊中', tone: 'active', step: '排隊' },
  running: { label: '執行中', tone: 'active', step: '執行' },
  waiting_input: { label: '等待補充', tone: 'active', step: '執行' },
  cancelling: { label: '取消中', tone: 'active', step: '執行' },
  succeeded: { label: '已完成', tone: 'success', step: '結束' },
  failed: { label: '失敗', tone: 'danger', step: '結束' },
  cancelled: { label: '已取消', tone: 'neutral', step: '結束' },
} as const satisfies Record<string, { label: string; tone: BadgeTone; step: string }>;

export type AgentTaskStatus = keyof typeof states;
export interface AgentTask {
  id: string;
  status: AgentTaskStatus;
  reason?: string;
  attempt?: string;
  updatedAt?: string;
}

export interface TaskClient {
  getTask(id: string, signal: AbortSignal): Promise<AgentTask>;
}

const dateTime = new Intl.DateTimeFormat('zh-TW', { dateStyle: 'short', timeStyle: 'medium' });

export function TaskStatusBadge({ status }: { status: AgentTaskStatus }) {
  const { label, tone } = states[status];
  return <StatusBadge tone={tone}>{label}</StatusBadge>;
}

export function TaskProgress({ task, title = '任務進度', actions }: {
  task: AgentTask; title?: string; actions?: ReactNode;
}) {
  const id = useId();
  const timestamp = task.updatedAt ? Date.parse(task.updatedAt) : Number.NaN;
  return <section className="ag-panel ag-task" aria-labelledby={id}>
    <header className="ag-panel-header">
      <h2 id={id}>{title}</h2>
      <div role="status"><TaskStatusBadge status={task.status} /></div>
    </header>
    <div className="ag-panel-body">
      <ol className="ag-task-steps" aria-label="任務階段">
        {['排隊', '執行', '結束'].map(step => <li key={step} aria-current={states[task.status].step === step ? 'step' : undefined}>{step}</li>)}
      </ol>
      {task.reason ? <p className="ag-task-reason">{task.reason}</p> : null}
      <dl className="ag-task-meta">
        <div><dt>任務 ID</dt><dd><code>{task.id}</code></dd></div>
        {task.attempt ? <div><dt>Attempt</dt><dd><code>{task.attempt}</code></dd></div> : null}
        {!Number.isNaN(timestamp) ? <div><dt>最後更新</dt><dd><time dateTime={task.updatedAt}>{dateTime.format(timestamp)}</time></dd></div> : null}
      </dl>
      {actions ? <div className="ag-actions">{actions}</div> : null}
    </div>
  </section>;
}

interface Snapshot {
  client: TaskClient;
  id: string;
  task?: AgentTask;
  error?: string;
}

export function TaskMonitor({ client, taskId, pollMs = 3000, describeError, actions, onTaskUpdate }: {
  client: TaskClient; taskId: string; pollMs?: number;
  describeError?: (error: unknown) => string; actions?: (task: AgentTask) => ReactNode;
  onTaskUpdate?: (task: AgentTask) => void;
}) {
  const [snapshot, setSnapshot] = useState<Snapshot>();
  const [retry, setRetry] = useState(0);

  useEffect(() => {
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout> | undefined;
    async function read() {
      try {
        const task = await client.getTask(taskId, controller.signal);
        if (controller.signal.aborted) return;
        setSnapshot({ client, id: taskId, task });
        onTaskUpdate?.(task);
        if (states[task.status].step !== '結束') timer = setTimeout(read, pollMs);
      } catch (error) {
        if (!controller.signal.aborted) {
          setSnapshot(previous => ({
            client, id: taskId, error: describeError?.(error) ?? '無法讀取任務進度。請重試。',
            task: previous?.client === client && previous.id === taskId ? previous.task : undefined,
          }));
        }
      }
    }
    void read();
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [client, taskId, pollMs, describeError, onTaskUpdate, retry]);

  const current = snapshot?.client === client && snapshot.id === taskId ? snapshot : undefined;
  return <>
    {current?.error ? <Notice message={current.error} retry={() => {
      setSnapshot({ client, id: taskId });
      setRetry(value => value + 1);
    }} /> : null}
    {current?.task ? <TaskProgress task={current.task} actions={current.error ? undefined : actions?.(current.task)} /> : null}
    {!current?.task && !current?.error ? <Loading text="正在載入任務進度…" /> : null}
  </>;
}
