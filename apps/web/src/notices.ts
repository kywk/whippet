import { i18n } from './i18n';

/** 平台句子與產生它的代碼。message 為 Server 原文，代碼清單在 contracts/server-codes.json。 */
export interface ServerNotice { code: string; params?: Record<string, string | number>; message: string }

/** 依介面語言顯示 Server 句子。舊資料沒有代碼，或語言包沒有譯文時顯示原文。 */
export const sentence = (message: string, code?: string, params?: ServerNotice['params']): string =>
  code ? i18n.server(code, params, message) : message;

/** 內文夾有平台句子時逐句換成譯文，其餘文字（AI 回覆、使用者內容）逐字保留。 */
export function noticed(content: string, notices?: readonly ServerNotice[]): string {
  let result = '';
  let from = 0;
  for (const { code, params, message } of notices ?? []) {
    const at = content.indexOf(message, from);
    if (!message || at < 0) continue;
    const text = sentence(message, code, params);
    result += content.slice(from, at) + text;
    from = at + message.length;
    // 中文句末不留空白，換成以半形標點結尾的語言時補上。
    if (text !== message && /[.!?:]$/.test(text) && /^\S/.test(content.slice(from))) result += ' ';
  }
  return result + content.slice(from);
}
