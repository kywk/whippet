import '@agent-gateway/ui/styles.css';
import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { createHttpApi } from './api';
import { App } from './App';
import { localeReady } from './i18n';
import './styles.css';
import './dogstack.css';

const apiBase = import.meta.env.VITE_API_BASE_URL?.trim() || '/api';
const api = createHttpApi(apiBase);

void localeReady.then(() => createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <App api={api} apiBase={apiBase} />
  </StrictMode>,
));
