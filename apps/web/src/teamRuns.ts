import { useCallback, useRef } from 'react';
import { ApiError } from './api';
import { useResource } from './hooks';
import { isActiveRun } from './types';
import type { Run, WhippetApi } from './types';

export type TeamRunApi = Pick<WhippetApi, 'listWorkspaceRunActivity' | 'getRun'>;

export function holdsTeamAttempt(run: Run) {
  return !!run.team?.attempt && (isActiveRun(run) || run.team.reclaimed === false);
}

export function useTeamRuns(api: TeamRunApi, onAccessChanged: () => void, workspaceId?: string) {
  const cache = useRef<{ workspaceId: string; runs: Map<string, Run> }>(undefined);
  const load = useCallback(async (signal: AbortSignal) => {
    if (!workspaceId) {
      cache.current = undefined;
      return { workspaceId, runs: [] };
    }
    const previous = cache.current?.workspaceId === workspaceId ? cache.current.runs : new Map<string, Run>();
    try {
      const activity = await api.listWorkspaceRunActivity(workspaceId, undefined, signal);
      const ids = new Set(activity.filter((run) => isActiveRun(run) && run.status !== 'queued').map((run) => run.id));
      for (const run of previous.values()) if (holdsTeamAttempt(run)) ids.add(run.id);

      const results = await Promise.all([...ids].map(async (id) => {
        try { return { id, run: await api.getRun(id, signal, workspaceId) }; }
        catch (cause) {
          if (cause instanceof ApiError && cause.status === 404) return { id, run: undefined };
          throw cause;
        }
      }));
      signal.throwIfAborted();
      const runs = new Map(previous);
      for (const { id, run } of results) {
        if (run?.id === id && run.workspaceId === workspaceId && run.team?.attempt) runs.set(id, run);
        else runs.delete(id);
      }
      cache.current = { workspaceId, runs };
      return { workspaceId, runs: [...runs.values()] };
    } catch (cause) {
      if (!signal.aborted && cause instanceof ApiError && (cause.status === 401 || cause.status === 403)) onAccessChanged();
      throw cause;
    }
  }, [api, onAccessChanged, workspaceId]);
  const resource = useResource(load, true);

  function remember(run: Run) {
    if (!workspaceId || run.workspaceId !== workspaceId || !run.team?.attempt) return;
    const runs = new Map(cache.current?.workspaceId === workspaceId ? cache.current.runs : []);
    runs.set(run.id, run);
    cache.current = { workspaceId, runs };
    resource.updateData(() => ({ workspaceId, runs: [...runs.values()] }));
  }

  async function lookup(id: string, signal: AbortSignal) {
    const run = await api.getRun(id, signal, workspaceId);
    if (run.id !== id || run.workspaceId !== workspaceId || !run.team?.attempt) {
      throw new ApiError('此 Workspace 找不到這筆團隊執行嘗試。', 'NOT_FOUND', 404);
    }
    if (!signal.aborted) remember(run);
  }

  return { runs: resource.data?.workspaceId === workspaceId ? resource.data?.runs ?? [] : [],
    error: resource.error, loading: resource.loading, retry: resource.retry, remember, lookup };
}
