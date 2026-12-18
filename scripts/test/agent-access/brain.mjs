// Scripted turns for the SIMULATED model. Skills are recognised by the packaged
// SKILL.md the Worker places in the system prompt; the user's own words decide the turn.
const origins = text => [...new Set((text.match(/https?:\/\/[0-9a-zA-Z.\-]+(?::\d+)?/g) || []))];
const userTexts = t => t.messages.filter(m => m.role === 'user' && typeof m.content === 'string' && !m.content.startsWith('Saved draft snapshot')).map(m => m.content);
const calls = t => t.messages.filter(m => m.role === 'assistant').flatMap(m => m.tool_calls || []);
const J = o => JSON.stringify(o);

export function spec(origin, title) {
  return `import { test, expect } from '@playwright/test';

test(${J(title)}, async ({ page }) => {
  await page.goto(${J(origin + '/')});
  await page.getByRole('button', { name: '加入購物車' }).click();
  await page.getByRole('button', { name: '增加一罐' }).click();
  await expect(page.getByTestId('quantity')).toHaveText('2');
  await expect(page.getByTestId('total')).toHaveText('NT$120');
});
`;
}

export function decide(t, state) {
  const sys = t.messages.find(m => m.role === 'system')?.content || '';
  const last = t.messages.filter(m => m.role === 'user').at(-1)?.content || '';
  if (t.tools.some(x => x.name === 'whippet_probe') && /whippet_probe/.test(last)) return { toolCalls: [{ name: 'whippet_probe', arguments: { ok: true } }], turn: 'probe-tool' };
  if (/Reply with the single word OK/.test(last)) return { text: 'OK', turn: 'probe-model' };

  const users = userTexts(t);
  if (/name: workspace-author/.test(sys)) {
    const latest = users.at(-1) || '';
    if (users.length < 2 && !/訪客/.test(latest)) {
      return { turn: 'ws-ask-scope', text: J({ message: '收到兩個站台。請問每個站要測訪客、登入後，還是兩者都要？', conversationSummary: '使用者提供晴日小舖正常站與錯價對照站，待確認測試範圍。' }) };
    }
    const sites = origins(users.join('\n'));
    const names = ['晴日小舖（正常）', '晴日小舖（錯價對照）'];
    return { turn: 'ws-propose', text: J({
      message: '已整理提案：兩站皆只測訪客流程，無需登入帳號。請確認後套用。',
      conversationSummary: '兩站皆為訪客購物車流程，不需登入。',
      proposal: { name: 'QA-W1 工作區 A', purpose: '驗證晴日小舖購物車合計', backgroundSummary: '晴日小舖：加入購物車後合計應為 NT$60 × 罐數。',
        targets: sites.map((origin, i) => ({ name: names[i] || '站台' + i, purpose: '訪客購物車', origin, testScope: 'guest' })),
        dependencies: [], excludedOrigins: [], exclusions: '', loginRoles: [], defaultTestUrl: '', timeoutMs: 60000, testAccounts: [] } }) };
  }
  if (/name: test-author/.test(sys)) {
    const site = origins(users.at(-1) || '')[0];
    const n = calls(t).length;
    const has = name => calls(t).some(c => c.function.name === name);
    if (!site) return { turn: 'ta-ask', text: J({ message: '請提供要測的站台網址。', conversationSummary: '待提供站台。' }) };
    if (!has('browser_navigate') && t.tools.some(x => x.name === 'browser_navigate')) return { turn: 'ta-nav', toolCalls: [{ name: 'browser_navigate', arguments: { url: site + '/' } }] };
    // The external MCP reference client is not offered update_draft: it submits the script in the final author.json instead.
    if (!t.tools.some(x => x.name === 'update_draft') && !has('update_draft')) return { turn: 'ta-external-final', text: J({ message: '已建立腳本：加入兩罐柳橙氣泡飲並檢查數量為 2、合計 NT$120。', script: spec(site, '晴日小舖：兩罐柳橙氣泡飲合計 NT$120'), requestValidation: false, conversationSummary: '建立兩罐合計 NT$120 的購物車測試。' }) };
    if (!has('update_draft')) return { turn: 'ta-draft', toolCalls: [{ name: 'update_draft', arguments: { script: spec(site, '晴日小舖：兩罐柳橙氣泡飲合計 NT$120'), message: '已建立腳本：加入兩罐柳橙氣泡飲並檢查數量為 2、合計 NT$120。' } }] };
    if (!has('request_validation') && t.tools.some(x => x.name === 'request_validation')) return { turn: 'ta-validate', toolCalls: [{ name: 'request_validation', arguments: {} }] };
    return { turn: 'ta-final', text: J({ message: '腳本已儲存並自我測試，已排入正式驗證。', conversationSummary: '建立兩罐合計 NT$120 的購物車測試。' }) };
  }
  if (/name: acceptance-summary/.test(sys)) {
    return { turn: 'summary', text: J({ message: '已整理驗收摘要。', name: '晴日小舖：兩罐合計', description: '驗證購物車兩罐合計為 NT$120\n\n### 測試範圍\n- 開啟晴日小舖，加入兩罐柳橙氣泡飲\n\n### 驗證結果\n- 數量為 2、合計為 NT$120\n\n### 限制\n- 僅涵蓋訪客流程', backgroundSummary: '晴日小舖訪客購物車，單價 NT$60。', suggestedTags: ['購物車'] }) };
  }
  return { text: J({ message: '（未編排的回合）' }), turn: 'default' };
}
