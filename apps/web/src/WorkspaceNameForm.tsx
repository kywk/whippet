import { t } from './i18n';
import { useEffect, useId, useRef, useState } from 'react';
import { ApiError, errorMessage } from './api';
import { Notice } from './components';

export function WorkspaceNameForm({ action, initialName = '', disabled = false, onSave, onCancel, onAccessChanged }: {
  action: 'create' | 'rename';
  initialName?: string;
  disabled?: boolean;
  onSave: (name: string, signal: AbortSignal) => Promise<void>;
  onCancel: () => void;
  onAccessChanged: () => void;
}) {
  const nameId = useId();
  const [name, setName] = useState(initialName);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<{ message: string; checkList?: boolean }>();
  const request = useRef<AbortController | null>(null);
  useEffect(() => () => request.current?.abort(), []);

  const creating = action === 'create';
  const trimmedName = name.trim();
  const canSubmit = !disabled && !error?.checkList && (creating || Boolean(trimmedName && trimmedName !== initialName));

  async function submit() {
    if (!canSubmit || request.current) return;
    if (new TextEncoder().encode(trimmedName).length > 200) {
      setError({ message: t('settings.workspaceNamesAreLimitedTo200') });
      return;
    }
    const controller = new AbortController();
    request.current = controller;
    setBusy(true);
    setError(undefined);
    try { await onSave(trimmedName, controller.signal); }
    catch (cause) {
      if (controller.signal.aborted) return;
      const uncertainCreate = creating && cause instanceof ApiError && (cause.status === 0 || cause.status >= 500);
      setError({ message: `${errorMessage(cause)}${uncertainCreate ? t('settings.checkTheWorkspaceListForThe') : ''}`, checkList: uncertainCreate });
      if (cause instanceof ApiError && (cause.status === 401 || cause.status === 403)) onAccessChanged();
    } finally {
      request.current = null;
      if (!controller.signal.aborted) setBusy(false);
    }
  }

  return <form className="site-workspace-name-form" onSubmit={(event) => { event.preventDefault(); void submit(); }}>
    <div className="settings-field">
      <label htmlFor={nameId}>{t('settings.workspaceName', { value: creating ? t('settings.optional') : '' })}</label>
      <input id={nameId} className="text-input" value={name} onChange={(event) => { setName(event.target.value); setError(undefined); }}
        disabled={busy || error?.checkList} required={!creating} autoComplete="off" />
    </div>
    {error ? <Notice message={error.message} /> : null}
    <div className="action-row site-workspace-actions">
      <button type="submit" className="button primary" disabled={busy || !canSubmit}>
        {creating ? busy ? t('settings.creating') : t('common.createWorkspace') : busy ? t('common.saving') : t('settings.saveName')}
      </button>
      <button type="button" className="button secondary" disabled={busy} onClick={onCancel}>{t('common.cancel')}</button>
    </div>
  </form>;
}
