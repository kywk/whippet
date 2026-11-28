import { useEffect, useId, useRef, useState } from 'react';
import type { InputHTMLAttributes, ReactNode, TextareaHTMLAttributes } from 'react';
import { Button, Field, Loading, Notice } from '@agent-gateway/ui';
import { describeAdminError } from './api';

type Reader<T> = (signal: AbortSignal) => Promise<T>;
type Snapshot<T> = { read: Reader<T>; version: number; data?: T; error?: string };

export function useAdminRead<T>(read: Reader<T>, pollMs?: number) {
  const [snapshot, setSnapshot] = useState<Snapshot<T>>();
  const [version, setVersion] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout> | undefined;
    async function refresh() {
      try {
        const data = await read(controller.signal);
        if (!controller.signal.aborted) setSnapshot({ read, version, data });
      } catch (error) {
        if (!controller.signal.aborted) setSnapshot(previous => ({
          read, version, data: previous?.read === read ? previous.data : undefined, error: describeAdminError(error),
        }));
      }
      if (!controller.signal.aborted && pollMs !== undefined) timer = setTimeout(refresh, pollMs);
    }
    void refresh();
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [read, version, pollMs]);

  const current = snapshot?.read === read ? snapshot : undefined;
  return {
    data: current?.data,
    error: current?.version === version ? current.error : undefined,
    loading: current?.version !== version,
    reload: () => setVersion(value => value + 1),
    replace: (data: T) => setSnapshot({ read, version, data }),
  };
}

export function ReadFeedback({ resource, label }: {
  resource: { loading: boolean; data?: unknown; error?: string; reload: () => void }; label: string;
}) {
  if (resource.error) return <Notice message={resource.error} retry={resource.reload} />;
  return resource.loading && !resource.data ? <Loading text={`正在載入${label}…`} /> : null;
}

export function useAdminAction() {
  const lock = useRef(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function run(action: () => Promise<void>) {
    if (lock.current) return;
    lock.current = true;
    setBusy(true);
    setError(undefined);
    try {
      await action();
    } catch (cause) {
      setError(describeAdminError(cause));
    } finally {
      lock.current = false;
      setBusy(false);
    }
  }
  return { busy, error, run };
}

export function Panel({ title, actions, flush, children }: {
  title: string; actions?: ReactNode; flush?: boolean; children: ReactNode;
}) {
  const id = useId();
  return <section className="ag-panel" aria-labelledby={id}>
    <header className="ag-panel-header"><h2 id={id}>{title}</h2>{actions}</header>
    {flush ? children : <div className="ag-panel-body">{children}</div>}
  </section>;
}

export function AdminForm({ title, submit, children, onSave, onCancel, success, className }: {
  title: string; submit: string; children: ReactNode;
  onSave: (data: FormData, element: HTMLFormElement) => Promise<void>;
  onCancel?: () => void; success?: string; className?: string;
}) {
  const id = useId();
  const { busy, error, run } = useAdminAction();
  return <form method="post" className={`ag-stack admin-form${className ? ` ${className}` : ''}`} aria-labelledby={id}
    onSubmit={event => {
      event.preventDefault();
      const form = event.currentTarget;
      const values = new FormData(form);
      void run(() => onSave(values, form));
    }}>
    <h3 id={id}>{title}</h3>
    {error ? <Notice message={error} /> : null}
    <fieldset className="ag-stack admin-fields" disabled={busy} aria-labelledby={id}>
      {children}
      <div className="ag-actions">
        <Button type="submit" variant="primary">{busy ? '送出中…' : submit}</Button>
        {onCancel ? <Button onClick={onCancel}>取消</Button> : null}
      </div>
    </fieldset>
    {success ? <p className="admin-success" role="status">{success}</p> : null}
  </form>;
}

export function TextField({ label, hint, required, ...props }: InputHTMLAttributes<HTMLInputElement> & {
  label: string; hint?: string;
}) {
  return <Field label={label} hint={hint} required={required}>{control => <input {...control} {...props} />}</Field>;
}

export function TextAreaField({ label, hint, required, ...props }: TextareaHTMLAttributes<HTMLTextAreaElement> & {
  label: string; hint?: string;
}) {
  return <Field label={label} hint={hint} required={required}>{control => <textarea {...control} {...props} />}</Field>;
}

export const identifier = {
  pattern: '[A-Za-z0-9][A-Za-z0-9._:\\-]{0,127}',
  maxLength: 128,
  autoCapitalize: 'none',
  spellCheck: false,
};
export const idHint = '使用英數開頭，可含英數、點、底線、冒號及連字號。';

export function field(data: FormData, name: string) {
  return String(data.get(name) ?? '');
}

export function ids(data: FormData, name: string) {
  return [...new Set(field(data, name).split(/[\s,]+/).filter(Boolean))];
}

const timestamp = new Intl.DateTimeFormat('zh-TW', { dateStyle: 'short', timeStyle: 'medium' });
export function DateTime({ value }: { value?: string | null }) {
  const parsed = value ? Date.parse(value) : Number.NaN;
  return Number.isNaN(parsed) ? <span className="ag-hint">—</span> : <time dateTime={value ?? undefined}>{timestamp.format(parsed)}</time>;
}

export function IdentifierList({ values }: { values: string[] }) {
  return values?.length ? <ul className="admin-identifiers">{values.map(value => <li key={value}><code>{value}</code></li>)}</ul> : <span className="ag-hint">—</span>;
}

export function OneTimeToken({ title, token, onDismiss }: { title: string; token: string; onDismiss: () => void }) {
  const heading = useRef<HTMLHeadingElement>(null);
  const [feedback, setFeedback] = useState('');
  useEffect(() => { heading.current?.focus(); }, [token]);
  async function copy() {
    try {
      await navigator.clipboard.writeText(token);
      setFeedback('已複製。');
    } catch {
      setFeedback('瀏覽器無法寫入剪貼簿，請選取並手動複製。');
    }
  }
  return <section className="admin-token ag-stack">
    <h3 ref={heading} tabIndex={-1}>{title}</h3>
    <p>此憑證只顯示一次。請複製到部署環境的機密設定。</p>
    <code className="admin-token-value">{token}</code>
    <div className="ag-actions"><Button compact onClick={() => { void copy(); }}>複製憑證</Button><Button compact onClick={onDismiss}>關閉憑證</Button></div>
    {feedback ? <p role="status">{feedback}</p> : null}
  </section>;
}
