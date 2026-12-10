export interface ManagerStatus {
  id: string;
  name: string;
  revision: number;
  workspaceIds: string[] | null;
  control: 'enabled' | 'paused' | 'draining' | 'removed';
  connection: 'waiting_connection' | 'online' | 'offline';
  lastActivityAt: string | null;
  capacity: { total: number | null; occupied: number; available: number | null };
  allowedActions: ManagerAction[];
}
export type ManagerAction = 'assign' | 'pause_dispatch' | 'resume_dispatch' | 'drain_remove';
export type ManagerChange = { action: 'assign'; revision: number; workspaceIds: string[] | null }
  | { action: Exclude<ManagerAction, 'assign'>; revision: number };
export interface ManagerApi {
  listResources(after: string | null, signal?: AbortSignal): Promise<{ items: ManagerStatus[]; nextAfter: string | null }>;
  changeResource(id: string, change: ManagerChange, signal?: AbortSignal): Promise<ManagerStatus>;
}
