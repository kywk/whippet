import { t } from './i18n';
import { useEffect, useRef } from 'react';
import { ScriptIcon } from './icons';

export function ConfirmScriptEditDialog({ hasDraft, onCancel, onConfirm }: {
  hasDraft: boolean;
  onCancel: () => void;
  onConfirm: () => void;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const cancel = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    const dialog = ref.current;
    dialog?.showModal();
    cancel.current?.focus();
    return () => dialog?.close();
  }, []);

  function close(action: () => void) {
    ref.current?.close();
    action();
  }

  return <dialog ref={ref} className="script-edit-dialog" aria-labelledby="script-edit-title" aria-describedby="script-edit-description"
    onCancel={(event) => { event.preventDefault(); close(onCancel); }}>
    <div className="script-edit-heading">
      <span className="script-edit-icon"><ScriptIcon /></span>
      <h2 id="script-edit-title">{t('test.editThePublishedTestScript')}</h2>
    </div>
    <p id="script-edit-description">{hasDraft
      ? t('test.thisContinuesTheExistingDraftDescribe')
      : t('test.thisCreatesADraftFromThe')}</p>
    <p>{t('test.theDraftBecomesThePublishedVersion')}</p>
    <div className="action-row">
      <button ref={cancel} type="button" className="button secondary" onClick={() => close(onCancel)}>{t('common.cancel')}</button>
      <button type="button" className="button primary" onClick={() => close(onConfirm)}>{hasDraft ? t('test.continueEditing') : t('test.startEditing')}</button>
    </div>
  </dialog>;
}
