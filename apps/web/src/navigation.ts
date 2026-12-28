export const WORKSPACE_VIEWS = ['tests', 'settings', 'catalog', 'members', 'archive'] as const;
export type WorkspaceViewName = typeof WORKSPACE_VIEWS[number];

/** 可分享的位置。只含識別碼，開啟時仍由 Server 判斷權限。 */
export interface WorkspaceRoute {
  workspaceId: string;
  /** 省略時為工作區首頁。 */
  view?: WorkspaceViewName;
  testId?: string;
}

const routeKeys = ['workspace', 'view', 'test'] as const;

export function readWorkspaceRoute(search: string): WorkspaceRoute | undefined {
  const params = new URLSearchParams(search);
  const workspaceId = params.get('workspace');
  if (!workspaceId || params.has('admin')) return undefined;
  const testId = params.get('test');
  if (testId) return { workspaceId, view: 'tests', testId };
  const view = WORKSPACE_VIEWS.find((name) => name !== 'tests' && name === params.get('view'));
  return view ? { workspaceId, view } : { workspaceId };
}

/** 保留其他查詢參數，只取代工作區位置。省略 route 時移除位置。 */
export function workspaceHref(pathname: string, search: string, route?: WorkspaceRoute): string {
  const params = new URLSearchParams(search);
  for (const key of [...routeKeys, 'admin']) params.delete(key);
  if (route) {
    params.set('workspace', route.workspaceId);
    if (route.testId) params.set('test', route.testId);
    else if (route.view && route.view !== 'tests') params.set('view', route.view);
  }
  const query = params.toString();
  return query ? `${pathname}?${query}` : pathname;
}
