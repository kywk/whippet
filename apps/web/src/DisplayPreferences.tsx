import { useId, useSyncExternalStore } from 'react';

type ThemeChoice = 'system' | 'light' | 'dark';

declare global {
  interface Window {
    /** 由 public/theme.js 在畫面出現前建立，是主題狀態的唯一來源。 */
    dogstackTheme?: { readonly choice: ThemeChoice; readonly dark: boolean; set(value: ThemeChoice): void };
  }
}

const themes: [ThemeChoice, string][] = [['system', '系統'], ['light', '淺色'], ['dark', '深色']];

function subscribe(onChange: () => void) {
  window.addEventListener('dogstack:theme', onChange);
  return () => window.removeEventListener('dogstack:theme', onChange);
}

/** 顯示偏好，每列一項。側欄選單與登入頁共用。 */
export function DisplayPreferences() {
  const labelId = useId();
  const theme = useSyncExternalStore(subscribe, () => window.dogstackTheme?.choice ?? 'system');
  return <div className="ds-pref">
    <span id={labelId}>主題</span>
    <div className="ds-switch" role="group" aria-labelledby={labelId}>
      {themes.map(([value, label]) => <button key={value} type="button" className="ds-option" aria-pressed={theme === value}
        onClick={() => window.dogstackTheme?.set(value)}>{label}</button>)}
    </div>
  </div>;
}
