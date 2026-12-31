import { t } from './i18n';
import { useEffect, useRef, useState } from 'react';
import { errorMessage } from './api';
import { editableStage, parseStageEditor } from './plan';
import type { Plan, PlanStageInput } from './types';

interface Props {
  plan: Plan; index: number; disabled: boolean;
  onSubmit: (stageId: string, input: { planRevision: number; confirmed: true; stages: PlanStageInput[] }) => Promise<void>;
  onClose: () => void;
}
export function StageSplitForm({ plan, index, disabled, onSubmit, onClose }: Props) {
  // Polling never rewrites this editor's CAS or content.
  const [snapshot] = useState(() => ({ revision: plan.revision, stage: plan.stages[index]!, prior: plan.stages.slice(0, index).map(s => s.id) }));
  const [text, setText] = useState(() => {
    const source = editableStage(snapshot.stage), module = source.module!;
    return JSON.stringify([
      { ...source, id: `${source.id.slice(0, 53)}-part-1`, title: t('plan.firstPart', { title: source.title }), bind: undefined, module: { ...module, slug: `${module.slug.slice(0, 53)}-part-1` } },
      { ...source, title: t('plan.completion', { title: source.title }), module: { ...module, slug: `${module.slug.slice(0, 53)}-part-2` } },
    ], null, 2);
  });
  const [confirmed, setConfirmed] = useState(false);
  useEffect(() => { if (disabled) setConfirmed(false); }, [disabled]);
  const [error, setError] = useState<string>();
  const [saving, setSaving] = useState(false);
  const errorRef = useRef<HTMLParagraphElement>(null);
  const locked = useRef(false);
  async function submit() {
    if (disabled || locked.current || !confirmed) return;
    locked.current = true; setSaving(true); setError(undefined);
    try {
      const children = parseStageEditor(text, snapshot.prior);
      const last = children.at(-1)!;
      if (children.length !== 2 || children.some(s => s.action !== 'create') || last.id !== snapshot.stage.id || (last.bind ?? '') !== (snapshot.stage.bind ?? '')) throw new Error(t('plan.twoNewStagesAreNeededThe'));
      await onSubmit(snapshot.stage.id, { planRevision: snapshot.revision, confirmed: true, stages: children });
    } catch (cause) { setError(errorMessage(cause)); requestAnimationFrame(() => errorRef.current?.focus()); }
    finally { locked.current = false; setSaving(false); }
  }
  return <section className="plan-editor" aria-label={t('plan.splitStage')}>
    <h4>{t('plan.split', { title: snapshot.stage.title })}</h4>
    <p>{t('plan.keepTheEarlierResultsAndSplit')}</p>
    <p>{t('plan.thePartsShareTheOriginalStages')}</p>
    {error ? <p role="alert" tabIndex={-1} ref={errorRef}>{t('plan.checkYourInputAndTheLatest', { error })}</p> : null}
    <label className="platform-field">{t('plan.subStageJson')}<textarea rows={14} value={text} disabled={disabled || saving} onChange={event => { setText(event.target.value); setConfirmed(false); }} /></label>
    <p className="muted">{t('plan.editingBasePlanRTheOriginal', { revision: snapshot.revision })}</p>
    <label className="checkbox-label"><input type="checkbox" checked={confirmed} disabled={disabled || saving} onChange={event => setConfirmed(event.target.checked)} />{t('plan.iReviewedHowTheResponsibilitiesArguments')}</label>
    <div className="action-row"><button className="button primary" disabled={disabled || saving || !confirmed} onClick={() => void submit()}>{saving ? t('plan.saving') : t('plan.saveSplitAndKeepProgress')}</button><button className="button secondary" disabled={saving} onClick={onClose}>{t('plan.cancelEditing')}</button></div>
  </section>;
}
