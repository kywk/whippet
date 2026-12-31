import { useId, useSyncExternalStore } from 'react';
import { Notice } from './components';
import { i18n, setLocale, t, useFailedLocale, useLocale } from './i18n';

type ThemeChoice = 'system' | 'light' | 'dark';

declare global {
  interface Window {
    /** 由 public/theme.js 在畫面出現前建立，是主題狀態的唯一來源。 */
    dogstackTheme?: { readonly choice: ThemeChoice; readonly dark: boolean; set(value: ThemeChoice): void };
  }
}

function subscribe(onChange: () => void) {
  window.addEventListener('dogstack:theme', onChange);
  return () => window.removeEventListener('dogstack:theme', onChange);
}

function Preference<Value extends string>({ label, options, value, onSelect }: {
  label: string; options: [Value, string, lang?: string][]; value: Value; onSelect: (value: Value) => void;
}) {
  const labelId = useId();
  return <div className="ds-pref">
    <span id={labelId}>{label}</span>
    <div className="ds-switch" role="group" aria-labelledby={labelId}>
      {options.map(([option, text, lang]) => <button key={option} type="button" className="ds-option" lang={lang} aria-pressed={value === option}
        onClick={() => onSelect(option)}>{text}</button>)}
    </div>
  </div>;
}

/** 語言包載入失敗時留在原語言，由使用者決定是否重試。 */
export function LocaleNotice() {
  const tag = useFailedLocale();
  if (!tag) return null;
  const name = i18n.locales.find(item => item.tag === tag)?.name ?? tag;
  return <div className="locale-notice"><Notice message={t('common.languageNotLoaded', { name })} retry={() => { void setLocale(tag); }} /></div>;
}

/** 顯示偏好，每列一項。側欄選單與登入頁共用。 */
export function DisplayPreferences() {
  const language = useLocale();
  const languageId = useId();
  const theme = useSyncExternalStore(subscribe, () => window.dogstackTheme?.choice ?? 'system');
  return <>
    <Preference label={t('common.theme')} value={theme} onSelect={value => window.dogstackTheme?.set(value)}
      options={[['system', t('common.system')], ['light', t('common.light')], ['dark', t('common.dark')]]} />
    {i18n.locales.length > 3 ? <div className="ds-pref">
      <label htmlFor={languageId}>{t('common.language')}</label>
      <select id={languageId} value={language} onChange={event => { void setLocale(event.target.value); }}>
        {i18n.locales.map(({ tag, name }) => <option key={tag} value={tag} lang={tag}>{name}</option>)}
      </select>
    </div> : <Preference label={t('common.language')} value={language} onSelect={value => { void setLocale(value); }}
      options={i18n.locales.map(({ tag, name }) => [tag, name, tag])} />}
  </>;
}
