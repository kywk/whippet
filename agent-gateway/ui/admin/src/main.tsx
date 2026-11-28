import { StrictMode, useEffect, useId, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { Button, ConsoleShell, Loading, Notice } from '@agent-gateway/ui';
import { AdminError, createAdminClient, describeAdminError } from './api';
import type { AdminClient, AdminRole } from './api';
import { field, TextField, useAdminAction } from './components';
import { NodesPage } from './nodes';
import { AuditPage, TasksPage } from './operations';
import { ProjectPage, ProjectsPage } from './projects';
import { useRoute } from './routes';
import '@agent-gateway/ui/styles.css';
import './styles.css';

type Session = 'checking' | 'anonymous' | { role: AdminRole } | { error: string };

function GatewayAdmin() {
  const [session, setSession] = useState<Session>('checking');
  const [probe, setProbe] = useState(0);
  const [client] = useState(() => createAdminClient(() => setSession('anonymous')));
  useEffect(() => {
    const controller = new AbortController();
    void client.session(controller.signal).then(result => {
      if (!controller.signal.aborted) setSession(result);
    }).catch(error => {
      if (controller.signal.aborted) return;
      setSession(error instanceof AdminError && error.status === 401 ? 'anonymous' : { error: describeAdminError(error) });
    });
    return () => controller.abort();
  }, [client, probe]);

  if (typeof session === 'object' && 'role' in session) return <AdminPages client={client} role={session.role} onLogout={() => setSession('anonymous')} />;
  return <main className="ag-ui ag-entry">
    <div className="ag-panel admin-login">
      <div className="ag-panel-body ag-stack">
        <h1>登入 Agent Gateway</h1>
        {session === 'checking' ? <Loading text="正在確認管理登入…" /> :
          session === 'anonymous' ? <Login client={client} onAuthenticated={() => setSession({ role: 'platform_admin' })} /> :
            <Notice message={session.error} retry={() => { setSession('checking'); setProbe(value => value + 1); }} />}
      </div>
    </div>
  </main>;
}

function Login({ client, onAuthenticated }: { client: AdminClient; onAuthenticated: () => void }) {
  const { busy, error, run } = useAdminAction();
  const formId = useId();
  return <form action="/v1/admin/session" method="post" className="ag-stack" aria-describedby={formId}
    onSubmit={event => {
      event.preventDefault();
      const form = event.currentTarget;
      const token = field(new FormData(form), 'admin_token');
      form.reset();
      void run(async () => { await client.login(token); onAuthenticated(); });
    }}>
    <p id={formId} className="ag-hint">使用部署時設定的平台管理權杖登入。</p>
    <TextField label="管理權杖" name="admin_token" type="password" autoComplete="off" required disabled={busy} />
    <Button variant="primary" type="submit" disabled={busy}>{busy ? '登入中…' : '登入管理台'}</Button>
    {error ? <Notice message={error} /> : null}
  </form>;
}

const menu = [['projects', 'Projects'], ['nodes', '執行節點'], ['tasks', 'Agent 任務'], ['audit', '稽核紀錄']] as const;

function AdminPages({ client, role, onLogout }: { client: AdminClient; role: AdminRole; onLogout: () => void }) {
  const route = useRoute();
  const { busy, error, run } = useAdminAction();
  const platformAdmin = role === 'platform_admin';
  const page = route.page === 'nodes' && !platformAdmin ? 'projects' : route.page;
  return <ConsoleShell brand={<a href="#projects">Agent Gateway</a>}
    navigation={menu.filter(([id]) => platformAdmin || id !== 'nodes').map(([id, label]) =>
      <a href={`#${id}`} key={id} aria-current={page === id ? 'page' : undefined}>{label}</a>)}
    identity={<div className="admin-identity"><span>{platformAdmin ? '平台管理者' : 'Project 管理者'}</span><button type="button" disabled={busy} onClick={() => {
      void run(async () => {
        try {
          await client.logout();
        } catch (cause) {
          if (!(cause instanceof AdminError && cause.status === 401)) throw cause;
        }
        onLogout();
      });
    }}>{busy ? '登出中…' : '登出'}</button></div>}>
    {error ? <Notice message={error} /> : null}
    {page === 'projects' ? route.page === 'projects' && route.id
      ? <ProjectPage key={route.id} client={client} id={route.id} detail={route.detail} platformAdmin={platformAdmin} />
      : <ProjectsPage client={client} platformAdmin={platformAdmin} /> : null}
    {page === 'nodes' ? <NodesPage client={client} /> : null}
    {page === 'tasks' ? <TasksPage client={client} id={route.id} /> : null}
    {page === 'audit' ? <AuditPage client={client} /> : null}
  </ConsoleShell>;
}

createRoot(document.getElementById('root')!).render(<StrictMode><GatewayAdmin /></StrictMode>);
