import { i18n, t } from './i18n';

const seconds = { hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23' } as const;
const minutes = { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' } as const;
// 年份在前的語言用數字日期，其他語言用月份縮寫，避免月日順序混淆。都用 24 小時制與瀏覽器時區。
const numeric = {
  dateTime: { year: 'numeric', month: '2-digit', day: '2-digit', ...seconds },
  minute: { dateStyle: 'short', timeStyle: 'short', hourCycle: 'h23' },
  compact: { month: 'numeric', day: 'numeric', ...minutes },
  clock: seconds,
} satisfies Record<string, Intl.DateTimeFormatOptions>;
const named = {
  dateTime: { year: 'numeric', month: 'short', day: 'numeric', ...seconds },
  minute: { year: 'numeric', month: 'short', day: 'numeric', ...minutes },
  compact: { month: 'short', day: 'numeric', ...minutes },
  clock: seconds,
} satisfies Record<keyof typeof numeric, Intl.DateTimeFormatOptions>;

const yearFirst = new Map<string, boolean>();
function styles() {
  let first = yearFirst.get(i18n.locale);
  if (first === undefined) {
    first = new Intl.DateTimeFormat(i18n.locale).formatToParts(0)[0]?.type === 'year';
    yearFirst.set(i18n.locale, first);
  }
  return first ? numeric : named;
}

function format(kind: keyof typeof numeric, value: string | undefined, fallback: string): string {
  const time = value ? Date.parse(value) : NaN;
  return Number.isNaN(time) ? fallback : i18n.date(time, styles()[kind]);
}

/** 紀錄與版本：完整日期及秒數。 */
export const formatDate = (value: string): string => format('dateTime', value, t('common.unknownTime'));
/** 跨年份的列表：日期及分鐘。 */
export const formatMinute = (value: string): string => format('minute', value, t('common.unknownTime'));
/** 側欄清單：省略年份與秒數。 */
export const formatShortDate = (value?: string): string => format('compact', value, '');
/** 同一回合的站點時間。 */
export const formatClock = (value?: string): string => format('clock', value, '');
/** 依介面語言分組的數字。句子裡的數字由語言包的 `{name, number}` 處理。 */
export const formatNumber = (value: number, maximumFractionDigits?: number): string => i18n.number(value, { maximumFractionDigits });
