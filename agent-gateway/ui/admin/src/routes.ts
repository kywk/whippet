import { useSyncExternalStore } from 'react';

function subscribe(listener: () => void) {
  window.addEventListener('hashchange', listener);
  return () => window.removeEventListener('hashchange', listener);
}
const currentHash = () => window.location.hash.slice(1);

export function useRoute() {
  const hash = useSyncExternalStore(subscribe, currentHash);
  const [page, encodedId, detail] = hash.split('/');
  let id = '';
  try { id = decodeURIComponent(encodedId ?? ''); } catch { /* Malformed URL fragments have no selection. */ }
  return { page: page === 'nodes' || page === 'tasks' || page === 'audit' ? page : 'projects', id, detail };
}

export function projectHref(projectId: string, detail?: string) {
  return `#projects/${encodeURIComponent(projectId)}${detail ? `/${detail}` : ''}`;
}
