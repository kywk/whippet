import { t } from './i18n';
import { useEffect, useRef } from 'react';
import { Notice } from './components';
import type { EditingSession } from './types';

export function DiscardSessionDialog({ session, replacing, deletesTest, busy, error, onCancel, onConfirm }: {
  session: EditingSession; replacing: boolean; deletesTest: boolean; busy: boolean; error?: string; onCancel: () => void; onConfirm: () => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const cancelButton = useRef<HTMLButtonElement>(null);
  const removal = deletesTest ? t('test.deleteTest') : t('test.discardDraft');
  const title = replacing ? t('test.andAddATest', { removal }) : deletesTest ? t('test.deleteThisTest') : t('test.discardThisEdit');
  const confirmLabel = replacing ? t('test.andAdd', { value: deletesTest ? t('test.delete') : t('test.discard') }) : t('test.removalFormat', { removal });
  useEffect(() => {
    const element = dialog.current;
    element?.showModal();
    if (replacing || deletesTest) cancelButton.current?.focus();
    return () => element?.close();
  }, [replacing, deletesTest]);
  return <dialog ref={dialog} className="discard-dialog" aria-labelledby="discard-title" onCancel={(event) => { if (busy) event.preventDefault(); else onCancel(); }}>
    <h2 id="discard-title">{title}</h2>
    {replacing ? <p>{t('test.theRequestBehindThisSuggestionBecomes')}</p> : null}
    <p>{deletesTest ? t('test.thisTestHasNotBeenPublished') : t('test.thisDiscardsThisEditAndIts')}</p>
    <p>{t('test.tasksInProgressAreCanceledFirst')}</p>
    <p className="inline-hint">{t('test.draftVersion', { value: session.draft?.revision ?? t('common.unknown') })}</p>
    {error ? <Notice message={error} /> : null}
    <div className="action-row"><button className="button danger-button" disabled={busy || session.status !== 'active' || !session.draft} onClick={onConfirm}>{busy ? t('test.submitting') : confirmLabel}</button><button ref={cancelButton} className="button secondary" disabled={busy} onClick={() => { dialog.current?.close(); onCancel(); }}>{t('test.keepDraft')}</button></div>
  </dialog>;
}
