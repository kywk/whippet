import { t } from './i18n';
import { useEffect, useRef, useState } from 'react';
import { errorMessage } from './api';
import { Notice } from './components';
import type { Test, WhippetApi } from './types';

export function ArchiveTestDialog({ api, test, activeEditing, onCancel, onArchived }: {
  api: WhippetApi; test: Test; activeEditing: boolean; onCancel: () => void; onArchived: (test: Test) => void;
}) {
  const dialogRef = useRef<HTMLDialogElement>(null);
  const request = useRef<AbortController | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  useEffect(() => {
    const dialog = dialogRef.current;
    dialog?.showModal();
    return () => { request.current?.abort(); dialog?.close(); };
  }, []);

  async function archive() {
    if (activeEditing || request.current) return;
    const controller = new AbortController();
    request.current = controller;
    setBusy(true);
    setError(undefined);
    try {
      await api.archiveTest(test.id, controller.signal);
      if (!controller.signal.aborted) onArchived(test);
    } catch (cause) {
      if (!controller.signal.aborted) setError(errorMessage(cause));
    } finally {
      request.current = null;
      if (!controller.signal.aborted) setBusy(false);
    }
  }

  return <dialog ref={dialogRef} className="script-edit-dialog" aria-labelledby="archive-dialog-title" aria-describedby="archive-dialog-description"
    onCancel={(event) => { event.preventDefault(); if (!busy) onCancel(); }}>
    <h2 id="archive-dialog-title">{t('test.archive', { name: test.name })}</h2>
    <p id="archive-dialog-description">{activeEditing ? t('test.publishOrDiscardTheDraftBefore') : t('test.afterArchivingVersionsAndReportsStay')}</p>
    {error ? <Notice message={error} /> : null}
    <div className="action-row">
      <button type="button" className="button secondary" disabled={busy} onClick={onCancel}>{t('common.cancel')}</button>
      {!activeEditing ? <button type="button" className="button danger-button" disabled={busy} onClick={() => { void archive(); }}>{busy ? t('test.archiving') : t('test.archiveTest')}</button> : null}
    </div>
  </dialog>;
}
