import type { StreamHandle, StreamStatus } from './contract';

/**
 * Camera live video over the core's stream WebSocket
 * (GET /capabilities/{id}/stream, proxied go2rtc). On open the client asks
 * for MSE with the codecs this browser plays; go2rtc answers with the
 * content type (`{"type":"mse","value":"video/mp4; codecs=…"}`) followed by
 * fMP4 segments, which are fed into a MediaSource on the attached <video>.
 * Cameras that only deliver MJPEG answer the MSE request with an error;
 * the client then asks for MJPEG and shows the JPEG frames in the attached
 * <img>. A connection that fails or ends, or shows no frame within
 * FIRST_FRAME_TIMEOUT_MS, reports `failed`: the widget falls back to
 * snapshots.
 */

/** Codecs offered to go2rtc (those the browser plays are sent). */
const CODECS = ['avc1.640029', 'avc1.64002A', 'avc1.640033', 'hvc1.1.6.L153.B0', 'mp4a.40.2', 'mp4a.40.5', 'flac', 'opus'];
/** Seconds of video kept behind the playback position. */
const KEEP_SECONDS = 10;
/** Playback this far behind the newest frame jumps to the live edge. */
const MAX_LAG_SECONDS = 2;
/** A stream that shows no frame this long after opening counts as failed. */
export const FIRST_FRAME_TIMEOUT_MS = 15_000;

/** What openStream needs from the browser (injected in tests). */
export interface StreamEnv {
  WebSocket: typeof WebSocket;
  MediaSource?: typeof MediaSource;
  createObjectURL(o: Blob | MediaSource): string;
  revokeObjectURL(url: string): void;
}

export function browserEnv(): StreamEnv | null {
  if (typeof WebSocket === 'undefined' || typeof URL === 'undefined' || !URL.createObjectURL) return null;
  const g = globalThis as unknown as { MediaSource?: typeof MediaSource; ManagedMediaSource?: typeof MediaSource };
  return {
    WebSocket,
    // Safari on iPhone has ManagedMediaSource only.
    MediaSource: g.MediaSource ?? g.ManagedMediaSource,
    createObjectURL: (o) => URL.createObjectURL(o),
    revokeObjectURL: (u) => URL.revokeObjectURL(u)
  };
}

/** The codecs of CODECS the browser can play, as go2rtc expects them. */
export function supportedCodecs(ms: typeof MediaSource | undefined): string {
  if (!ms) return '';
  return CODECS.filter((c) => ms.isTypeSupported(`video/mp4; codecs="${c}"`)).join(',');
}

export function openStream(url: string, env: StreamEnv): StreamHandle {
  let status: StreamStatus = 'connecting';
  const listeners = new Set<(s: StreamStatus) => void>();
  let video: HTMLVideoElement | null = null;
  /** The video element the playback listeners are on. */
  let boundVideo: HTMLVideoElement | null = null;
  let image: HTMLImageElement | null = null;
  let closed = false;
  let mode: 'mse' | 'mjpeg' | null = null;
  let triedMjpeg = false;

  // MSE state.
  let ms: MediaSource | null = null;
  let msUrl = '';
  let sb: SourceBuffer | null = null;
  let mseType = '';
  const queue: ArrayBuffer[] = [];
  /** Something was appended (the init segment is in the buffer). */
  let appendedAny = false;
  // MJPEG state.
  let frameUrl = '';

  const setStatus = (s: StreamStatus) => {
    if (status === s || status === 'closed') return;
    status = s;
    if (s !== 'connecting') clearTimeout(firstFrameTimer);
    for (const l of listeners) l(s);
  };

  // Connecting forever (go2rtc reachable, camera silent): give up and let
  // the widget show snapshots.
  const firstFrameTimer = setTimeout(() => {
    if (status === 'connecting') fail();
  }, FIRST_FRAME_TIMEOUT_MS);

  const ws = new env.WebSocket(url);
  ws.binaryType = 'arraybuffer';

  const send = (msg: object) => {
    if (ws.readyState === env.WebSocket.OPEN) ws.send(JSON.stringify(msg));
  };

  const fail = () => {
    if (closed) return;
    setStatus('failed');
    cleanup();
  };

  ws.onopen = () => {
    const codecs = supportedCodecs(env.MediaSource);
    if (codecs) send({ type: 'mse', value: codecs });
    else askMjpeg();
  };
  ws.onerror = fail;
  ws.onclose = fail;
  ws.onmessage = (ev: MessageEvent) => {
    if (typeof ev.data === 'string') control(ev.data);
    else if (ev.data instanceof ArrayBuffer) frame(ev.data);
  };

  function askMjpeg() {
    if (triedMjpeg) return fail();
    triedMjpeg = true;
    send({ type: 'mjpeg' });
  }

  function control(raw: string) {
    let msg: { type?: string; value?: unknown };
    try {
      msg = JSON.parse(raw);
    } catch {
      return;
    }
    if (msg.type === 'mse' && typeof msg.value === 'string') startMse(msg.value);
    else if (msg.type === 'mjpeg') mode = 'mjpeg';
    else if (msg.type === 'error') {
      // MSE refused (e.g. an MJPEG camera): try MJPEG once.
      if (msg.value === 'mse' && !mode) askMjpeg();
      else fail();
    }
  }

  function startMse(type: string) {
    if (!env.MediaSource || !env.MediaSource.isTypeSupported(type)) return askMjpeg();
    mode = 'mse';
    mseType = type;
    ms = new env.MediaSource();
    ms.addEventListener('sourceopen', onSourceOpen, { once: true });
    msUrl = env.createObjectURL(ms);
    if (video) bindVideo(video);
  }

  // Live once the video really shows frames, not when bytes arrive.
  const onPlaying = () => {
    if (mode === 'mse' && !closed) setStatus('video');
  };

  function unbindVideo() {
    boundVideo?.removeEventListener('loadeddata', onPlaying);
    boundVideo?.removeEventListener('playing', onPlaying);
    boundVideo = null;
  }

  function bindVideo(v: HTMLVideoElement) {
    if (!msUrl) return;
    if (boundVideo !== v) unbindVideo();
    boundVideo = v;
    v.addEventListener('loadeddata', onPlaying);
    v.addEventListener('playing', onPlaying);
    // iPhone (ManagedMediaSource) plays only with remote playback (AirPlay) off.
    (v as HTMLVideoElement & { disableRemotePlayback?: boolean }).disableRemotePlayback = true;
    v.muted = true;
    v.playsInline = true;
    v.autoplay = true;
    v.src = msUrl;
    v.play?.()?.catch(() => {});
  }

  function onSourceOpen() {
    if (!ms || closed) return;
    try {
      sb = ms.addSourceBuffer(mseType);
      sb.mode = 'segments';
      sb.addEventListener('updateend', pump);
    } catch {
      return fail();
    }
    pump();
  }

  function pump() {
    if (!sb || sb.updating || closed) return;
    const next = queue.shift();
    if (next) {
      try {
        sb.appendBuffer(next);
        appendedAny = true;
      } catch {
        fail();
      }
      return;
    }
    trim();
  }

  // Keeps the buffer small and playback at the live edge.
  function trim() {
    if (!sb || !video || sb.updating || sb.buffered.length === 0) return;
    const end = sb.buffered.end(sb.buffered.length - 1);
    const start = sb.buffered.start(0);
    if (end - video.currentTime > MAX_LAG_SECONDS) video.currentTime = end - 0.5;
    if (video.currentTime - start > KEEP_SECONDS) {
      try {
        sb.remove(start, video.currentTime - KEEP_SECONDS);
      } catch {
        /* removal is an optimisation */
      }
    }
  }

  function frame(data: ArrayBuffer) {
    if (mode === 'mse') {
      queue.push(data);
      // A buffer that cannot keep up: drop the oldest (live view), but
      // never the init segment before it was appended.
      if (queue.length > 60) {
        const keep = appendedAny ? 0 : 1;
        queue.splice(keep, queue.length - 60);
      }
      pump();
    } else if (mode === 'mjpeg') {
      const next = env.createObjectURL(new Blob([data], { type: 'image/jpeg' }));
      const prev = frameUrl;
      frameUrl = next;
      if (image) image.src = next;
      if (prev) env.revokeObjectURL(prev);
      setStatus('image');
    }
  }

  function cleanup() {
    closed = true;
    clearTimeout(firstFrameTimer);
    ws.onopen = ws.onmessage = ws.onerror = ws.onclose = null;
    if (ws.readyState === env.WebSocket.OPEN || ws.readyState === env.WebSocket.CONNECTING) ws.close();
    unbindVideo();
    if (video && msUrl) {
      video.removeAttribute('src');
      video.load?.();
    }
    if (msUrl) env.revokeObjectURL(msUrl);
    if (frameUrl) env.revokeObjectURL(frameUrl);
    msUrl = frameUrl = '';
    ms = null;
    sb = null;
    queue.length = 0;
  }

  return {
    url,
    get status() {
      return status;
    },
    attach(v, img) {
      video = v;
      image = img;
      if (msUrl) bindVideo(v);
      if (frameUrl) img.src = frameUrl;
    },
    onStatus(cb) {
      listeners.add(cb);
      return () => listeners.delete(cb);
    },
    close() {
      if (closed && status === 'closed') return;
      cleanup();
      setStatus('closed');
      listeners.clear();
    }
  };
}
