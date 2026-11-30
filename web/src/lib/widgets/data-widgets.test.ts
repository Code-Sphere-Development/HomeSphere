// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { tick } from 'svelte';
import { writable } from 'svelte/store';
import type { Capability, Device } from '$lib/devices';
import type { HealthReport } from '$lib/health';
import { locale } from '$lib/i18n';
import type { CapState as WsCapState } from '$lib/ws';
import { registerBuiltins } from './builtin';
import Area from './builtin/Area.svelte';
import Camera from './builtin/Camera.svelte';
import Graph from './builtin/Graph.svelte';
import Statistics from './builtin/Statistics.svelte';
import { linePath, toSeries } from './builtin/series';
import type { BoundCapability, HistoryPoint, StreamStatus, WidgetProps } from './contract';
import { createHealthSource } from './health-source';
import { createHost, type HostDeps } from './host';
import { createRegistry } from './registry';

function cap(id: string, display_type: string, reported: unknown, over: Partial<Capability> = {}): Capability {
  return {
    id,
    device_id: `d-${id}`,
    key: 'main',
    name: '',
    type: display_type === 'camera' ? 'camera' : 'sensor',
    display_type,
    security_relevant: false,
    require_pin: false,
    confirms_state: true,
    attributes: {},
    level: 'view',
    state: { availability: 'available', reported, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false },
    commands: [],
    ...over
  };
}

const dev = (c: Capability, name: string, area = { id: 'a1', name: 'Küche', position: 0 }): Device => ({
  id: c.device_id,
  name,
  area,
  manufacturer: '',
  model: '',
  category: '',
  is_group: false,
  capabilities: [c]
});

function props(caps: Capability[], over: Partial<HostDeps> = {}, p: Partial<WidgetProps> = {}): WidgetProps & { deps: HostDeps } {
  const bound: BoundCapability[] = caps.map((c) => ({ cap: c, device: dev(c, `Gerät ${c.id}`) }));
  const deps = {
    states: writable(new Map<string, WsCapState>()),
    state: (id: string) => caps.find((c) => c.id === id)?.state,
    run: vi.fn(async () => 'sent' as const),
    openDetails: vi.fn(),
    openStream: () => null,
    ...over
  } as HostDeps;
  return { config: {}, bound, size: { w: 4, h: 2 }, formFactor: 'phone', readOnly: false, host: createHost(bound, deps), deps, ...p };
}

const pts = (vals: number[]): HistoryPoint[] =>
  vals.map((v, i) => ({ ts: new Date(Date.UTC(2026, 0, 1, i)).toISOString(), availability: 'available', reported: { value: v } }));

beforeEach(() => locale.set('de'));
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

test('series: numeric points become a path; flat and single series stay finite', () => {
  const s = toSeries(pts([1, 3, 2]))!;
  expect([s.min, s.max, s.current]).toEqual([1, 3, 2]);
  expect(linePath(s, 200, 80)).toMatch(/^M[\d. ]+( L[\d. ]+){2}$/);
  expect(toSeries([{ ts: 'x', availability: 'a', reported: { on: true } }])).toBeNull();
  expect(linePath(toSeries(pts([5]))!, 200, 80)).not.toContain('NaN');
  expect(linePath(toSeries(pts([5, 5]))!, 200, 80)).not.toContain('NaN');
});

test('Graph draws a path for the points with a text summary and min/max', async () => {
  const c = cap('t1', 'temperature', { value: 21 }, { attributes: { unit: '°C' } });
  const p = props([c], { history: vi.fn(async () => pts([18, 24, 21])) }, { config: { range: '1h', show_min_max: true } });
  const { container } = render(Graph, p);
  await waitFor(() => expect(container.querySelector('svg path')).not.toBeNull());
  expect(p.deps.history).toHaveBeenCalledWith('t1', '1h');
  expect(container.querySelector('svg path')!.getAttribute('d')).toMatch(/^M/);
  const label = container.querySelector('svg')!.getAttribute('aria-label')!;
  expect(label).toContain('aktuell 21 °C');
  expect(label).toContain('Minimum 18 °C');
  expect(label).toContain('Maximum 24 °C');
  expect(screen.getByText('Min 18 °C')).toBeTruthy();
  expect(screen.getByText('Max 24 °C')).toBeTruthy();
});

test('Graph shows an empty state without data and an error state on failure', async () => {
  const c = cap('t1', 'temperature', { value: 21 });
  const empty = render(Graph, props([c], { history: vi.fn(async () => []) }));
  await waitFor(() => expect(screen.getByText('Noch keine Verlaufsdaten.')).toBeTruthy());
  expect(empty.container.querySelector('svg')).toBeNull();
  empty.unmount();
  render(Graph, props([c], { history: vi.fn(async () => Promise.reject(new Error('x'))) }));
  await waitFor(() => expect(screen.getByText('Verlauf konnte nicht geladen werden.')).toBeTruthy());
});

test('Area counts only what the viewer can see (bound), and lists them on tap', async () => {
  const l1 = cap('l1', 'light', { on: true });
  const l2 = cap('l2', 'light', { on: false });
  const w = cap('w1', 'window', { on: true });
  const t = cap('t1', 'temperature', { value: 20 });
  const t2 = cap('t2', 'temperature', { value: 22 });
  const h = cap('h1', 'humidity', { value: 50 });
  const hidden = cap('l3', 'light', { on: true }, { state: { ...l1.state, reported: { on: true } } });
  const caps = [l1, l2, w, t, t2, h];
  const p = props(caps, { state: (id) => [...caps, hidden].find((c) => c.id === id)?.state });
  render(Area, p);
  const tile = screen.getByRole('button', { name: 'Raum Küche: Details' });
  expect(tile.textContent).toContain('1 Licht(er) an'); // l3 is not bound: not counted
  expect(tile.textContent).toContain('1 Tür(en)/Fenster offen');
  expect(tile.textContent).toContain('Temperatur 21 °C');
  expect(tile.textContent).toContain('Luftfeuchte 50 %');

  await fireEvent.click(tile);
  const dialog = screen.getByRole('dialog');
  const names = [...dialog.querySelectorAll('.name')].map((n) => n.textContent);
  expect(names).toEqual(['Gerät h1', 'Gerät l1', 'Gerät l2', 'Gerät t1', 'Gerät t2', 'Gerät w1']); // default sort
  await fireEvent.click(screen.getByRole('button', { name: /Gerät l1/ }));
  expect(p.deps.openDetails).toHaveBeenCalledWith('l1');
  expect(screen.queryByRole('dialog')).toBeNull();
});

class FakeIO {
  static last: FakeIO;
  constructor(public cb: (e: { isIntersecting: boolean }[]) => void) {
    FakeIO.last = this;
  }
  observe() {}
  disconnect() {}
  show(v: boolean) {
    this.cb([{ isIntersecting: v }]);
  }
}

test('Camera refreshes every 2 s only while visible, and stops when hidden', async () => {
  vi.useFakeTimers();
  vi.stubGlobal('IntersectionObserver', FakeIO);
  const c = cap('cam', 'camera', {});
  const { container } = render(Camera, props([c]));
  const urls = () => container.querySelectorAll('img[src]').length;
  expect(urls()).toBe(0); // not on screen yet: nothing is fetched
  FakeIO.last.show(true);
  await tick();
  const img = () => container.querySelector<HTMLImageElement>('img[src*="/snapshot"]')!;
  const first = img().getAttribute('src')!;
  expect(first).toMatch(/\/capabilities\/cam\/snapshot\?t=\d+$/);
  await vi.advanceTimersByTimeAsync(2000);
  const second = img().getAttribute('src')!;
  expect(second).not.toBe(first); // cache-busted

  FakeIO.last.show(false); // scrolled out
  await tick();
  const frozen = img().getAttribute('src');
  await vi.advanceTimersByTimeAsync(10_000);
  expect(img().getAttribute('src')).toBe(frozen);

  FakeIO.last.show(true);
  await tick();
  // Page hidden: stops again.
  Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => 'hidden' });
  document.dispatchEvent(new Event('visibilitychange'));
  await tick();
  const before = img().getAttribute('src');
  await vi.advanceTimersByTimeAsync(10_000);
  expect(img().getAttribute('src')).toBe(before);
  Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => 'visible' });
});

/** A stream handle the test drives. */
function fakeStream() {
  let status: StreamStatus = 'connecting';
  const listeners = new Set<(s: StreamStatus) => void>();
  const handle = {
    url: 'ws://x',
    get status() {
      return status;
    },
    attach: vi.fn(),
    onStatus(cb: (s: StreamStatus) => void) {
      listeners.add(cb);
      return () => listeners.delete(cb);
    },
    close: vi.fn(),
    set(s: StreamStatus) {
      status = s;
      listeners.forEach((l) => l(s));
    }
  };
  return handle;
}

test('Camera goes live: snapshots until the first frame, then video only; closed when unmounted', async () => {
  vi.useFakeTimers();
  vi.stubGlobal('IntersectionObserver', FakeIO);
  const c = cap('cam', 'camera', {});
  const h = fakeStream();
  const openStream = vi.fn(() => h);
  const p = props([c], { openStream });
  const { container, unmount } = render(Camera, p);
  FakeIO.last.show(true);
  await tick();
  expect(openStream).toHaveBeenCalledWith(expect.stringMatching(/^ws:\/\/.+\/api\/v1\/capabilities\/cam\/stream$/));
  const video = container.querySelector('video')!;
  expect(h.attach).toHaveBeenCalledWith(video, expect.any(HTMLImageElement));
  // Connecting: the snapshot is shown, the video hidden.
  expect(container.querySelector('img[src*="/snapshot"]')).toBeTruthy();
  expect(video.hidden).toBe(true);
  h.set('video');
  await tick();
  // Live: the stale snapshot is gone, no more polling, the video shows.
  expect(container.querySelector('img[src*="/snapshot"]')).toBeNull();
  expect(video.hidden).toBe(false);
  expect(video.muted).toBe(true);
  expect(screen.getByText('Live')).toBeTruthy();
  await vi.advanceTimersByTimeAsync(6000);
  expect(container.querySelector('img[src*="/snapshot"]')).toBeNull();
  unmount();
  expect(h.close).toHaveBeenCalled();
});

test('Camera falls back to snapshots when the stream fails, retries later, and stops when hidden', async () => {
  vi.useFakeTimers();
  vi.stubGlobal('IntersectionObserver', FakeIO);
  const c = cap('cam', 'camera', {});
  const handles: ReturnType<typeof fakeStream>[] = [];
  const openStream = vi.fn(() => {
    const h = fakeStream();
    handles.push(h);
    return h;
  });
  const { container } = render(Camera, props([c], { openStream }));
  FakeIO.last.show(true);
  await tick();
  handles[0].set('image'); // MJPEG camera
  await tick();
  expect(container.querySelector('img[src*="/snapshot"]')).toBeNull();
  handles[0].set('failed'); // e.g. 503 stream_unavailable
  await tick();
  const snap = () => container.querySelector('img[src*="/snapshot"]')?.getAttribute('src');
  const first = snap();
  expect(first).toBeTruthy();
  await vi.advanceTimersByTimeAsync(2000);
  expect(snap()).not.toBe(first); // polling again
  await vi.advanceTimersByTimeAsync(60_000);
  expect(openStream).toHaveBeenCalledTimes(2); // retried
  expect(handles[0].close).toHaveBeenCalled();
  FakeIO.last.show(false);
  await tick();
  expect(handles[1].close).toHaveBeenCalled();
});

test('Camera says when it is unavailable and fetches nothing', async () => {
  vi.useFakeTimers();
  vi.stubGlobal('IntersectionObserver', FakeIO);
  const c = cap('cam', 'camera', {});
  c.state = { ...c.state, availability: 'unavailable', availability_reason: 'no_response' };
  const openStream = vi.fn(() => fakeStream());
  const { container } = render(Camera, props([c], { openStream }));
  FakeIO.last.show(true);
  await tick();
  expect(screen.getByRole('status').textContent).toContain('Nicht verfügbar');
  expect(openStream).not.toHaveBeenCalled();
  expect(container.querySelector('img[src*="/snapshot"]')).toBeNull();
});

test('health source: loads once for all subscribers, reloads on change, keeps data on failure', async () => {
  const report = (n: number): HealthReport => ({ status: 'warning', checked_at: null, problems: Array(n).fill({ kind: 'stale', severity: 'warning', since: '2026-01-01T00:00:00Z' }) });
  let reload = () => {};
  const off = vi.fn();
  let n = 1;
  const loadHealth = vi.fn(async () => {
    if (n === 3) throw new Error('down');
    return report(n++);
  });
  const src = createHealthSource({ loadHealth, loadDevices: vi.fn(async () => []), onChange: (r) => ((reload = r), off) });
  const seen: (number | undefined)[] = [];
  const u1 = src.subscribe((d) => seen.push(d.report?.problems.length));
  const u2 = src.subscribe(() => {});
  await waitFor(() => expect(seen.at(-1)).toBe(1));
  expect(loadHealth).toHaveBeenCalledTimes(1);
  reload();
  await waitFor(() => expect(seen.at(-1)).toBe(2));
  reload(); // fails: the last report stays
  await waitFor(() => expect(loadHealth).toHaveBeenCalledTimes(3));
  await tick();
  expect(seen.at(-1)).toBe(2);
  u1();
  expect(off).not.toHaveBeenCalled();
  u2();
  expect(off).toHaveBeenCalled();
});

test('graph, area and camera are registered with sizes from builtin-specs.json', () => {
  const r = createRegistry();
  registerBuiltins(r);
  for (const t of ['graph', 'area', 'camera', 'health_summary', 'health_list']) expect(r.getWidget(t), t).toBeDefined();
  expect(r.getWidget('area')!.spec.binding).toBe('area');
});

test('statistics: the range from the config, the values in words as the accessible name', async () => {
  locale.set('de');
  const urls: string[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      urls.push(url);
      const statistics = [
        { start: '2026-11-25T00:00:00Z', min: 18, max: 21, mean: 19.5, covered_seconds: 86400, on_seconds: null, on_count: null },
        { start: '2026-11-26T00:00:00Z', min: 17.5, max: 22, mean: 20, covered_seconds: 86400, on_seconds: null, on_count: null }
      ];
      return new Response(JSON.stringify({ statistics }), { status: 200 });
    })
  );
  const c = cap('t', 'temperature', { value: 20 }, { name: 'Temperatur', attributes: { unit: '°C' } });
  render(Statistics, props([c], {}, { config: { range: 'month' } }));
  const group = await screen.findByRole('group', { name: /zwischen 17,5 °C und 22 °C/ });
  expect(group.textContent).toContain('30 Tage');
  expect(urls[0]).toContain('period=day');
  vi.unstubAllGlobals();
});
