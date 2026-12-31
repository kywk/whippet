import { t } from './i18n';
import { useCallback, useEffect, useRef, useState } from 'react';
import { ApiError, errorMessage } from './api';
import type { ConversationPage, ConversationPageMessage, SimilarTestSuggestion, WhippetApi } from './types';

type Transcript = Omit<ConversationPage, 'nextCursor'> & { before: string | null };
type LoadRelatedRuns = (ids: readonly string[], signal: AbortSignal) => Promise<void>;

function relatedRunIds(messages: ConversationPageMessage[]) {
  const ids = new Set<string>();
  let lastRunId: string | undefined;
  for (const message of messages) {
    if (message.runId) {
      lastRunId = message.runId;
      if (message.hasProposedScript && message.appliedRevision === undefined) ids.add(message.runId);
    }
    if (message.validationRunId) ids.add(message.validationRunId);
  }
  return { ids, lastRunId };
}

export function useConversationPages(api: WhippetApi, testId: string, sessionId: string, visible: boolean, loadRelatedRuns: LoadRelatedRuns) {
  const [conversation, setConversation] = useState<Transcript>();
  const [loadingOlder, setLoadingOlder] = useState(false);
  const [olderError, setOlderError] = useState<string>();
  const snapshot = useRef<Transcript | undefined>(undefined);
  const latestRead = useRef<{ controller: AbortController; result: Promise<Transcript>; dirty: boolean } | undefined>(undefined);
  const olderRead = useRef<AbortController | undefined>(undefined);

  const update = useCallback((next: Transcript) => {
    snapshot.current = next;
    setConversation(next);
    return next;
  }, []);

  const abortLatest = useCallback(() => {
    latestRead.current?.controller.abort();
    latestRead.current = undefined;
  }, []);

  useEffect(() => () => {
    abortLatest();
    olderRead.current?.abort();
  }, [api, testId, sessionId, visible, abortLatest]);

  const fetchConversation = useCallback((invalidate = false) => {
    if (latestRead.current) {
      if (invalidate) latestRead.current.dirty = true;
      return latestRead.current.result;
    }
    const controller = new AbortController();
    const { signal } = controller;
    async function drain() {
      let value = await readLatest();
      while (latestRead.current?.controller === controller && latestRead.current.dirty) {
        latestRead.current.dirty = false;
        value = await readLatest();
      }
      return value;
    }
    const result = drain().finally(() => {
      if (latestRead.current?.controller === controller) latestRead.current = undefined;
    });
    latestRead.current = { controller, result, dirty: false };
    return result;

    async function readLatest() {
      const previous = snapshot.current;
      const cursor = previous ? { direction: 'after' as const, sequence: previous.messages.at(-1)?.sequence ?? '0' } : undefined;
      let page = await api.getConversationPage(testId, sessionId, cursor, signal);
      const conversationId = previous?.id ?? page.id;
      const messages = [...page.messages];
      while (cursor && page.nextCursor !== null && page.id === conversationId) {
        signal.throwIfAborted();
        page = await api.getConversationPage(testId, sessionId, { direction: 'after', sequence: page.nextCursor }, signal);
        messages.push(...page.messages);
      }
      signal.throwIfAborted();
      if (page.id !== conversationId) throw new ApiError(t('editor.theConversationChangedOpenTheEditing'), 'INVALID_RESPONSE');
      const { ids, lastRunId } = relatedRunIds(messages);
      if (lastRunId) ids.add(lastRunId);
      if (page.activeRunId) ids.add(page.activeRunId);
      if (ids.size) await loadRelatedRuns([...ids], signal);
      signal.throwIfAborted();
      const current = snapshot.current;
      const similar = page.similarTest;
      if (current && messages.length === 0 && current.activeRunId === page.activeRunId &&
          current.similarTest?.id === similar?.id && current.similarTest?.name === similar?.name) return current;
      const { nextCursor, ...metadata } = page;
      return update({
        ...metadata,
        before: current ? current.before : nextCursor,
        messages: current ? (messages.length ? [...current.messages, ...messages] : current.messages) : messages,
      });
    }
  }, [api, testId, sessionId, loadRelatedRuns, update]);

  async function loadOlder() {
    const previous = snapshot.current;
    if (!visible || !previous?.before || olderRead.current) return;
    const controller = new AbortController();
    olderRead.current = controller;
    const { signal } = controller;
    setLoadingOlder(true);
    setOlderError(undefined);
    try {
      const page = await api.getConversationPage(testId, sessionId, { direction: 'before', sequence: previous.before }, signal);
      signal.throwIfAborted();
      if (page.id !== previous.id) throw new ApiError(t('editor.theEarlierMessagesBelongToA'), 'INVALID_RESPONSE');
      const { ids } = relatedRunIds(page.messages);
      if (ids.size) await loadRelatedRuns([...ids], signal);
      const current = snapshot.current;
      if (!signal.aborted && current?.id === page.id && current.before === previous.before) {
        update({ ...current, before: page.nextCursor, messages: [...page.messages, ...current.messages] });
      }
    } catch (cause) {
      if (!signal.aborted) setOlderError(errorMessage(cause));
    } finally {
      olderRead.current = undefined;
      setLoadingOlder(false);
    }
  }

  function setSimilarTest(conversationId: string, similarTest: SimilarTestSuggestion | undefined) {
    abortLatest();
    const current = snapshot.current;
    if (current?.id === conversationId) update({ ...current, similarTest });
  }

  return { conversation, fetchConversation, abortLatest, loadOlder, loadingOlder, olderError, setSimilarTest };
}
