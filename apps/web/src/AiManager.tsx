import type { ReactNode } from 'react';
import type { AiManagementRoute } from './access';
import { AiAgentCreate } from './AiAgentCreate';
import { AiAgentDetail, AiAgents } from './AiAgents';
import { AiHeading, AiLink } from './AiManagerUI';
import type { AiNavigate, AiWorkspaceDirectory } from './AiManagerUI';
import { AiResourceDetail, AiResources } from './AiResources';
import { AiRouting } from './AiRouting';
import { AiSupervisors } from './AiSupervisors';
import { AiTeamResources } from './AiTeamResources';
import type { AiAdminApi } from './aiAdminTypes';
import type { AiSupervisorApi } from './aiSupervisorTypes';
import type { AiTeamApi } from './aiTeamTypes';
import { Notice } from './components';
import { GearIcon, PanelIcon, ScriptIcon, UsersIcon } from './icons';
import type { TeamRunApi } from './teamRuns';
import './ai-manager.css';

const sections = [
  { view: 'resources', label: '執行資源', icon: PanelIcon },
  { view: 'agents', label: 'Agent 清單', icon: ScriptIcon },
  { view: 'supervisors', label: 'AI 主管名冊', icon: UsersIcon },
  { view: 'team', label: '團隊資源', icon: PanelIcon },
  { view: 'routing', label: 'Workspace 選用', icon: GearIcon },
] as const;

export function AiManager({ api, supervisors, team, runApi, apiBase, route, workspaces, onNavigate, onAccessChanged }: {
  api?: AiAdminApi; supervisors?: AiSupervisorApi; team?: AiTeamApi; apiBase: string; route: AiManagementRoute; workspaces: AiWorkspaceDirectory;
  runApi: TeamRunApi; onNavigate: AiNavigate; onAccessChanged: () => void;
}) {
  let content: ReactNode = <Notice message="目前無法連線至此管理介面。" />;
  if (route.view === 'supervisors' && supervisors) {
    content = <AiSupervisors api={supervisors} apiBase={apiBase} workspaces={workspaces} onAccessChanged={onAccessChanged} />;
  } else if (route.view === 'team' && team && supervisors) {
    content = <AiTeamResources api={team} supervisors={supervisors} runApi={runApi} apiBase={apiBase} workspaces={workspaces} workspaceId={route.workspaceId}
      onNavigate={onNavigate} onAccessChanged={onAccessChanged} />;
  } else if (api) {
    const listProps = { api, workspaces, onNavigate };
    const detailProps = { ...listProps, apiBase, onAccessChanged };
    switch (route.view) {
      case 'resources': content = <AiResources {...listProps} />; break;
      case 'agents': content = <AiAgents {...listProps} />; break;
      case 'create': content = <AiAgentCreate {...detailProps} />; break;
      case 'routing': content = <AiRouting {...listProps} workspaceId={route.workspaceId} onAccessChanged={onAccessChanged} />; break;
      case 'resource': content = route.id ? <AiResourceDetail key={route.id} {...detailProps} id={route.id} /> : <AiMissingResource />; break;
      case 'agent': content = route.id ? <AiAgentDetail key={route.id} {...detailProps} id={route.id} /> : <AiMissingResource />; break;
    }
  }
  const active = route.view === 'resource' ? 'resources' : route.view === 'create' || route.view === 'agent' ? 'agents' : route.view;
  return <section className="access-view ai-view" aria-labelledby="ai-manager-title">
    <h1 id="ai-manager-title">AI Manager</h1>
    <nav className="ai-navigation" aria-label="AI Manager 導覽">
      {sections.filter(({ view }) => view === 'supervisors' ? supervisors : view === 'team' ? team && supervisors : api).map(({ view, label, icon: Icon }) => (
        <AiLink key={view} className="ai-section-link" route={{ view }} onNavigate={onNavigate}
          aria-current={active === view ? (route.view === view ? 'page' : 'location') : undefined}>
          <Icon /><span>{label}</span>
        </AiLink>
      ))}
    </nav>
    <div className="ai-stack">{content}</div>
  </section>;
}

function AiMissingResource() {
  return <><AiHeading title="找不到資源" /><Notice message="連結缺少資源識別。請從管理清單重新選擇。" /></>;
}
