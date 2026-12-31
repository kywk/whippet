import { t } from './i18n';
import type { ModuleMetadata } from './types';

export const emptyModule = (slug: string): ModuleMetadata => ({ slug, moduleKind: 'step', exportName: '', signature: '', inputs: '', returns: '', preconditions: '', postconditions: '', harness: '' });
export function moduleProblem(module: ModuleMetadata, slug: string | undefined, script: string): string | undefined {
  if (!slug || module.slug !== slug) return t('editor.theOriginalModuleSlugIsMissing');
  if (!/^[A-Za-z_$][A-Za-z0-9_$]*$/.test(module.exportName)) return t('editor.enterAValidJavascriptIdentifierFor');
  if (!script.trim() || !module.harness.trim()) return t('editor.enterTheModuleSourceAndThe');
  if ([script, module.harness].some(value => new TextEncoder().encode(value).length > 2 * 1024 * 1024)) return t('editor.theModuleSourceAndHarnessAre');
}
export function ModuleFields({ value, disabled, onChange }: { value: ModuleMetadata; disabled: boolean; onChange: (value: ModuleMetadata) => void }) {
  const fields = [['exportName', t('editor.exportNameExportname')], ['signature', t('editor.functionSignature')], ['inputs', t('editor.inputParameters')], ['returns', t('editor.returnValue')], ['preconditions', t('editor.preconditions')], ['postconditions', t('editor.postconditions')], ['harness', t('editor.harnessPlaywrightValidationEntry')]] as const;
  return <fieldset className="module-fields" disabled={disabled}>
    <legend>{t('editor.moduleMetadataAndHarness')}</legend>
    <p className="inline-hint">{t('editor.slug')}<code>{value.slug || t('editor.notAvailableYet')}</code>{t('editor.cannotBeChangedAfterCreationThe', { slug: value.slug })}</p>
    <label className="field-label" htmlFor="module-kind">{t('editor.moduleType')}</label>
    <select id="module-kind" className="text-input" value={value.moduleKind} onChange={event => onChange({ ...value, moduleKind: event.target.value as ModuleMetadata['moduleKind'] })}>
      <option value="setup">setup</option><option value="step">step</option><option value="page">page</option>
    </select>
    {fields.map(([key, label]) => <div key={key}>
      <label className="field-label" htmlFor={`module-${key}`}>{label}</label>
      <textarea id={`module-${key}`} className={key === 'harness' ? 'script-editor' : 'module-text'} rows={key === 'harness' ? 12 : 2} value={value[key]} spellCheck={false} onChange={event => onChange({ ...value, [key]: event.target.value })} />
    </div>)}
    <p className="inline-hint">{t('editor.theseFieldsAreSentWithThe')}</p>
  </fieldset>;
}
