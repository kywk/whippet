import { useSyncExternalStore } from 'react';
import * as zh from './zh';

export type Locale = 'zh-TW' | 'en';

declare global {
  interface Window {
    /** 由 public/theme.js 在畫面出現前建立，是介面語言的唯一來源。 */
    dogstackLocale?: { readonly value: Locale; set(value: Locale): void };
  }
}

type Catalog = typeof zh;
type Section = keyof Catalog;
export type MessageKey = { [S in Section]: `${S}.${keyof Catalog[S] & string}` }[Section];
type Params = Record<string, string | number | null | undefined>;

// 繁體中文隨主程式載入，英文在需要時才載入。
let english: Record<Section, Record<string, string>> | undefined;
let current: Locale = 'zh-TW';
const listeners = new Set<() => void>();
const plural = new Intl.PluralRules('en');

async function follow() {
  const next = window.dogstackLocale?.value ?? 'zh-TW';
  if (next === 'en') english ??= await import('./en');
  // 載入期間可能又切換過，以最新選擇為準。
  if (next !== (window.dogstackLocale?.value ?? 'zh-TW') || next === current) return;
  current = next;
  listeners.forEach(notify => notify());
}

/** 首次畫面前等待，避免先閃過另一種語言。載入失敗時沿用繁體中文。 */
export const localeReady: Promise<void> = typeof document === 'undefined' ? Promise.resolve() : follow().catch(() => undefined);
if (typeof document !== 'undefined') window.addEventListener('dogstack:locale', () => { void follow().catch(() => undefined); });

/** 目前畫面實際使用的語言。 */
export const locale = (): Locale => current;

function subscribe(notify: () => void) {
  listeners.add(notify);
  return () => { listeners.delete(notify); };
}

/** App 根層訂閱後整棵重繪；以 memo 隔開的元件與依賴譯文的 useMemo 需自行訂閱。 */
export const useLocale = (): Locale => useSyncExternalStore(subscribe, locale);

/**
 * 取得介面文字。`{name}` 代入參數，`{count|item|items}` 依數量選英文單複數。
 * 只在畫面或事件執行時呼叫，不可在模組載入時存成常數。
 */
export function t(key: MessageKey, params?: Params): string {
  const [section, name] = key.split('.') as [Section, string];
  const source = zh[section] as Record<string, string>;
  const text = (current === 'en' ? english?.[section][name] : undefined) ?? source[name];
  return params ? text.replace(/\{(\w+)(?:\|([^|}]*)\|([^}]*))?\}/g, (_, param: string, one?: string, other?: string) => {
    const value = params[param];
    if (one === undefined) return String(value ?? '');
    return (plural.select(Number(String(value).replaceAll(',', ''))) === 'one' ? one : other) ?? '';
  }) : text;
}
