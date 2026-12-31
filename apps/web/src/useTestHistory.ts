import { t } from './i18n';
import { useCallback, useEffect, useMemo, useReducer, useRef, useState } from 'react';
import { errorMessage } from './api';
import { useResource } from './hooks';
import { isActiveRun, matchesRunHistoryScope, RUN_SUMMARY_BATCH_SIZE } from './types';
import type { HistoryPage, Run, RunHistoryScope, WhippetApi } from './types';

type LoadPage<T> = (after: string | undefined, signal: AbortSignal) => Promise<HistoryPage<T>>;

function useHistoryPages<T extends { id: string }>(load: LoadPage<T> | undefined) {
  type State = HistoryPage<T> & { source?: LoadPage<T>; pending?: 'first' | 'more'; failure?: { message: string; after?: string } };
  const [saved, setState] = useState<State>({ items: [], nextAfter: null, pending: 'first', source: load });
  const state: State = saved.source === load ? saved : { items: [], nextAfter: null, pending: 'first', source: load };
  const pending = useRef<AbortController | undefined>(undefined);

  const loadPage = useCallback(async (after?: string) => {
    if (!load) return;
    if (pending.current && !pending.current.signal.aborted) {
      if (after !== undefined) return;
      pending.current.abort();
    }
    const controller = new AbortController();
    pending.current = controller;
    setState((current) => ({
      ...(current.source === load ? current : { items: [], nextAfter: null, source: load }),
      pending: after === undefined ? 'first' : 'more', failure: undefined,
    }));
    try {
      const page = await load(after, controller.signal);
      if (controller.signal.aborted) return;
      setState((current) => {
        const items = new Map<string, T>();
        if (after !== undefined) for (const entry of current.items) items.set(entry.id, entry);
        for (const entry of page.items) items.set(entry.id, entry);
        return { items: [...items.values()], nextAfter: page.nextAfter, source: load };
      });
    } catch (cause) {
      if (!controller.signal.aborted) setState((current) => ({ ...current, pending: undefined, failure: { message: errorMessage(cause), after } }));
    } finally {
      if (pending.current === controller) pending.current = undefined;
    }
  }, [load]);

  const refresh = useCallback(() => { void loadPage(); }, [loadPage]);
  useEffect(() => {
    refresh();
    return () => pending.current?.abort();
  }, [refresh]);

  return {
    items: state.items,
    loading: Boolean(load) && state.pending === 'first',
    loadingMore: state.pending === 'more',
    hasMore: state.nextAfter !== null,
    error: state.failure?.message,
    refresh,
    retry: () => { void loadPage(state.failure?.after); },
    loadMore: () => { if (state.nextAfter !== null) void loadPage(state.nextAfter); },
  };
}

export function useVersionHistory(api: WhippetApi, testId: string) {
  const load = useCallback((after: string | undefined, signal: AbortSignal) => api.listVersionSummaries(testId, after, signal), [api, testId]);
  return useHistoryPages(load);
}

export function usePublishedVersion(api: WhippetApi, testId: string, versionId?: string | null) {
  const load = useCallback((signal: AbortSignal) => versionId ? api.getVersion(testId, versionId, signal) : Promise.resolve(undefined), [api, testId, versionId]);
  const resource = useResource(load);
  return { ...resource, data: resource.data?.id === versionId ? resource.data : undefined, loading: Boolean(versionId) && resource.loading };
}

interface RunEntry {
  run: Run;
  sequence: number;
  pinned: boolean;
}

function regressesStatus(current: Run, next: Run) {
  if (!isActiveRun(current)) return next.status !== current.status;
  return current.status === 'cancelling' && isActiveRun(next) && next.status !== 'cancelling';
}

export function useRunHistory(api: WhippetApi, testId: string, editingSessionId?: string, archived = false, workflowSequence?: number) {
  const [entries, setEntries] = useState(() => new Map<string, RunEntry>());
  const currentEntries = useRef(entries);
  const sequence = useRef(0);
  const schedulePoll = useRef<(() => void) | undefined>(undefined);
  const [visible, setVisible] = useState(() => !document.hidden);
  const [pollError, setPollError] = useState<string>();
  const [revision, refreshActive] = useReducer((value: number) => value + 1, 0);

  const mergeRuns = useCallback((runs: Run[], startedAt: number, pin = false) => {
    if (!runs.length) return;
    const next = new Map(currentEntries.current);
    for (const run of runs) {
      if (run.testId !== testId) continue;
      const current = next.get(run.id);
      const pinned = pin || current?.pinned === true || isActiveRun(run);
      // 較早送出的 GET 可以補上歷史列，該列狀態仍以較新的回應為準。
      if (current && (current.sequence > startedAt || regressesStatus(current.run, run))) {
        if (pinned && !current.pinned) next.set(run.id, { ...current, pinned });
        continue;
      }
      next.set(run.id, { run, sequence: startedAt, pinned });
    }
    currentEntries.current = next;
    setEntries(next);
    schedulePoll.current?.();
  }, [testId]);

  const loadPage = useCallback(async (scope: RunHistoryScope, after: string | undefined, signal: AbortSignal) => {
    const startedAt = ++sequence.current;
    const page = await api.listRunSummaries(testId, { ...scope, after }, signal);
    signal.throwIfAborted();
    mergeRuns(page.items, startedAt);
    return { items: page.items.map(({ id }) => ({ id })), nextAfter: page.nextAfter };
  }, [api, testId, mergeRuns]);
  const editingScope = useMemo<RunHistoryScope>(() => ({ scope: 'editing', editingSessionId }), [editingSessionId]);
  const loadFormal = useCallback((after: string | undefined, signal: AbortSignal) => loadPage({ scope: 'formal' }, after, signal), [loadPage]);
  const loadEditing = useCallback((after: string | undefined, signal: AbortSignal) => loadPage(editingScope, after, signal), [loadPage, editingScope]);
  const { items: formalItems, refresh: refreshFormalPage, ...formalPage } = useHistoryPages(loadFormal);
  const { items: editingItems, refresh: refreshEditingPage, ...editingPage } = useHistoryPages(editingSessionId !== undefined || archived ? loadEditing : undefined);

  const loadIds = useCallback(async (ids: string[], signal: AbortSignal) => {
    const batches: Promise<void>[] = [];
    for (let offset = 0; offset < ids.length; offset += RUN_SUMMARY_BATCH_SIZE) {
      const startedAt = ++sequence.current;
      const batch = ids.slice(offset, offset + RUN_SUMMARY_BATCH_SIZE);
      batches.push(api.listRunSummaries(testId, { ids: batch }, signal).then(({ items }) => {
        if (!signal.aborted) mergeRuns(items, startedAt);
      }));
    }
    const results = await Promise.allSettled(batches);
    const failed = results.find((result) => result.status === 'rejected');
    if (failed) throw failed.reason;
  }, [api, testId, mergeRuns]);

  const loadRelated = useCallback((ids: readonly string[], signal: AbortSignal) => {
    const missing = [...new Set(ids)].filter((id) => !currentEntries.current.has(id));
    return loadIds(missing, signal);
  }, [loadIds]);

  const discovered = useRef<{ testId: string; revision: number } | undefined>(undefined);
  useEffect(() => {
    let timer: ReturnType<typeof setTimeout> | undefined;
    let inFlight: AbortController | undefined;
    let discover = discovered.current?.testId !== testId || discovered.current.revision !== revision;
    const subscribed = workflowSequence !== undefined;

    function activeIds(includeSubscribed = false) {
      return [...currentEntries.current.values()].filter(({ run }) => isActiveRun(run) &&
        (includeSubscribed || !subscribed || run.editingSessionId !== editingSessionId)).map(({ run }) => run.id);
    }

    async function discoverActive(knownIds: Set<string>, signal: AbortSignal) {
      let after: string | undefined;
      do {
        const startedAt = ++sequence.current;
        const page = await api.listRunSummaries(testId, { after, active: true }, signal);
        signal.throwIfAborted();
        mergeRuns(page.items.filter((run) => !knownIds.has(run.id)), startedAt, true);
        after = page.nextAfter ?? undefined;
      } while (after !== undefined);
    }

    function schedule() {
      if (!document.hidden && timer === undefined && !inFlight && (discover || activeIds().length)) {
        timer = setTimeout(() => { timer = undefined; void poll(); }, 2_000);
      }
    }

    async function poll(includeSubscribed = false) {
      if (document.hidden || inFlight) return;
      const controller = new AbortController();
      inFlight = controller;
      const ids = activeIds(includeSubscribed || discover);
      const [statuses, active] = await Promise.allSettled([
        loadIds(ids, controller.signal),
        discover ? discoverActive(new Set(ids), controller.signal) : Promise.resolve(),
      ]);
      if (controller.signal.aborted) return;
      inFlight = undefined;
      discover = active.status === 'rejected' || statuses.status === 'rejected';
      discovered.current = discover ? undefined : { testId, revision };
      const failure = statuses.status === 'rejected' ? statuses : active.status === 'rejected' ? active : undefined;
      setPollError(failure ? t('test.couldNotUpdateTheStatusRetrying', { errorMessage: errorMessage(failure.reason) }) : undefined);
      schedule();
    }

    function stop() {
      clearTimeout(timer);
      timer = undefined;
      inFlight?.abort();
      inFlight = undefined;
    }

    function visibilityChanged() {
      stop();
      setVisible(!document.hidden);
      if (!document.hidden) {
        discover = true;
        void poll();
      }
    }

    schedulePoll.current = schedule;
    document.addEventListener('visibilitychange', visibilityChanged);
    if (!document.hidden) void poll(true);
    return () => {
      document.removeEventListener('visibilitychange', visibilityChanged);
      schedulePoll.current = undefined;
      stop();
    };
  }, [api, testId, revision, loadIds, mergeRuns, editingSessionId, workflowSequence]);

  const refreshFormal = useCallback(() => { refreshFormalPage(); refreshActive(); }, [refreshFormalPage]);
  const refreshEditing = useCallback(() => { refreshEditingPage(); refreshActive(); }, [refreshEditingPage]);
  const addRun = useCallback((run: Run) => { mergeRuns([run], ++sequence.current, true); }, [mergeRuns]);

  const allRuns = useMemo(() => [...entries.values()].map(({ run }) => run)
    .sort((a, b) => Date.parse(b.createdAt) - Date.parse(a.createdAt)), [entries]);
  const formalRuns = useMemo(() => selectHistoryRuns(allRuns, formalItems, entries, { scope: 'formal' }), [allRuns, entries, formalItems]);
  const editingRuns = useMemo(() => editingSessionId !== undefined || archived ? selectHistoryRuns(allRuns, editingItems, entries, editingScope) : [],
    [allRuns, entries, editingItems, editingScope, editingSessionId, archived]);
  return {
    formal: { ...formalPage, runs: formalRuns, refresh: refreshFormal },
    editing: { ...editingPage, runs: editingRuns, refresh: refreshEditing },
    allRuns, pollError, addRun, loadRelated, polling: visible && allRuns.some(isActiveRun),
  };
}

function selectHistoryRuns(runs: Run[], items: { id: string }[], entries: Map<string, RunEntry>, scope: RunHistoryScope) {
  const shown = new Set(items.map(({ id }) => id));
  return runs.filter((run) => (shown.has(run.id) || entries.get(run.id)?.pinned) && matchesRunHistoryScope(run, scope));
}
