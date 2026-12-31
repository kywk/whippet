import '@agent-gateway/ui/styles.css';
import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { createHttpApi } from './api';
import { App } from './App';
import { i18n } from './i18n';
import './styles.css';
import './dogstack.css';

const apiBase = import.meta.env.VITE_API_BASE_URL?.trim() || '/api';
const api = createHttpApi(apiBase);

void i18n.start().then(() => createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <App api={api} apiBase={apiBase} />
  </StrictMode>,
));
