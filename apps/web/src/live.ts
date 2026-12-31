import { t } from './i18n';

export type LiveMode = 'webrtc' | 'jpeg';
export type LivePhase = 'idle' | 'connecting' | 'waiting' | 'streaming' | 'reconnecting' | 'paused' | 'ended' | 'unavailable' | 'error';

export interface LiveState {
  phase: LivePhase;
  mode: LiveMode;
  reason?: string;
  viewerId?: string;
  needsPlay?: boolean;
  retryAttempt?: number;
  sensitivePaused?: boolean;
}

export interface LiveOfferHistory {
  seenIds: Set<string>;
}

export function createLiveOfferHistory(): LiveOfferHistory {
  return { seenIds: new Set() };
}

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i;

interface Options {
  runId?: string;
  browserSession?: { sessionId: string; leaseId: string };
  apiBase: string;
  video: HTMLVideoElement;
  image: HTMLImageElement;
  initialMode: LiveMode;
  waitingForAttempt: () => boolean;
  onChange: (state: LiveState) => void;
  offerHistory?: LiveOfferHistory;
}

export function liveSocketUrl(apiBase: string, runId: string, pageUrl: string): string {
  return sameOriginLiveSocketUrl(apiBase, `/runs/${encodeURIComponent(runId)}/live`, pageUrl);
}

export function sessionLiveSocketUrl(apiBase: string, sessionId: string, leaseId: string, pageUrl: string): string {
  if (!UUID.test(sessionId) || !UUID.test(leaseId)) throw new Error(t('live.theBrowserSessionIdHasAn'));
  return sameOriginLiveSocketUrl(apiBase, `/browser-sessions/${encodeURIComponent(sessionId)}/leases/${encodeURIComponent(leaseId)}/live`, pageUrl);
}

function sameOriginLiveSocketUrl(apiBase: string, path: string, pageUrl: string): string {
  const page = new URL(pageUrl);
  const url = new URL(`${apiBase.replace(/\/+$/, '')}${path}`, page);
  if (!['http:', 'https:'].includes(url.protocol) || url.origin !== page.origin) {
    throw new Error(t('live.liveViewNeedsAnApiOn'));
  }
  url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:';
  return url.href;
}

function parseIceServers(value: unknown): RTCIceServer[] {
  if (!Array.isArray(value)) throw new Error(t('live.theIceSettingsHaveAnInvalid'));
  return value.map((item: unknown) => {
    if (!item || typeof item !== 'object') throw new Error(t('live.theIceSettingsHaveAnInvalid'));
    const server = item as Record<string, unknown>;
    if (!(typeof server.urls === 'string' || (Array.isArray(server.urls) && server.urls.every((url: unknown) => typeof url === 'string')))) throw new Error(t('live.theIceSettingsHaveAnInvalid'));
    if ((server.username != null && typeof server.username !== 'string') || (server.credential != null && typeof server.credential !== 'string')) throw new Error(t('live.theIceSettingsHaveAnInvalid'));
    return { urls: server.urls as string | string[], username: server.username as string | undefined, credential: server.credential as string | undefined };
  });
}

function waitForIce(peer: RTCPeerConnection, signal: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    const finish = () => { cleanup(); resolve(); };
    const abort = () => { cleanup(); reject(new DOMException(t('live.negotiationStopped'), 'AbortError')); };
    const changed = () => { if (peer.iceGatheringState === 'complete') finish(); };
    const timer = setTimeout(finish, 8_000);
    function cleanup() { clearTimeout(timer); peer.removeEventListener('icegatheringstatechange', changed); signal.removeEventListener('abort', abort); }
    peer.addEventListener('icegatheringstatechange', changed);
    signal.addEventListener('abort', abort, { once: true });
    if (signal.aborted) abort();
    else changed();
  });
}

// 一個 controller 只屬於一個被使用者選定的 Run 或 browser session；不操作其生命週期。
export function createLiveSession(options: Options) {
  const { video, image } = options;
  const offerHistory = options.offerHistory ?? createLiveOfferHistory();
  let disposed = false;
  let halted = false;
  let suspended = document.hidden;
  let mode = options.initialMode;
  let state: LiveState = { phase: 'connecting', mode };
  let socket: WebSocket | undefined;
  let peer: RTCPeerConnection | undefined;
  let media: MediaStream | undefined;
  let negotiation: AbortController | undefined;
  let sensitivePaused = false;
  let resumeOfferAllowed = false;
  let resumeOfferId: string | undefined;
  let resumeEpochId: string | undefined;
  const seenResumeIds = new Set<string>();
  let viewerId: string | undefined;
  let mediaEpoch = 0;
  let activeOffer: string | undefined;
  let generation = 0;
  let iceServers: RTCIceServer[] = [];
  let ready = false;
  let imageUrl: string | undefined;
  let videoFrameHandle: number | undefined;
  let retryCount = 0;
  let lastPong = 0;
  let lastFrameAt = 0;
  let reconnectTimer: ReturnType<typeof setTimeout> | undefined;
  let connectTimer: ReturnType<typeof setTimeout> | undefined;
  let fallbackTimer: ReturnType<typeof setTimeout> | undefined;
  let heartbeat: ReturnType<typeof setInterval> | undefined;

  function emit(phase: LivePhase, reason?: string, extra: Partial<LiveState> = {}) {
    state = { ...state, phase, mode, reason, ...extra, sensitivePaused };
    if (!disposed) options.onChange(state);
  }

  function clearVideo() {
    mediaEpoch += 1; activeOffer = undefined;
    negotiation?.abort(); negotiation = undefined;
    if (videoFrameHandle !== undefined && typeof video.cancelVideoFrameCallback === 'function') video.cancelVideoFrameCallback(videoFrameHandle);
    videoFrameHandle = undefined;
    video.onplaying = null; video.onloadeddata = null; video.onwaiting = null; video.onstalled = null;
    if (peer) {
      peer.ontrack = null; peer.onconnectionstatechange = null;
      peer.close(); peer = undefined;
    }
    media?.getTracks().forEach((track) => track.stop()); media = undefined;
    video.pause(); video.srcObject = null; video.removeAttribute('src'); video.load();
  }

  function clearImage() {
    image.onload = null; image.onerror = null; image.removeAttribute('src');
    if (imageUrl) URL.revokeObjectURL(imageUrl);
    imageUrl = undefined;
  }

  function releaseConnection() {
    generation += 1;
    clearTimeout(connectTimer); clearTimeout(fallbackTimer); clearInterval(heartbeat);
    connectTimer = undefined; fallbackTimer = undefined; heartbeat = undefined;
    clearVideo(); clearImage();
    ready = false; viewerId = undefined; resumeOfferAllowed = false; resumeOfferId = undefined; resumeEpochId = undefined; lastFrameAt = 0;
    if (socket) {
      const previous = socket; socket = undefined;
      previous.onopen = null; previous.onmessage = null; previous.onclose = null; previous.onerror = null;
      try { previous.close(1000, 'viewer detached'); } catch { /* 仍由 Server 租約回收。 */ }
    }
  }

  function send(message: unknown): boolean {
    if (socket?.readyState !== WebSocket.OPEN) return false;
    try { socket.send(JSON.stringify(message)); return true; }
    catch { return false; }
  }

  function retryConnection(reason: string, waiting = false) {
    if (disposed || suspended || sensitivePaused) return;
    clearTimeout(reconnectTimer); releaseConnection();
    if (waiting || options.waitingForAttempt()) {
      emit('waiting', t('live.waitingForARunNodeOr'), { viewerId: undefined, needsPlay: false });
      reconnectTimer = setTimeout(connect, 3_000);
      return;
    }
    if (retryCount >= 3) { finish('error', t('live.theAutomaticReconnectLimitWasReached', { reason })); return; }
    retryCount += 1;
    emit('reconnecting', reason, { viewerId: undefined, needsPlay: false, retryAttempt: retryCount });
    reconnectTimer = setTimeout(connect, Math.min(2 ** retryCount * 1_000, 8_000));
  }

  function finish(phase: 'ended' | 'unavailable' | 'error', reason: string) {
    halted = true;
    sensitivePaused = false; resumeOfferAllowed = false; resumeOfferId = undefined; resumeEpochId = undefined;
    clearTimeout(reconnectTimer); releaseConnection();
    emit(phase, reason, { viewerId: undefined, needsPlay: false });
  }

  function startFallbackClock() {
    if (sensitivePaused || disposed || suspended || halted || fallbackTimer !== undefined || mode !== 'webrtc') return;
    fallbackTimer = setTimeout(() => {
      fallbackTimer = undefined;
      switchMode('jpeg', t('live.noPlayableVideoWithin20Seconds'));
    }, 20_000);
  }

  function switchMode(next: LiveMode, reason?: string, allowWhilePaused = false) {
    if (disposed || halted || (sensitivePaused && !allowWhilePaused) || mode === next) return;
    mode = next;
    clearTimeout(fallbackTimer); fallbackTimer = undefined;
    clearVideo(); clearImage(); lastFrameAt = 0;
    emit(sensitivePaused ? 'paused' : 'waiting', reason || (mode === 'jpeg' ? t('live.switchedToJpegFallbackWaitingFor') : t('live.renegotiatingWebrtcWaitingForAPlayable')), { needsPlay: false });
    if (ready && !send({ type: 'mode', mode })) { retryConnection(t('live.couldNotSendTheVideoMode')); return; }
    if (ready && mode === 'webrtc') startFallbackClock();
  }

  function playableVideo(currentPeer: RTCPeerConnection) {
    if (disposed || suspended || sensitivePaused || peer !== currentPeer || mode !== 'webrtc') return false;
    const playable = video.readyState >= HTMLMediaElement.HAVE_CURRENT_DATA && video.videoWidth > 0 && video.videoHeight > 0 && !video.paused && Boolean(media?.getVideoTracks().some((track) => track.readyState === 'live'));
    if (!playable) return false;
    lastFrameAt = Date.now(); retryCount = 0;
    video.hidden = false;
    clearTimeout(fallbackTimer); fallbackTimer = undefined;
    if (state.phase !== 'streaming' || state.needsPlay) emit('streaming', undefined, { needsPlay: false, retryAttempt: 0 });
    return true;
  }

  function pauseSensitive() {
    sensitivePaused = true; resumeOfferAllowed = false; resumeOfferId = undefined; resumeEpochId = undefined;
    clearTimeout(reconnectTimer); clearTimeout(connectTimer); clearTimeout(fallbackTimer);
    reconnectTimer = undefined; connectTimer = undefined; fallbackTimer = undefined;
    clearVideo(); clearImage(); lastFrameAt = 0;
    video.hidden = true; image.hidden = true;
    emit('paused', t('live.thePictureIsClearedDuringSensitive'), { needsPlay: false });
  }

  async function acceptOffer(sdp: string, offerId: string, currentGeneration: number) {
    if (mode !== 'webrtc' || !ready || sensitivePaused || disposed || suspended || halted) return;
    clearVideo();
    const controller = new AbortController(); negotiation = controller;
    const epoch = mediaEpoch;
    const offerKey = offerId.toLowerCase(); activeOffer = offerKey;
    emit('waiting', t('live.negotiatingANewWebrtcPictureWaiting'), { needsPlay: false });
    let currentPeer: RTCPeerConnection | undefined;
    const valid = () => !disposed && !suspended && !halted && !sensitivePaused && !controller.signal.aborted && negotiation === controller && generation === currentGeneration && mediaEpoch === epoch && activeOffer === offerKey && peer === currentPeer && mode === 'webrtc' && ready;
    try {
      if (typeof RTCPeerConnection === 'undefined') { switchMode('jpeg', t('live.thisBrowserCannotUseWebrtcSwitched')); return; }
      const nextPeer = new RTCPeerConnection({ iceServers }); currentPeer = nextPeer; peer = nextPeer;
      nextPeer.onconnectionstatechange = () => {
        if (!valid()) return;
        if (nextPeer.connectionState === 'failed') switchMode('jpeg', t('live.theWebrtcConnectionFailedSwitchedTo'));
        else if (nextPeer.connectionState === 'disconnected') { emit('waiting', t('live.theWebrtcConnectionWasInterruptedWaiting')); startFallbackClock(); }
      };
      nextPeer.ontrack = (event) => {
        if (!valid()) { event.track.stop(); return; }
        if (event.track.kind !== 'video') { event.track.stop(); return; }
        if (!media) media = new MediaStream();
        media.addTrack(event.track); video.srcObject = media;
        const confirmFrame = () => {
          if (!valid()) return;
          playableVideo(nextPeer);
          if (typeof video.requestVideoFrameCallback === 'function') videoFrameHandle = video.requestVideoFrameCallback(confirmFrame);
        };
        if (videoFrameHandle !== undefined && typeof video.cancelVideoFrameCallback === 'function') video.cancelVideoFrameCallback(videoFrameHandle);
        if (typeof video.requestVideoFrameCallback === 'function') videoFrameHandle = video.requestVideoFrameCallback(confirmFrame);
        video.onplaying = () => { if (valid() && typeof video.requestVideoFrameCallback !== 'function') playableVideo(nextPeer); };
        video.onloadeddata = video.onplaying;
        video.onwaiting = () => { if (valid()) { emit('waiting', t('live.waitingForAPlayableWebrtcFrame')); startFallbackClock(); } };
        video.onstalled = video.onwaiting;
        void video.play().catch(() => { if (valid()) emit('waiting', t('live.theBrowserPausedAutoplaySelectPlay'), { needsPlay: true }); });
      };
      await nextPeer.setRemoteDescription({ type: 'offer', sdp });
      if (!valid()) return;
      const answerDescription = await nextPeer.createAnswer();
      if (!valid()) return;
      await nextPeer.setLocalDescription(answerDescription);
      if (!valid()) return;
      await waitForIce(nextPeer, controller.signal);
      if (!valid()) return;
      const answer = nextPeer.localDescription?.sdp;
      if (!answer || !send({ type: 'answer', viewerId, offerId, sdp: answer })) retryConnection(t('live.couldNotCompleteWebrtcNegotiationReconnecting'));
    } catch {
      if (valid()) switchMode('jpeg', t('live.webrtcNegotiationFailedSwitchedToJpeg'));
    }
  }

  function receiveImage(data: Blob | ArrayBuffer, currentGeneration: number) {
    if (mode !== 'jpeg' || disposed || suspended || sensitivePaused || !ready || currentGeneration !== generation) return;
    const epoch = mediaEpoch;
    const size = data instanceof Blob ? data.size : data.byteLength;
    if (!size || size > 1_048_576) { emit('waiting', t('live.theFrameSizeIsInvalidLimit')); return; }
    const nextUrl = URL.createObjectURL(new Blob([data], { type: 'image/jpeg' }));
    if (imageUrl) URL.revokeObjectURL(imageUrl);
    imageUrl = nextUrl;
    image.onload = () => {
      if (disposed || suspended || sensitivePaused || currentGeneration !== generation || epoch !== mediaEpoch || mode !== 'jpeg' || imageUrl !== nextUrl || !image.complete || !image.naturalWidth) return;
      lastFrameAt = Date.now(); retryCount = 0;
      image.hidden = false;
      if (state.phase !== 'streaming') emit('streaming', undefined, { retryAttempt: 0 });
    };
    image.onerror = () => { if (!disposed && !sensitivePaused && epoch === mediaEpoch && currentGeneration === generation && imageUrl === nextUrl) emit('waiting', t('live.thisJpegCannotBeDisplayedWaiting')); };
    image.src = nextUrl;
  }

  function receiveJson(raw: string, currentGeneration: number) {
    if (raw.length > 1_048_576) { finish('error', t('live.aLiveViewControlMessageExceeds')); return; }
    let message: Record<string, unknown>;
    try {
      const parsed: unknown = JSON.parse(raw);
      if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) throw new Error();
      message = parsed as Record<string, unknown>;
    } catch { finish('error', t('live.theLiveViewResponseHasAn')); return; }
    if (viewerId !== undefined && message.viewerId != null && message.type !== 'ready' && message.viewerId !== viewerId) return;
    switch (message.type) {
      case 'ready':
        if (ready) return;
        if (typeof message.viewerId !== 'string' || !message.viewerId) { finish('error', t('live.theLiveViewSessionHasNo')); return; }
        try { iceServers = parseIceServers(message.iceServers); }
        catch { finish('error', t('live.theMediaNegotiationSettingsHaveAn')); return; }
        ready = true; viewerId = message.viewerId; lastPong = Date.now();
        if (sensitivePaused) { emit('paused', t('live.thePictureIsClearedDuringSensitive'), { viewerId, needsPlay: false }); break; }
        emit('waiting', t('live.connectedToTheLiveViewChannel'), { viewerId });
        if (mode === 'jpeg') send({ type: 'mode', mode });
        else startFallbackClock();
        break;
      case 'pong': lastPong = Date.now(); break;
      case 'offer': {
        const offerId = message.offerId;
        if (typeof offerId !== 'string' || !UUID.test(offerId)) return;
        const key = offerId.toLowerCase();
        if (offerHistory.seenIds.has(key)) return;
        if (offerHistory.seenIds.size >= 1024) { finish('error', t('live.tooManyMediaNegotiationsCloseLive')); return; }
        offerHistory.seenIds.add(key);
        if (!ready || suspended || mode !== 'webrtc' || typeof message.sdp !== 'string' || !message.sdp) return;
        if (sensitivePaused) {
          if (!resumeOfferAllowed || (resumeOfferId && offerId.toLowerCase() !== resumeOfferId)) return;
          sensitivePaused = false; resumeOfferAllowed = false; resumeOfferId = undefined;
          emit('waiting', t('live.sensitiveInputEndedWaitingForA'), { needsPlay: false });
        }
        lastPong = Date.now();
        clearTimeout(fallbackTimer); fallbackTimer = undefined;
        void acceptOffer(message.sdp, offerId, currentGeneration);
        startFallbackClock();
        break;
      }
      case 'state': {
        const reason = typeof message.reason === 'string' ? message.reason : undefined;
        if (message.state === 'waiting' && reason === 'sensitive_input') { pauseSensitive(); return; }
        if (message.state === 'waiting' && reason === 'scope_jpeg_required' && ready && message.viewerId === viewerId &&
            message.transport === 'webrtc' && mode === 'webrtc') {
          switchMode('jpeg', t('live.thisTestUsesAnIsolatedNetwork'), true);
          return;
        }
        if (message.state === 'ended') { finish('ended', options.browserSession ? t('live.liveViewOfTheBrowserSession') : reason || t('live.thisLiveViewEndedSeeThe')); return; }
        if (sensitivePaused) {
          if (message.state === 'waiting' && reason === 'sensitive_input_complete' && message.viewerId === viewerId && ready && message.transport === mode) {
            if (message.offerId !== undefined) {
              if (typeof message.offerId !== 'string' || !UUID.test(message.offerId)) return;
              const key = message.offerId.toLowerCase();
              if (resumeEpochId !== key && (seenResumeIds.has(key) || offerHistory.seenIds.has(key))) return;
              if (!seenResumeIds.has(key) && seenResumeIds.size >= 1024) { finish('error', t('live.tooManyMediaRecoveriesCloseLive')); return; }
              seenResumeIds.add(key); resumeEpochId = key;
            }
            lastPong = Date.now();
            if (mode === 'jpeg') {
              sensitivePaused = false; resumeOfferAllowed = false; resumeOfferId = undefined; clearVideo(); clearImage();
              emit('waiting', t('live.sensitiveInputEndedWaitingForA2'), { needsPlay: false });
            } else {
              resumeOfferAllowed = true;
              resumeOfferId = typeof message.offerId === 'string' ? message.offerId.toLowerCase() : undefined;
              emit('paused', t('live.sensitiveInputEndedWaitingForWebrtc'), { needsPlay: false });
            }
          }
          return;
        }
        if (message.state === 'unavailable') {
          if (options.waitingForAttempt()) retryConnection(reason || t('live.waitingForAnActiveAttempt'), true);
          else finish('unavailable', options.browserSession ? t('live.noBrowserPictureToWatchRight') : reason || t('live.noBrowserPictureToWatchRight2'));
          return;
        }
        if (message.transport && message.transport !== mode) return;
        // Server streaming 只代表上游狀態；必須由 video/圖片實際播放事件確認成功。
        if (state.phase !== 'streaming') emit(message.state === 'connecting' ? 'connecting' : 'waiting', options.browserSession ? t('live.waitingForAPictureToDisplay') : reason || t('live.waitingForAPictureToDisplay'));
        break;
      }
      case 'error': {
        if (sensitivePaused) return;
        const code = typeof message.code === 'string' ? message.code : 'LIVE_ERROR';
        const detail = typeof message.message === 'string' ? message.message : t('live.theLiveViewChannelHadAn');
        const normalized = code.toLowerCase().replace(/[^a-z]/g, '');
        if (normalized.includes('busy')) { finish('unavailable', t('live.someoneElseIsAlreadyWatchingThis')); return; }
        if (options.browserSession) { finish('unavailable', t('live.liveViewOfTheBrowserSession2')); return; }
        if (options.waitingForAttempt() || normalized.includes('noactiveattempt') || normalized.includes('noattempt') || normalized.includes('notready') || normalized.includes('nomanager')) {
          retryConnection(detail, true); return;
        }
        finish('unavailable', t('live.detailCodeFormat', { detail, code }));
        break;
      }
    }
  }

  function connect() {
    if (disposed || suspended || halted) return;
    clearTimeout(reconnectTimer); releaseConnection();
    emit(sensitivePaused ? 'paused' : retryCount ? 'reconnecting' : 'connecting', sensitivePaused ? t('live.thePictureIsClearedDuringSensitive') : t('live.connectingToTheReadOnlyLive'), { viewerId: undefined, needsPlay: false });
    const currentGeneration = generation;
    let currentSocket: WebSocket;
    try {
      const url = options.browserSession
        ? sessionLiveSocketUrl(options.apiBase, options.browserSession.sessionId, options.browserSession.leaseId, window.location.href)
        : liveSocketUrl(options.apiBase, options.runId!, window.location.href);
      currentSocket = new WebSocket(url);
    }
    catch { finish('error', t('live.couldNotStartLiveViewCheck')); return; }
    socket = currentSocket; currentSocket.binaryType = 'blob';
    const valid = () => !disposed && !suspended && socket === currentSocket && generation === currentGeneration;
    connectTimer = setTimeout(() => { if (valid()) retryConnection(t('live.theLiveViewConnectionTimedOut')); }, 12_000);
    currentSocket.onopen = () => {
      if (!valid()) return;
      clearTimeout(connectTimer); lastPong = Date.now();
      heartbeat = setInterval(() => {
        if (!valid()) return;
        if (!sensitivePaused && Date.now() - lastPong >= 30_000) { retryConnection(t('live.theLiveViewHeartbeatTimedOut')); return; }
        if (!send({ type: 'ping' })) { if (!sensitivePaused) retryConnection(t('live.theLiveViewConnectionWasLost')); return; }
        if (sensitivePaused) return;
        if (lastFrameAt && Date.now() - lastFrameAt > 20_000) {
          if (mode === 'webrtc' && typeof video.requestVideoFrameCallback === 'function') switchMode('jpeg', t('live.theWebrtcPictureStalledSwitchedTo'));
          else if (mode === 'jpeg') emit('waiting', t('live.noNewJpegPictureRightNow'));
        }
      }, 10_000);
    };
    currentSocket.onmessage = (event: MessageEvent<unknown>) => {
      if (!valid()) return;
      if (typeof event.data === 'string') receiveJson(event.data, currentGeneration);
      else if (event.data instanceof Blob || event.data instanceof ArrayBuffer) receiveImage(event.data, currentGeneration);
    };
    currentSocket.onclose = () => { if (valid()) retryConnection(t('live.theLiveViewChannelDisconnectedReconnecting')); };
    currentSocket.onerror = () => { if (valid()) retryConnection(t('live.couldNotConnectToTheLive')); };
  }

  function suspend() {
    if (disposed || suspended || halted) return;
    suspended = true; clearTimeout(reconnectTimer); releaseConnection();
    emit('paused', t('live.thePageIsHiddenSoThe'), { viewerId: undefined, needsPlay: false });
  }
  function resume() {
    if (disposed || halted || !suspended || document.hidden) return;
    suspended = false; retryCount = 0; connect();
  }
  function visibilityChanged() { if (document.hidden) suspend(); else resume(); }
  document.addEventListener('visibilitychange', visibilityChanged);
  window.addEventListener('pagehide', suspend);
  window.addEventListener('pageshow', resume);
  // 延後一個 tick，讓 React StrictMode 的試掛載能先完成清理，避免佔用兩個 viewer。
  if (suspended) emit('paused', t('live.thePageIsHiddenSoLive'));
  else reconnectTimer = setTimeout(connect, 0);

  return {
    switchMode(next: LiveMode) { switchMode(next); },
    play() {
      if (sensitivePaused || disposed || suspended || halted || !peer) return;
      const currentPeer = peer; const epoch = mediaEpoch;
      void video.play().then(() => { if (!sensitivePaused && mediaEpoch === epoch && peer === currentPeer && typeof video.requestVideoFrameCallback !== 'function') playableVideo(currentPeer); }).catch(() => { if (!disposed && !sensitivePaused && mediaEpoch === epoch && peer === currentPeer) emit('waiting', t('live.theVideoCannotPlayYouCan'), { needsPlay: true }); });
    },
    close() {
      if (disposed) return;
      disposed = true; clearTimeout(reconnectTimer); releaseConnection();
      document.removeEventListener('visibilitychange', visibilityChanged);
      window.removeEventListener('pagehide', suspend); window.removeEventListener('pageshow', resume);
    },
  };
}
