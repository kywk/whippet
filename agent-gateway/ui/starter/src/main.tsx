import { StrictMode, useEffect, useState, useSyncExternalStore } from 'react';
import { createRoot } from 'react-dom/client';
import { Button, ConsoleShell, DataTable, EmptyState, Field, Loading, Notice, PageHeader, TaskMonitor, TaskStatusBadge } from '@agent-gateway/ui';
import type { AgentTask } from '@agent-gateway/ui';
import { createDemoClient } from './demo';
import type { StarterClient, StarterTask } from './demo';
import '@agent-gateway/ui/styles.css';
import './styles.css';

function subscribe(listener: () => void) {
  window.addEventListener('hashchange', listener);
  return () => window.removeEventListener('hashchange', listener);
}
const readRoute = () => window.location.hash || '#tasks/example-queue';
const taskHref = (id: string) => `#tasks/${encodeURIComponent(id)}`;
const describeError = (error: unknown) => error instanceof Error ? error.message : '無法讀取示範任務。';

function getTaskId(route: string) {
  const prefix = '#tasks/';
  if (!route.startsWith(prefix)) return '';
  try { return decodeURIComponent(route.slice(prefix.length)); } catch { return ''; }
}

function Starter({ client, brand, identity }: { client: StarterClient; brand: string; identity: string }) {
  const route = useSyncExternalStore(subscribe, readRoute);
  const creating = route === '#new';
  const taskId = getTaskId(route);
  const [observed, setObserved] = useState<AgentTask>();
  return <ConsoleShell className="starter" brand={<a href="#tasks">{brand}</a>} identity={<span>{identity} · 本機示範</span>}
    navigation={<>
      <a href="#tasks" aria-current={creating ? undefined : 'page'}>任務清單</a>
      <a href="#new" aria-current={creating ? 'page' : undefined}>新增任務</a>
    </>}>
    {creating ? <>
      <PageHeader title="新增任務" description="提交後可查看排隊、執行與結束狀態。" />
      <NewTask client={client} onCreated={id => { window.location.hash = taskHref(id); }} />
    </> : <>
      <PageHeader title="Agent 任務" description="追蹤送出的工作，以及目前等待的原因。"
        actions={<a className="button primary" href="#new">新增任務</a>} />
      <div className="starter-grid">
        <TaskList client={client} taskId={taskId} observed={observed} />
        {taskId ? <TaskMonitor client={client} taskId={taskId} pollMs={1000} describeError={describeError} onTaskUpdate={setObserved} /> : null}
      </div>
    </>}
  </ConsoleShell>;
}

function TaskList({ client, taskId, observed }: { client: StarterClient; taskId: string; observed?: AgentTask }) {
  const [tasks, setTasks] = useState<StarterTask[]>();
  const [error, setError] = useState<string>();
  const [retry, setRetry] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout> | undefined;
    async function read() {
      try {
        const result = await client.list(controller.signal);
        if (controller.signal.aborted) return;
        setTasks(result);
        setError(undefined);
        timer = setTimeout(read, 2000);
      } catch (cause) {
        if (!controller.signal.aborted) setError(describeError(cause));
      }
    }
    void read();
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [client, retry]);

  return <section className="ag-panel" aria-labelledby="starter-task-list">
    <header className="ag-panel-header"><h2 id="starter-task-list">任務清單</h2></header>
    {error ? <div className="ag-panel-body"><Notice message={error} retry={() => setRetry(value => value + 1)} /></div> : null}
    {tasks?.length ? <DataTable caption="示範任務清單">
      <thead><tr><th scope="col">任務</th><th scope="col">狀態</th></tr></thead>
      <tbody>{tasks.map(task => <tr key={task.id} className={taskId === task.id ? 'starter-current' : undefined}>
        <td><a href={taskHref(task.id)} aria-current={taskId === task.id ? 'true' : undefined}>{task.title}</a><code>{task.id}</code></td>
        <td><TaskStatusBadge status={observed?.id === task.id && taskId === task.id ? observed.status : task.status} /></td>
      </tr>)}</tbody>
    </DataTable> : tasks ? <EmptyState title="尚無任務" text="新增任務後，可在這裡查看進度。" heading="h3" /> :
      !error ? <div className="ag-panel-body"><Loading text="正在載入任務…" /></div> : null}
  </section>;
}

function NewTask({ client, onCreated }: { client: StarterClient; onCreated: (id: string) => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  return <section className="ag-panel starter-form">
    <form method="post" className="ag-panel-body ag-stack" aria-label="新增任務" onSubmit={async event => {
      event.preventDefault();
      if (busy) return;
      const form = new FormData(event.currentTarget);
      const name = String(form.get('name') ?? '').trim();
      if (!name) { setError('請填寫任務名稱。'); return; }
      setError(undefined);
      setBusy(true);
      try {
        const task = await client.submit(name, form.get('outcome') === 'failed' ? 'failed' : 'succeeded');
        onCreated(task.id);
      } catch (cause) {
        setError(describeError(cause));
      } finally {
        setBusy(false);
      }
    }}>
      <Field label="任務名稱" required>{control => <input {...control} name="name" maxLength={80} disabled={busy} />}</Field>
      <Field label="示範結果">{control => <select {...control} name="outcome" disabled={busy}>
        <option value="succeeded">執行完成</option><option value="failed">執行失敗</option>
      </select>}</Field>
      {error ? <Notice message={error} /> : null}
      <div className="ag-actions"><Button type="submit" variant="primary" disabled={busy}>{busy ? '送出中…' : '送出任務'}</Button><a href="#tasks">返回清單</a></div>
    </form>
  </section>;
}

createRoot(document.getElementById('root')!).render(<StrictMode>
  <Starter client={createDemoClient()} brand="任務工作台" identity="本機操作者" />
</StrictMode>);
