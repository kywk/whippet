const seconds = { hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23' } as const;
const dateTime = new Intl.DateTimeFormat('zh-TW', { year: 'numeric', month: '2-digit', day: '2-digit', ...seconds });
const minute = new Intl.DateTimeFormat('zh-TW', { dateStyle: 'short', timeStyle: 'short', hourCycle: 'h23' });
const compact = new Intl.DateTimeFormat('zh-TW', { month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit', hourCycle: 'h23' });
const clock = new Intl.DateTimeFormat('zh-TW', seconds);

function format(formatter: Intl.DateTimeFormat, value: string | undefined, fallback: string): string {
  const time = value ? Date.parse(value) : NaN;
  return Number.isNaN(time) ? fallback : formatter.format(time);
}

/** 紀錄與版本：完整日期及秒數。 */
export const formatDate = (value: string): string => format(dateTime, value, '時間未知');
/** 跨年份的列表：日期及分鐘。 */
export const formatMinute = (value: string): string => format(minute, value, '時間未知');
/** 側欄清單：省略年份與秒數。 */
export const formatShortDate = (value?: string): string => format(compact, value, '');
/** 同一回合的站點時間。 */
export const formatClock = (value?: string): string => format(clock, value, '');
