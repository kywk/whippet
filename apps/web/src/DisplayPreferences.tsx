import { useId, useSyncExternalStore } from 'react';
import { t, useLocale } from './i18n';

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

/** 顯示偏好，每列一項。側欄選單與登入頁共用。 */
export function DisplayPreferences() {
  const language = useLocale();
  const theme = useSyncExternalStore(subscribe, () => window.dogstackTheme?.choice ?? 'system');
  return <>
    <Preference label={t('common.theme')} value={theme} onSelect={value => window.dogstackTheme?.set(value)}
      options={[['system', t('common.system')], ['light', t('common.light')], ['dark', t('common.dark')]]} />
    <Preference label={t('common.language')} value={language} onSelect={value => window.dogstackLocale?.set(value)}
      options={[['zh-TW', '繁體中文', 'zh-Hant'], ['en', 'English', 'en']]} />
  </>;
}
