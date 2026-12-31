import { t } from './i18n';
import { lazy, useId, useLayoutEffect, useRef } from 'react';
import { SurfaceBoundary } from './components';
import type { LiveTarget } from './LiveViewer';
import type { Run } from './types';

const LiveViewer = lazy(() => import('./LiveViewer').then(({ LiveViewer }) => ({ default: LiveViewer })));

export function LiveView({ run, apiBase, onClose, revealInChat }: { run: Run; apiBase: string; onClose: () => void; revealInChat?: boolean }) {
  return <LivePanel target={{ kind: 'run', run }} apiBase={apiBase} onClose={onClose} revealInChat={revealInChat} />;
}

export function SessionLiveView({ sessionId, leaseId, apiBase, onClose }: { sessionId: string; leaseId: string; apiBase: string; onClose: () => void }) {
  return <LivePanel target={{ kind: 'session', sessionId, leaseId }} apiBase={apiBase} onClose={onClose} />;
}

function LivePanel({ target, apiBase, onClose, revealInChat }: { target: LiveTarget; apiBase: string; onClose: () => void; revealInChat?: boolean }) {
  const titleId = useId();
  const panel = useRef<HTMLElement>(null);
  useLayoutEffect(() => {
    if (revealInChat) {
      panel.current?.scrollIntoView({ block: 'start' });
      panel.current?.focus({ preventScroll: true });
    }
  }, [revealInChat]);

  return <section ref={panel} className="live-panel" aria-labelledby={titleId} tabIndex={revealInChat ? -1 : undefined}>
    <div className="section-heading"><h3 id={titleId}>{t('live.liveViewReadOnly')}</h3><button className="button quiet compact" onClick={onClose}>{t('live.closeLiveView')}</button></div>
    <SurfaceBoundary loadingText={t('live.openingLiveView')}>
      <LiveViewer target={target} apiBase={apiBase} />
    </SurfaceBoundary>
  </section>;
}
