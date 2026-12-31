import { t } from './i18n';
import { useEffect, useRef, useState } from 'react';
import { createLiveOfferHistory, createLiveSession } from './live';
import type { LiveMode, LiveState } from './live';
import { isActiveRun } from './types';
import type { Run } from './types';
import { runKindLabel } from './components';

export type LiveTarget = { kind: 'run'; run: Run } | { kind: 'session'; sessionId: string; leaseId: string };

export function LiveViewer({ target, apiBase }: { target: LiveTarget; apiBase: string }) {
  const [enabled, setEnabled] = useState(true);
  const [revision, setRevision] = useState(0);
  const [state, setState] = useState<LiveState>({ phase: 'connecting', mode: 'webrtc' });
  const video = useRef<HTMLVideoElement>(null);
  const image = useRef<HTMLImageElement>(null);
  const session = useRef<ReturnType<typeof createLiveSession> | null>(null);
  const preferredMode = useRef<LiveMode>('webrtc');
  const offerHistory = useRef<ReturnType<typeof createLiveOfferHistory> | null>(null);
  if (!offerHistory.current) offerHistory.current = createLiveOfferHistory();
  const runRef = useRef<Run | undefined>(target.kind === 'run' ? target.run : undefined);
  runRef.current = target.kind === 'run' ? target.run : undefined;
  const runId = target.kind === 'run' ? target.run.id : undefined;
  const sessionId = target.kind === 'session' ? target.sessionId : undefined;
  const leaseId = target.kind === 'session' ? target.leaseId : undefined;
  const active = target.kind === 'session' || isActiveRun(target.run);

  useEffect(() => {
    if (!active || !enabled) {
      setState({ phase: active ? 'idle' : 'ended', mode: preferredMode.current, reason: active ? t('live.liveViewStoppedTheBrowserLease') : t('live.theRunHasEndedAndLive') });
      return;
    }
    if (!video.current || !image.current) return;
    const controller = createLiveSession({
      runId, browserSession: sessionId && leaseId ? { sessionId, leaseId } : undefined,
      apiBase, video: video.current, image: image.current, initialMode: preferredMode.current,
      waitingForAttempt: () => Boolean(runRef.current && ['queued', 'dispatched'].includes(runRef.current.status)),
      onChange(next) { preferredMode.current = next.mode; setState(next); },
      offerHistory: offerHistory.current!,
    });
    session.current = controller;
    return () => { controller.close(); if (session.current === controller) session.current = null; };
  }, [runId, sessionId, leaseId, apiBase, active, enabled, revision]);

  const label = state.sensitivePaused ? t('live.pausedForSensitiveInput') : state.phase === 'streaming' ? state.mode === 'webrtc' ? t('live.liveWebrtc') : t('live.liveJpegFallback')
    : ({ idle: t('live.liveViewStopped'), connecting: t('live.connectingToLiveView'), waiting: t('live.waitingForThePicture'), reconnecting: t('live.reconnectingToLiveView'), paused: t('live.liveViewPaused'), ended: t('live.liveViewEnded'), unavailable: t('live.liveViewUnavailable'), error: t('live.liveViewConnectionFailed') } as const)[state.phase];
  const controlsAvailable = enabled && active && !['ended', 'unavailable', 'error', 'paused'].includes(state.phase);
  function reconnect() { setEnabled(true); setRevision((value) => value + 1); }

  return <>
    <p className="live-run">{target.kind === 'run' ? <>{runKindLabel(target.run)} · Run <span className="identifier">{target.run.id}</span></> : <>{t('live.browserSession')}<span className="identifier">{target.sessionId.slice(0, 8)}</span></>}</p>
    <div className="live-status" role="status" aria-label={t('live.liveViewConnectionStatus')} data-testid="live-status"><strong>{label}</strong>{state.reason ? <p>{state.reason}</p> : null}</div>
    <div className="live-media" data-transport={state.mode}>
      <video ref={video} autoPlay muted playsInline aria-label={t('live.webrtcLiveViewReadOnly')} data-testid="live-video" hidden={state.mode !== 'webrtc' || state.phase === 'paused' || !enabled || !active} />
      <img ref={image} alt={t('live.jpegFallbackLiveViewReadOnly')} data-testid="live-jpeg" hidden={state.mode !== 'jpeg' || state.phase === 'paused' || !enabled || !active} />
      {state.phase !== 'streaming' ? <p className="live-placeholder">{label}</p> : null}
    </div>
    <div className="action-row">
      <button className="button secondary" disabled={!active || state.sensitivePaused} onClick={reconnect}>{t('live.reconnect')}</button>
      <button className="button secondary" disabled={!controlsAvailable || state.mode === 'jpeg'} onClick={() => session.current?.switchMode('jpeg')}>{t('live.switchToJpegFallback')}</button>
      <button className="button secondary" disabled={!controlsAvailable || state.mode === 'webrtc'} onClick={() => session.current?.switchMode('webrtc')}>{t('live.tryWebrtc')}</button>
      {state.needsPlay ? <button className="button primary" disabled={!controlsAvailable} onClick={() => session.current?.play()}>{t('live.playLiveView')}</button> : null}
      <button className="button quiet" disabled={!enabled || !active} onClick={() => setEnabled(false)}>{t('live.stopLiveView')}</button>
    </div>
    <p className="inline-hint">{target.kind === 'run' ? t('live.viewOnlyWithoutKeyboardOrMouse') : t('live.viewOnlyWithoutKeyboardOrMouse2')}</p>
  </>;
}
