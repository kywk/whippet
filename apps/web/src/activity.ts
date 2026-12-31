import { t, useLocale } from './i18n';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { errorMessage } from './api';
import { isActiveRun, STATUS_LABELS } from './types';
import { publishedTrail, trailFromRuns } from './trail';
import type { Stage } from './trail';
import type { Test, WhippetApi, WorkspaceActivityChanges, WorkspaceActivitySnapshot, WorkspaceRunActivity } from './types';

export interface TestActivity {
  stages: Stage[];
  label: string;
  formalAt?: string;
  running: boolean;
  bad: boolean;
  unread: boolean;
  unreadAuthor?: string;
}

export interface BackgroundCompletion {
  id: string;
  testName: string;
  message: string;
}

const SEEN_KEY = 'whippet.seen.v1';
const AUTHOR_SEEN_KEY = 'whippet.author-seen.v1';
const POLL_MS = 3_000;

function readSeen(key: string): Record<string, string> {
  try {
    const saved: unknown = JSON.parse(localStorage.getItem(key) ?? '{}');
    return saved && typeof saved === 'object' && !Array.isArray(saved) ? saved as Record<string, string> : {};
  } catch { return {}; }
}

function useSeenSignatures(key: string, signatures: Record<string, string>, arrivals: Results, viewedId?: string) {
  const [seen, setSeen] = useState(() => readSeen(key));
  useEffect(() => {
    function remember() {
      const visible = !document.hidden;
      setSeen((current) => {
        let next = current;
        for (const [id, signature] of Object.entries(signatures)) {
          const viewed = id === viewedId && visible;
          if (!viewed && current[id] !== undefined) continue;
          const value = !viewed && arrivals[id] ? '' : signature;
          if (current[id] === value) continue;
          if (next === current) next = { ...current };
          next[id] = value;
        }
        return next;
      });
    }
    remember();
    document.addEventListener('visibilitychange', remember);
    return () => document.removeEventListener('visibilitychange', remember);
  }, [signatures, arrivals, viewedId]);
  useEffect(() => {
    try { localStorage.setItem(key, JSON.stringify(seen)); } catch { /* 儲存不可用時仍可在目前分頁追蹤未讀。 */ }
  }, [key, seen]);
  return seen;
}

const runSignature = (run?: WorkspaceRunActivity) => run ? `${run.id}:${run.status}` : '';
const resultTime = (run: WorkspaceRunActivity) => Date.parse(run.finishedAt ?? run.createdAt);

function backgroundRunMessage(kind: string, succeeded: boolean) {
  return succeeded ? t('shell.complete', { kind }) : t('shell.didNotSucceed', { kind });
}

function authorResultMessage(run: WorkspaceRunActivity) {
  if (run.authorPartial) return t('shell.aiPartlyFinishedWaitingToContinue');
  if (run.status !== 'succeeded') return t('shell.aiTask', { value: STATUS_LABELS[run.status] });
  if (run.authorMode === 'summary') return t('shell.aiSummaryDone');
  return run.authorRepliedOnly ? t('shell.aiReplied') : t('shell.aiFinished');
}

type Results = Record<string, WorkspaceRunActivity | undefined>;

interface ActivityState {
  runsByTest: Record<string, WorkspaceRunActivity[]>;
  results: Results;
  authorResults: Results;
  formalRevision: number;
}

interface ActivityCheckpoint {
  state: ActivityState;
  cursor?: string;
  snapshotAfter?: string;
  snapshotLoaded: boolean;
}

export type WorkspaceActivityCheckpoints = Map<string, ActivityCheckpoint>;
const emptyActivity: ActivityState = { runsByTest: {}, results: {}, authorResults: {}, formalRevision: 0 };

function applyActivityRows(current: ActivityState, page: WorkspaceActivitySnapshot | WorkspaceActivityChanges): ActivityState {
  if (!page.testIds.length) return current;
  const runsByTest = { ...current.runsByTest };
  for (const id of page.testIds) runsByTest[id] = [];
  for (const run of page.items) runsByTest[run.testId].push(run);
  if (!('completed' in page)) return { ...current, runsByTest };
  const formalRevision = current.formalRevision + Number(page.formalChanged);
  if (!page.completed.length) return { ...current, runsByTest, formalRevision };
  const results = { ...current.results };
  const authorResults = { ...current.authorResults };
  for (const completed of page.completed) {
    results[completed.testId] = completed;
    if (completed.kind === 'author') authorResults[completed.testId] = completed;
  }
  return { runsByTest, results, authorResults, formalRevision };
}

export function useActivity(api: WhippetApi, workspaceId: string, tests: Test[], viewing: { testId?: string; authorTestId?: string }, userId: string, enabled: boolean,
  checkpoints: WorkspaceActivityCheckpoints, notify: (batch: BackgroundCompletion[]) => void) {
  const { testId: selectedId, authorTestId: viewedAuthorId } = viewing;
  const [{ runsByTest, results, authorResults, formalRevision }, setActivity] = useState(() => checkpoints.get(workspaceId)?.state ?? emptyActivity);
  const [initializing, setInitializing] = useState(() => enabled && !checkpoints.get(workspaceId)?.snapshotLoaded);
  const [error, setError] = useState<string>();
  const [permission, setPermission] = useState<NotificationPermission | 'unsupported'>(typeof Notification === 'undefined' ? 'unsupported' : Notification.permission);
  const viewingRef = useRef(viewing); viewingRef.current = viewing;
  const notifyRef = useRef(notify); notifyRef.current = notify;

  useEffect(() => {
    if (!enabled) return;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let { state, cursor, snapshotAfter, snapshotLoaded } = checkpoints.get(workspaceId) ?? { state: emptyActivity, snapshotLoaded: false };
    const controller = new AbortController();
    const { signal } = controller;

    // Save every cursor for navigation/recovery, but avoid redrawing the
    // workspace once per network response during a fast initial page walk.
    let nextPaint = 0;
    function rememberPage(page: WorkspaceActivitySnapshot | WorkspaceActivityChanges) {
      state = applyActivityRows(state, page);
      checkpoints.set(workspaceId, { state, cursor, snapshotAfter, snapshotLoaded });
      if (snapshotLoaded || performance.now() >= nextPaint) {
        setActivity(state);
        nextPaint = performance.now() + 120;
      }
    }

    function announce(completed: WorkspaceActivityChanges['completed']) {
      const batch: BackgroundCompletion[] = [];
      const hidden = document.hidden;
      for (const run of completed) {
        const author = run.kind === 'author';
        const viewedId = author ? viewingRef.current.authorTestId : viewingRef.current.testId;
        if (!hidden && viewedId === run.testId) continue;
        const message = author ? authorResultMessage(run) : backgroundRunMessage(run.kind === 'validation' ? t('shell.draftValidation') : t('common.publishedRun'), run.status === 'succeeded');
        if (author) batch.push({ id: run.id, testName: run.testName, message });
        if ((!author || hidden) && typeof Notification !== 'undefined' && Notification.permission === 'granted') {
          try { new Notification(run.testName, { body: message, tag: run.id }); } catch { /* 通知失敗不影響任務。 */ }
        }
      }
      if (batch.length) notifyRef.current(batch);
    }

    async function tick() {
      timer = undefined;
      try {
        if (!snapshotLoaded) {
          do {
            const page = await api.getWorkspaceActivitySnapshot(workspaceId, snapshotAfter, signal);
            signal.throwIfAborted();
            cursor ??= page.cursor ?? undefined;
            snapshotAfter = page.nextAfter ?? undefined;
            snapshotLoaded = snapshotAfter === undefined;
            rememberPage(page);
          } while (snapshotAfter !== undefined);
          setInitializing(false);
        } else if (cursor) {
          let hasMore: boolean;
          do {
            const page = await api.getWorkspaceActivityChanges(workspaceId, cursor, signal);
            signal.throwIfAborted();
            cursor = page.cursor;
            hasMore = page.hasMore;
            rememberPage(page);
            announce(page.completed);
          } while (hasMore);
        }
        setError(undefined);
      } catch (cause) {
        if (!signal.aborted) {
          setActivity(state);
          setError(errorMessage(cause));
        }
      } finally {
        if (!signal.aborted) timer = setTimeout(tick, POLL_MS);
      }
    }

    function visibleAgain() {
      if (document.hidden || timer === undefined) return;
      clearTimeout(timer);
      void tick();
    }
    document.addEventListener('visibilitychange', visibleAgain);
    void tick();
    return () => {
      controller.abort();
      clearTimeout(timer);
      document.removeEventListener('visibilitychange', visibleAgain);
    };
  }, [api, workspaceId, enabled, checkpoints]);

  const { runKeys, authorKeys, authors } = useMemo(() => {
    const runKeys: Record<string, string> = {};
    const authorKeys: Record<string, string> = {};
    const authors: Results = {};
    for (const [id, runs] of Object.entries(runsByTest)) {
      let latest: WorkspaceRunActivity | undefined;
      let latestAuthor: WorkspaceRunActivity | undefined;
      for (const run of runs) {
        if (isActiveRun(run)) continue;
        if (!latest || resultTime(run) > resultTime(latest)) latest = run;
        if (run.kind === 'author' && (!latestAuthor || resultTime(run) > resultTime(latestAuthor))) latestAuthor = run;
      }
      runKeys[id] = runSignature(results[id] ?? latest);
      authors[id] = authorResults[id] ?? latestAuthor;
      authorKeys[id] = runSignature(authors[id]);
    }
    return { runKeys, authorKeys, authors };
  }, [runsByTest, results, authorResults]);
  const seen = useSeenSignatures(SEEN_KEY, runKeys, results, selectedId);
  const seenAuthors = useSeenSignatures(`${AUTHOR_SEEN_KEY}.${userId}`, authorKeys, authorResults, viewedAuthorId);

  const language = useLocale();
  const { activity, running, unread } = useMemo(() => {
    let runningCount = 0;
    let unreadCount = 0;
    const map: Record<string, TestActivity> = {};
    for (const test of tests) {
      const runs = runsByTest[test.id] ?? [];
      const session = test.activeEditingSession;
      let stages: Stage[]; let label: string; let formalAt: string | undefined; let bad = false;
      const running = runs.some(isActiveRun);
      if (session) {
        if (test.kind === 'usecase' && session.status !== 'discarding') {
          stages = [];
          const editingRunning = runs.some((run) => run.editingSessionId === session.id && isActiveRun(run));
          label = editingRunning ? t('shell.testInProgressViewTestPlan') : t('shell.viewTestPlan');
        } else {
          const trail = trailFromRuns(runs, { id: session.id, draftRevision: session.draftRevision });
          stages = trail.stages; bad = trail.failed;
          label = session.status === 'discarding' ? t('shell.discardingDraft') : t('shell.stepOf4', { headline: trail.headline, step: trail.step });
        }
      } else if (test.publishedVersionId) {
        const formal = runs.find((run) => run.kind === 'run');
        // The publication trail is complete even for a failed run. Show
        // the actual outcome and time instead of four green segments.
        stages = formal ? [] : publishedTrail();
        formalAt = formal?.createdAt;
        bad = Boolean(formal && ['failed', 'timed_out', 'interrupted'].includes(formal.status));
        label = formal ? t('shell.published2', { value: STATUS_LABELS[formal.status] }) : t('common.published');
      } else {
        stages = [];
        label = t('shell.editingNotStarted');
      }
      const sig = runKeys[test.id];
      const author = authors[test.id];
      const unreadAuthor = author && (seenAuthors[test.id] !== undefined || authorResults[test.id]) &&
        seenAuthors[test.id] !== authorKeys[test.id] && (test.id !== viewedAuthorId || document.hidden)
        ? authorResultMessage(author) : undefined;
      const unread = Boolean(sig) && (seen[test.id] !== undefined || Boolean(results[test.id])) &&
        seen[test.id] !== sig && (test.id !== selectedId || document.hidden);
      map[test.id] = { stages, label, formalAt, running, bad, unread: unread || Boolean(unreadAuthor), unreadAuthor };
      if (running) runningCount++;
      if (map[test.id].unread) unreadCount++;
    }
    return { activity: map, running: runningCount, unread: unreadCount };
  }, [tests, runsByTest, runKeys, authors, authorKeys, seen, seenAuthors, selectedId, viewedAuthorId, results, authorResults, language]);

  const enableNotifications = useCallback(async () => {
    if (typeof Notification === 'undefined') return;
    setPermission(await Notification.requestPermission());
  }, []);

  return { activity, running, unread, initializing, permission, enableNotifications, runsByTest, error, formalRevision };
}
