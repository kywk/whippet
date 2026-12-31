import { t } from './i18n';
import { createContext, useCallback, useContext, useEffect, useRef, useState } from 'react';
import type { EditingSession, Version } from './types';
import type { MessageProgress } from './api';

export const EditorContext = createContext<{
  session: EditingSession;
  release?: Version;
  published: (version: Version) => void;
} | null>(null);

// Scoped to the signed-in view. Never persist message bodies in browser storage.
export const ConversationInputs = createContext<Map<string, string> | null>(null);

export function useConversationInput(key: string) {
  const inputs = useContext(ConversationInputs);
  const [value, setValue] = useState(() => inputs?.get(key) ?? '');
  const update = useCallback((text: string) => {
    if (text) inputs?.set(key, text);
    else inputs?.delete(key);
    setValue(text);
  }, [inputs, key]);
  return [value, update] as const;
}

// Recovery can be querying a stored key before a cancellable receipt exists.
export function receiptPending(progress?: MessageProgress) {
  return Boolean(progress?.cancel || progress?.pending);
}

// The API exposes only the latest receipt. Keep completed notices for this
// mounted conversation, never the transient classification updates.
export function ReceiptHistory({ progress }: { progress?: MessageProgress }) {
  const [notices, setNotices] = useState<string[]>([]);
  useEffect(() => {
    const text = progress?.text;
    if (!text || receiptPending(progress)) return;
    setNotices(items => items.includes(text) ? items : [...items, text]);
  }, [progress]);
  const previous = notices.filter(text => text !== progress?.text);
  return previous.length ? <details className="artifact artifact-body">
    <summary>{t('editor.earlierClarificationsAndReceipts', { count: previous.length })}</summary>
    {previous.map(text => <p key={text}>{text}</p>)}
  </details> : null;
}

export function MessageReceipt({ progress, sending }: { progress?: MessageProgress; sending: boolean }) {
  const lock = useRef(false);
  const [busy, setBusy] = useState(false);
  async function cancel() {
    if (!progress?.cancel || lock.current) return;
    lock.current = true;
    setBusy(true);
    try { await progress.cancel(); }
    finally { lock.current = false; setBusy(false); }
  }
  return <div role="status" className="message-receipt">
    {progress?.text || (sending ? t('editor.checkingWhetherItWasReceived') : '')}
    {progress?.cancel && <button className="button secondary compact" type="button" disabled={busy} onClick={cancel}>{busy ? t('editor.canceling') : t('editor.cancelMessage')}</button>}
  </div>;
}
