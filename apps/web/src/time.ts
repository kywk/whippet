import { locale, t, type Locale } from './i18n';

const seconds = { hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23' } as const;
const minutes = { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' } as const;
// 英文月份用縮寫，避免月日順序混淆。兩種語言都用 24 小時制與瀏覽器時區。
const formatters = {
  'zh-TW': {
    dateTime: new Intl.DateTimeFormat('zh-TW', { year: 'numeric', month: '2-digit', day: '2-digit', ...seconds }),
    minute: new Intl.DateTimeFormat('zh-TW', { dateStyle: 'short', timeStyle: 'short', hourCycle: 'h23' }),
    compact: new Intl.DateTimeFormat('zh-TW', { month: 'numeric', day: 'numeric', ...minutes }),
    clock: new Intl.DateTimeFormat('zh-TW', seconds),
  },
  en: {
    dateTime: new Intl.DateTimeFormat('en-US', { year: 'numeric', month: 'short', day: 'numeric', ...seconds }),
    minute: new Intl.DateTimeFormat('en-US', { year: 'numeric', month: 'short', day: 'numeric', ...minutes }),
    compact: new Intl.DateTimeFormat('en-US', { month: 'short', day: 'numeric', ...minutes }),
    clock: new Intl.DateTimeFormat('en-US', seconds),
  },
} satisfies Record<Locale, Record<string, Intl.DateTimeFormat>>;

function format(kind: keyof typeof formatters.en, value: string | undefined, fallback: string): string {
  const time = value ? Date.parse(value) : NaN;
  return Number.isNaN(time) ? fallback : formatters[locale()][kind].format(time);
}

/** 紀錄與版本：完整日期及秒數。 */
export const formatDate = (value: string): string => format('dateTime', value, t('common.unknownTime'));
/** 跨年份的列表：日期及分鐘。 */
export const formatMinute = (value: string): string => format('minute', value, t('common.unknownTime'));
/** 側欄清單：省略年份與秒數。 */
export const formatShortDate = (value?: string): string => format('compact', value, '');
/** 同一回合的站點時間。 */
export const formatClock = (value?: string): string => format('clock', value, '');
/** 依介面語言分組的數字。 */
export const formatNumber = (value: number, maximumFractionDigits?: number): string => value.toLocaleString(locale(), { maximumFractionDigits });
