import { useEffect, useId, useRef, useState } from 'react';
import type { AnchorHTMLAttributes, ReactNode, RefObject } from 'react';
import type { AiManagementRoute } from './access';
import { siteManagementHref } from './access';
import { ApiError } from './api';
import type { AiProvider } from './aiSupervisorTypes';
import type { AgentRuntimeEngine, WorkspaceDetail } from './types';
import { Notice } from './components';

export type AiNavigate = (route: AiManagementRoute) => void;
export type AiWorkspaceDirectory = { data?: WorkspaceDetail[]; loading: boolean; error?: string; retry: () => void };

export const engineLabels: Record<AgentRuntimeEngine, string> = { builtin: '內建', vercel: 'Vercel', pi: 'Pi' };
export const providerLabels: Record<AiProvider, string> = { opencode: 'OpenCode', 'openai-responses': 'OpenAI Responses' };
export function AiLink({ route, onNavigate, children, ...props }: Omit<AnchorHTMLAttributes<HTMLAnchorElement>, 'href' | 'onClick'> & {
  route: AiManagementRoute; onNavigate: AiNavigate;
}) {
  return <a {...props} href={siteManagementHref({ page: 'ai', route })} onClick={(event) => {
    if (event.button !== 0 || event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return;
    event.preventDefault();
    onNavigate(route);
  }}>{children}</a>;
}

export function AiHeading({ title, actions }: { title: ReactNode; actions?: ReactNode }) {
  const ref = useRef<HTMLHeadingElement>(null);
  useEffect(() => { ref.current?.focus(); }, []);
  return <header className="ai-heading"><h2 ref={ref} tabIndex={-1}>{title}</h2>{actions ? <div className="action-row ai-actions">{actions}</div> : null}</header>;
}

export { collectAiPages, useAiRefresh, useAiMutation } from "./managementHooks";

export function outcomeUncertain(cause: unknown): boolean {
  return cause instanceof ApiError && !['INSECURE_TRANSPORT', 'secrets_unavailable', 'disabled'].includes(cause.code) &&
    (cause.status === 0 || cause.status >= 500 || cause.code === 'INVALID_RESPONSE');
}

export function AiDialog({ title, text, busy, error, onClose, children }: {
  title: string; text: string; busy: boolean; error?: string; onClose: () => void; children: ReactNode;
}) {
  const titleId = useId();
  const textId = useId();
  const dialog = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const element = dialog.current;
    element?.showModal();
    element?.querySelector<HTMLButtonElement>('[data-dialog-cancel]')?.focus();
    return () => element?.close();
  }, []);
  return <dialog ref={dialog} className="script-edit-dialog ai-dialog" aria-labelledby={titleId} aria-describedby={textId}
    onCancel={(event) => { event.preventDefault(); if (!busy) onClose(); }}>
    <h2 id={titleId}>{title}</h2><p id={textId}>{text}</p>
    {error ? <Notice message={error} /> : null}
    {children}
  </dialog>;
}

export function AiKeyInput({ inputRef, disabled, label = '模型 API Key' }: {
  inputRef: RefObject<HTMLInputElement | null>; disabled: boolean; label?: string;
}) {
  const id = useId();
  return <div className="settings-field">
    <label htmlFor={id}>{label}</label>
    <input ref={inputRef} id={id} className="text-input" type="password" autoComplete="off" spellCheck={false} autoCapitalize="none" maxLength={4096} required disabled={disabled} />
  </div>;
}

export function validAiKey(value: string): boolean { return value.length > 0 && value.length <= 4096 && !/[^!-~]/.test(value); }

export function AiOneTimeToken({ token, onClear, reissueHint }: { token?: string; onClear?: () => void; reissueHint: string }) {
  const [note, setNote] = useState('');
  const field = useRef<HTMLInputElement>(null);
  const id = useId();

  useEffect(() => {
    if (!token || !onClear) return;
    function clearBeforeLeaving() {
      if (field.current) field.current.value = '';
      onClear?.();
    }
    window.addEventListener('pagehide', clearBeforeLeaving);
    return () => window.removeEventListener('pagehide', clearBeforeLeaving);
  }, [token, onClear]);

  async function copy() {
    if (!token) return;
    try {
      await navigator.clipboard.writeText(token);
      onClear?.();
      setNote('已複製 Token，明文已從此頁清除。');
    } catch {
      field.current?.focus();
      field.current?.select();
      setNote('無法使用剪貼簿，請手動複製選取的 Token。');
    }
  }

  return <>
    {token ? <>
      <p>Token 明文只在這次核發時顯示。{reissueHint}</p>
      <div className="settings-field"><label htmlFor={id}>一次性接入 Token</label><input ref={field} id={id} className="text-input identifier" autoComplete="off" spellCheck={false} readOnly value={token} /></div>
      <div className="action-row ai-actions">
        <button type="button" className="button primary" onClick={() => { void copy(); }}>複製 Token</button>
        <button type="button" className="button secondary" onClick={() => { onClear?.(); setNote('已清除 Token 明文。'); }}>清除明文</button>
      </div>
    </> : note ? null : <p>此回應沒有 Token 明文。{reissueHint}</p>}
    <p className="access-note" role="status">{note}</p>
  </>;
}
