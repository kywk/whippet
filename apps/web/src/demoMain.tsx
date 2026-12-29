import '@agent-gateway/ui/styles.css';
import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { App } from './App';
import { createDemoApi } from './demoApi';
import './styles.css';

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
      affectedCapabilities: [],
    }));
    return new Response(JSON.stringify({ items }), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    });
  }
  return originalFetch(input, init);
};

const api = createDemoApi();

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <App api={api} apiBase="/api" />
  </StrictMode>,
);
