// @vitest-environment happy-dom
import { expect, test, vi } from 'vitest';
import type { StreamStatus } from './contract';
import { FIRST_FRAME_TIMEOUT_MS, openStream, supportedCodecs, type StreamEnv } from './stream';

class FakeWS {
  static CONNECTING = 0;
  static OPEN = 1;
  static CLOSING = 2;
  static CLOSED = 3;
  static last: FakeWS;
  readyState = FakeWS.CONNECTING;
  binaryType = '';
  sent: string[] = [];
  onopen: (() => void) | null = null;
  onmessage: ((ev: { data: unknown }) => void) | null = null;
  onerror: (() => void) | null = null;
  onclose: (() => void) | null = null;
  constructor(public url: string) {
    FakeWS.last = this;
  }
  send(s: string) {
    this.sent.push(s);
  }
  close = vi.fn(() => {
    this.readyState = FakeWS.CLOSED;
  });
  open() {
    this.readyState = FakeWS.OPEN;
    this.onopen?.();
  }
  text(v: object) {
    this.onmessage?.({ data: JSON.stringify(v) });
  }
  binary(bytes: number[]) {
    this.onmessage?.({ data: new Uint8Array(bytes).buffer });
  }
}

class FakeSourceBuffer extends EventTarget {
  updating = false;
  mode = '';
  appended: number[][] = [];
  buffered = { length: 0, start: () => 0, end: () => 0 };
  appendBuffer(b: ArrayBuffer) {
    this.appended.push([...new Uint8Array(b)]);
    this.updating = true;
    queueMicrotask(() => {
      this.updating = false;
      this.dispatchEvent(new Event('updateend'));
    });
  }
  remove() {}
}

class FakeMS extends EventTarget {
  static supported = ['avc1.640029', 'mp4a.40.2'];
  static last: FakeMS;
  sb?: FakeSourceBuffer;
  type = '';
  static isTypeSupported(t: string) {
    return t.startsWith('video/mp4') && FakeMS.supported.some((c) => t.includes(c));
  }
  constructor() {
    super();
    FakeMS.last = this;
  }
  addSourceBuffer(t: string) {
    this.type = t;
    this.sb = new FakeSourceBuffer();
    return this.sb;
  }
}

function env(withMSE = true): StreamEnv & { urls: string[]; revoked: string[] } {
  const urls: string[] = [];
  const revoked: string[] = [];
  let n = 0;
  return {
    WebSocket: FakeWS as unknown as typeof WebSocket,
    MediaSource: withMSE ? (FakeMS as unknown as typeof MediaSource) : undefined,
    createObjectURL: () => {
      const u = `blob:${++n}`;
      urls.push(u);
      return u;
    },
    revokeObjectURL: (u) => revoked.push(u),
    urls,
    revoked
  };
}

function elements() {
  const video = document.createElement('video');
  video.play = vi.fn(async () => {});
  const image = document.createElement('img');
  return { video, image };
}

test('supportedCodecs offers what the browser plays', () => {
  expect(supportedCodecs(FakeMS as unknown as typeof MediaSource)).toBe('avc1.640029,mp4a.40.2');
  expect(supportedCodecs(undefined)).toBe('');
});

test('MSE: asks with the codecs, plays the announced type into the video, reports video', async () => {
  const e = env();
  const h = openStream('ws://h/api/v1/capabilities/c/stream', e);
  const seen: StreamStatus[] = [];
  h.onStatus((s) => seen.push(s));
  const { video, image } = elements();
  h.attach(video, image);
  const ws = FakeWS.last;
  expect(ws.url).toBe('ws://h/api/v1/capabilities/c/stream');
  expect(ws.binaryType).toBe('arraybuffer');
  ws.open();
  expect(JSON.parse(ws.sent[0])).toEqual({ type: 'mse', value: 'avc1.640029,mp4a.40.2' });
  ws.text({ type: 'mse', value: 'video/mp4; codecs="avc1.640029"' });
  expect(video.src).toBe('blob:1');
  expect(video.muted && video.autoplay && video.playsInline).toBe(true);
  FakeMS.last.dispatchEvent(new Event('sourceopen'));
  expect(FakeMS.last.type).toBe('video/mp4; codecs="avc1.640029"');
  ws.binary([1, 2]);
  ws.binary([3]);
  await new Promise((r) => setTimeout(r, 0));
  expect(FakeMS.last.sb!.appended).toEqual([[1, 2], [3]]);
  // Bytes alone are not live: only when the video shows a frame.
  expect(h.status).toBe('connecting');
  video.dispatchEvent(new Event('loadeddata'));
  expect(h.status).toBe('video');
  expect(seen).toEqual(['video']);
  h.close();
  expect(ws.close).toHaveBeenCalled();
  expect(e.revoked).toContain('blob:1');
  expect(h.status).toBe('closed');
});

test('MJPEG camera: the MSE error leads to MJPEG; frames go into the image', () => {
  const e = env();
  const h = openStream('ws://x', e);
  const { video, image } = elements();
  h.attach(video, image);
  const ws = FakeWS.last;
  ws.open();
  ws.text({ type: 'error', value: 'mse' });
  expect(JSON.parse(ws.sent[1])).toEqual({ type: 'mjpeg' });
  ws.text({ type: 'mjpeg' });
  ws.binary([0xff, 0xd8]);
  expect(image.src).toBe('blob:1');
  expect(h.status).toBe('image');
  ws.binary([0xff, 0xd8]);
  expect(image.src).toBe('blob:2');
  expect(e.revoked).toEqual(['blob:1']); // the previous frame is released
});

test('without MediaSource it asks for MJPEG right away', () => {
  openStream('ws://x', env(false));
  FakeWS.last.open();
  expect(FakeWS.last.sent.map((s) => JSON.parse(s))).toEqual([{ type: 'mjpeg' }]);
});

test('a refused or broken connection reports failed (the widget shows snapshots)', () => {
  const h = openStream('ws://x', env());
  const seen: StreamStatus[] = [];
  h.onStatus((s) => seen.push(s));
  FakeWS.last.onclose?.(); // e.g. 503 stream_unavailable: the handshake fails
  expect(seen).toEqual(['failed']);

  const h2 = openStream('ws://x', env());
  const ws = FakeWS.last;
  ws.open();
  ws.text({ type: 'error', value: 'mse' });
  ws.text({ type: 'error', value: 'mjpeg' });
  expect(h2.status).toBe('failed');
  expect(ws.close).toHaveBeenCalled();
});

test('close before anything arrived ends the socket quietly', () => {
  const h = openStream('ws://x', env());
  const seen: StreamStatus[] = [];
  h.onStatus((s) => seen.push(s));
  h.close();
  expect(FakeWS.last.close).toHaveBeenCalled();
  FakeWS.last.onclose?.();
  expect(seen).toEqual(['closed']);
});

test('the init segment is never dropped while segments pile up before sourceopen', async () => {
  const h = openStream('ws://x', env());
  const { video, image } = elements();
  h.attach(video, image);
  const ws = FakeWS.last;
  ws.open();
  ws.text({ type: 'mse', value: 'video/mp4; codecs="avc1.640029"' });
  for (let i = 0; i < 100; i++) ws.binary([i]);
  FakeMS.last.dispatchEvent(new Event('sourceopen'));
  await new Promise((r) => setTimeout(r, 0));
  const appended = FakeMS.last.sb!.appended;
  expect(appended[0]).toEqual([0]); // the init segment
  expect(appended[1]).toEqual([41]); // then the newest 59
  expect(appended).toHaveLength(60);
});

test('no frame within the timeout: failed (snapshots take over), the socket is closed', async () => {
  vi.useFakeTimers();
  try {
    const h = openStream('ws://x', env());
    const seen: StreamStatus[] = [];
    h.onStatus((s) => seen.push(s));
    const ws = FakeWS.last;
    ws.open(); // go2rtc answers, the camera sends nothing
    await vi.advanceTimersByTimeAsync(FIRST_FRAME_TIMEOUT_MS - 1);
    expect(h.status).toBe('connecting');
    await vi.advanceTimersByTimeAsync(1);
    expect(h.status).toBe('failed');
    expect(seen).toEqual(['failed']);
    expect(ws.close).toHaveBeenCalled();

    // A stream that went live is not ended by the timer.
    const live = openStream('ws://y', env(false));
    FakeWS.last.open();
    FakeWS.last.text({ type: 'mjpeg' });
    FakeWS.last.binary([0xff, 0xd8]);
    expect(live.status).toBe('image');
    await vi.advanceTimersByTimeAsync(FIRST_FRAME_TIMEOUT_MS * 2);
    expect(live.status).toBe('image');
    live.close();
  } finally {
    vi.useRealTimers();
  }
});

test('attaching another video moves the playback listeners; remote playback is off', () => {
  const h = openStream('ws://x', env());
  const first = elements();
  h.attach(first.video, first.image);
  FakeWS.last.open();
  FakeWS.last.text({ type: 'mse', value: 'video/mp4; codecs="avc1.640029"' });
  expect((first.video as HTMLVideoElement & { disableRemotePlayback?: boolean }).disableRemotePlayback).toBe(true);
  const second = elements();
  h.attach(second.video, second.image);
  // The old element no longer drives the status.
  first.video.dispatchEvent(new Event('loadeddata'));
  expect(h.status).toBe('connecting');
  second.video.dispatchEvent(new Event('playing'));
  expect(h.status).toBe('video');
  h.close();
});
