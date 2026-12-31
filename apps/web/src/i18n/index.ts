import { useSyncExternalStore } from 'react';
import admin from '../locales/zh-TW/admin.json';
import agents from '../locales/zh-TW/agents.json';
import api from '../locales/zh-TW/api.json';
import common from '../locales/zh-TW/common.json';
import editor from '../locales/zh-TW/editor.json';
import live from '../locales/zh-TW/live.json';
import plan from '../locales/zh-TW/plan.json';
import review from '../locales/zh-TW/review.json';
import settings from '../locales/zh-TW/settings.json';
import shell from '../locales/zh-TW/shell.json';
import test from '../locales/zh-TW/test.json';
import manifest from '../locales/manifest.json';
import { createI18n, type KeysOf, type Pack } from './dogstack-i18n.js';

declare global {
  interface Window {
    /** 由 public/theme.js 在畫面出現前建立，是介面語言的唯一來源。 */
    dogstackLocale?: { readonly value: string; readonly locales: string[]; set(value: string): void };
  }
}

// 預設語言隨主程式載入，其他語言在選用時才下載。以 fetch 取得，失敗後可重試。
const bundled = { admin, agents, api, common, editor, live, plan, review, settings, shell, test };
export type { Params } from './dogstack-i18n.js';
export type MessageKey = KeysOf<typeof bundled>;
const files = import.meta.glob<string>(['../locales/*/*.json', '!../locales/zh-TW/*.json'], { eager: true, query: '?url', import: 'default' });

async function load(tag: string): Promise<Pack> {
  const prefix = `../locales/${tag}/`;
  return Object.fromEntries(await Promise.all(Object.entries(files).filter(([path]) => path.startsWith(prefix)).map(async ([path, url]) => {
    const response = await fetch(url);
    if (!response.ok) throw new Error(`HTTP ${response.status}`);
    return [path.slice(prefix.length, -'.json'.length), await response.json()] as const;
  })));
}

export const i18n = createI18n<MessageKey>({ manifest, load, initial: { tag: manifest.default, pack: bundled } });

/** 只在畫面或事件執行時呼叫，不可在模組載入時存成常數。 */
export const t = i18n.t;

/** Server 會自動命名的項目：Server 語言交給它處理，其他語言由畫面送出該語言的預設名稱。 */
export const defaultName = (name: string): string | undefined => i18n.locale === manifest.source ? undefined : name;

/** App 根層訂閱後整棵重繪；以 memo 隔開的元件與依賴譯文的 useMemo 需自行訂閱。 */
export const useLocale = (): string => useSyncExternalStore(i18n.subscribe, () => i18n.locale);

// 載入失敗的語言。畫面留在原語言，由 LocaleNotice 提示並重試。
let failed: string | undefined;
const watchers = new Set<() => void>();
function setFailed(tag: string | undefined) {
  failed = tag;
  watchers.forEach(notify => notify());
}
i18n.onError = () => {
  setFailed(window.dogstackLocale?.value);
  document.documentElement.lang = i18n.locale;
};

export async function setLocale(tag: string): Promise<void> {
  try {
    await i18n.set(tag);
    setFailed(undefined);
  } catch { setFailed(tag); }
}

export const useFailedLocale = (): string | undefined => useSyncExternalStore(
  notify => { watchers.add(notify); return () => { watchers.delete(notify); }; }, () => failed);
