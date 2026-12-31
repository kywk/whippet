import '@agent-gateway/ui/styles.css';
import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { App } from './App';
import { createDemoApi } from './demoApi';
import { i18n } from './i18n';
import './styles.css';
import './dogstack.css';

// Intercept direct demo fetches (e.g. AdminHealth / synthetic report HTML) so there are zero 404 console errors.
const originalFetch = window.fetch.bind(window);
window.fetch = async (input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
  const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url;
  if (url.includes('/admin/health')) {
    const now = new Date().toISOString();
    const components = ['server', 'db', 'flyway', 'storage', 'vault', 'manager', 'capacity', 'worker', 'site'];
    const items = components.map((component) => ({
      component,
      status: 'healthy',
      checkedAt: now,
      reasonCode: 'ok',
      action: '正常運作（合成展示環境）',
      actionCode: 'health_no_action',
      affectedCapabilities: [],
    }));
    return new Response(JSON.stringify({ items }), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    });
  }
  return originalFetch(input, init);
};

// Only the website preview starts in a disposable QA session.
const params = new URLSearchParams(location.search);
const preview = window.self !== window.top && params.has('preview');
const root = document.getElementById('root')!;
if (preview && params.get('test') === 'test-checkout') {
  // Resume the synthetic checkout draft through TestBrowser's normal history contract.
  history.replaceState({
    ...history.state,
    whippet: { userId: 'dev-qa', workspaceId: 'ws-shop', testId: 'test-checkout', sessionId: 'sess-checkout-3' },
  }, '');

  // Keep the editor's initial autofocus from scrolling the outer page past its tabs.
  root.inert = true;
  const ready = new MutationObserver(() => {
    if (root.querySelector('#author-message')) requestAnimationFrame(() => requestAnimationFrame(enablePreview));
  });
  function enablePreview() {
    ready.disconnect();
    root.inert = false;
    clearTimeout(fallback);
  }
  const fallback = setTimeout(enablePreview, 3000);
  ready.observe(root, { childList: true, subtree: true });
}
const api = createDemoApi(preview);

void i18n.start().then(() => createRoot(root).render(
  <StrictMode>
    <App api={api} apiBase="/api" />
  </StrictMode>,
));
