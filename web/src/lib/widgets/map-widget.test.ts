// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import type { Capability, Device } from '$lib/devices';
import { locale, t } from '$lib/i18n';
import { app } from '$lib/stores/app';
import MapWidget from './builtin/Map.svelte';
import type { WidgetHost, WidgetProps } from './contract';

const api = vi.hoisted(() => ({ devices: [] as unknown[], request: vi.fn(), config: null as unknown }));
vi.mock('$lib/api', async (orig) => ({ ...(await orig<typeof import('$lib/api')>()), request: api.request }));
const live = vi.hoisted(() => {
  const subs = new Set<(m: Map<string, unknown>) => void>();
  const l = {
    map: new Map<string, unknown>(),
    subs,
    /** A new set of live states arrives over the stream. */
    push(m: Map<string, unknown>) {
      l.map = m;
      for (const run of subs) run(m);
    }
  };
  return l;
});
vi.mock('$lib/ws', () => ({
  states: { subscribe: (run: (m: Map<string, unknown>) => void) => (live.subs.add(run), run(live.map), () => live.subs.delete(run)) },
  subscribe: () => {},
  unsubscribe: () => {},
  onAccessChanged: () => () => {},
  onDeviceChanged: () => () => {},
  onReconnected: () => () => {}
}));

// A stand-in for Leaflet that records what the widget asks of it.
const fake = vi.hoisted(() => {
  const state = {
    maps: [] as Array<Record<string, unknown>>,
    markers: [] as Array<{ latlng: [number, number]; opts: Record<string, any>; setLatLng: ReturnType<typeof vi.fn>; handlers: Record<string, (ev?: any) => void>; el: HTMLElement; obj?: unknown }>,
    circles: [] as Array<{ latlng: [number, number]; opts: Record<string, any>; tooltip?: HTMLElement }>,
    layers: new Set<unknown>(),
    /** Markers that are in a layer group right now (the creation log also holds those replaced by newer data). */
    live(): Array<{ latlng: [number, number]; opts: Record<string, any>; setLatLng: ReturnType<typeof vi.fn>; handlers: Record<string, (ev?: any) => void> }> {
      return this.markers.filter((m) => this.layers.has(m.obj));
    },
    tiles: [] as Array<{ url: string }>,
    flyTo: vi.fn(),
    setView: vi.fn(),
    fitBounds: vi.fn(),
    zoomIn: vi.fn(),
    zoomOut: vi.fn()
  };
  const group = () => {
    const layers = new Set<unknown>();
    return { layers, addTo(m: { _g: Set<unknown> }) { m._g.add(this); return this; }, addLayer(l: unknown) { layers.add(l); state.layers.add(l); }, removeLayer(l: unknown) { layers.delete(l); state.layers.delete(l); } };
  };
  const lib = {
    map(_el: HTMLElement, opts: Record<string, unknown>) {
      const m: Record<string, any> = {
        opts,
        _g: new Set<unknown>(),
        setView: (...a: unknown[]) => (state.setView(...a), m),
        on() {},
        getZoom: () => 5,
        flyTo: state.flyTo,
        fitBounds: state.fitBounds,
        zoomIn: state.zoomIn,
        zoomOut: state.zoomOut,
        invalidateSize() {},
        remove() {},
        hasLayer: (g: unknown) => m._g.has(g),
        removeLayer: (g: unknown) => m._g.delete(g)
      };
      state.maps.push(m);
      return m;
    },
    layerGroup: group,
    divIcon: (o: Record<string, unknown>) => o,
    marker(latlng: [number, number], opts: Record<string, any>) {
      const rec: (typeof state.markers)[number] = { latlng, opts, handlers: {} as Record<string, (ev?: any) => void>, el: document.createElement('div'), setLatLng: vi.fn((l: [number, number]) => { rec.latlng = l; }) };
      state.markers.push(rec);
      const obj = { on: (e: string, fn: (ev?: any) => void) => { rec.handlers[e] = fn; }, setLatLng: rec.setLatLng, setIcon() {}, getElement: () => rec.el, options: opts };
      rec.obj = obj;
      return obj;
    },
    circle(latlng: [number, number], opts: Record<string, any>) {
      const rec = { latlng, opts } as { latlng: [number, number]; opts: Record<string, any>; tooltip?: HTMLElement };
      state.circles.push(rec);
      return { bindTooltip(el: HTMLElement) { rec.tooltip = el; }, getElement: () => document.createElementNS('http://www.w3.org/2000/svg', 'path'), setLatLng() {}, setRadius() {}, remove() {} };
    },
    tileLayer(url: string) {
      const rec = { url };
      state.tiles.push(rec);
      return { on() {}, addTo() { return this; }, remove() {} };
    }
  };
  return { state, lib };
});
vi.mock('$lib/map/leaflet', () => ({ loadLeaflet: async () => fake.lib }));

let n = 0;
function cap(key: string, display_type: string, type: string, reported: unknown, over: Partial<Capability> = {}): Capability {
  return {
    id: `c${++n}`,
    device_id: 'd',
    key,
    name: '',
    type,
    display_type,
    security_relevant: false,
    require_pin: false,
    confirms_state: false,
    attributes: {},
    level: 'view',
    state: { availability: 'available', reported, reported_at: '2026-12-03T08:15:00', desired: null, desired_at: null, pending: false, unconfirmed: false },
    commands: [],
    ...over
  };
}
function dev(name: string, caps: Capability[]): Device {
  const id = `dev-${++n}`;
  return { id, name, area: null, manufacturer: '', model: '', category: '', is_group: false, capabilities: caps.map((c) => ({ ...c, device_id: id })) };
}
const NOW = new Date('2026-12-03T12:00:00');
const minutesAgo = (m: number) => new Date(NOW.getTime() - m * 60_000).toISOString();
const phone = (name: string, at: string, zone = 'home', lat = 50.9413, lon = 6.9583) =>
  dev(name, [
    cap('presence', 'presence', 'binary_sensor', { on: zone === 'home' }),
    cap('zone', 'sensor', 'sensor', { value: zone }, { attributes: { value_labels: { home: 'Zuhause', away: 'Unterwegs' } } }),
    cap('location', '', 'sensor', { latitude: lat, longitude: lon, accuracy_m: 12, timestamp: at, value: '' })
  ]);
function people(phones: Device[], names: string[]): Device[] {
  const p = dev('Anwesenheit', []);
  p.capabilities = names.map((name, i) => cap(`person:${name}`, 'presence', 'binary_sensor', { on: true }, { name, device_id: p.id, attributes: { sources: [phones[i]?.capabilities[0].id ?? 'none'] } }));
  return [p, ...phones];
}

const host = { t: (k: string, p?: Record<string, string | number>) => t(k, p), locale: 'de' } as unknown as WidgetHost;
const props = (config: Record<string, unknown> = {}): WidgetProps => ({ config, bound: [], size: { w: 12, h: 9 }, formFactor: 'desktop', readOnly: false, host });
const config = (over: Record<string, unknown> = {}) => ({
  enabled: true,
  tiles: '/api/v1/map/tiles/{z}/{x}/{y}.png',
  attribution: '© OpenStreetMap-Mitwirkende',
  max_zoom: 19,
  zones: [
    { id: 'z-wohnung', name: 'Wohnung', icon: '', latitude: 50.9413, longitude: 6.9583, radius_m: 100, is_home: true, is_primary: true },
    { id: 'z-arbeit', name: 'Arbeit', icon: 'mdi:office-building-outline', latitude: 50.95, longitude: 6.97, radius_m: 200, is_home: false, is_primary: false }
  ],
  ...over
});
function serve(devices: Device[], cfg: unknown = config()) {
  api.devices = devices;
  api.config = cfg;
}
const ready = () => waitFor(() => expect(fake.state.maps.length).toBeGreaterThan(0));

beforeEach(() => {
  locale.set('de');
  vi.useFakeTimers({ toFake: ['Date'] });
  vi.setSystemTime(NOW);
  live.map = new Map();
  live.subs.clear();
  fake.state.maps.length = 0;
  fake.state.markers.length = 0;
  fake.state.layers.clear();
  fake.state.circles.length = 0;
  fake.state.tiles.length = 0;
  for (const f of [fake.state.flyTo, fake.state.setView, fake.state.fitBounds, fake.state.zoomIn, fake.state.zoomOut]) f.mockClear();
  app.set({ me: null, navigation: null, plugins: [], apps: [] });
  api.request.mockImplementation(async (_m: string, path: string) => {
    if (path === '/devices') return { devices: api.devices };
    if (path === '/map/config') {
      if (api.config === 'fail') throw new Error('x');
      return api.config;
    }
    return {};
  });
  serve([]);
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

test('the list: people by name with zone and since, zones with the count of people, devices of nobody apart', async () => {
  const anna = phone('iPhone Anna', minutesAgo(2));
  const ben = phone('iPhone Ben', minutesAgo(40), 'away', 50.96, 6.99);
  const tablet = phone('Tablet Flur', minutesAgo(5));
  serve([...people([anna, ben], ['Anna Berger', 'Ben Berger']), tablet]);
  const { container } = render(MapWidget, props());
  await waitFor(() => expect(container.querySelectorAll('.list li').length).toBeGreaterThan(3));
  const names = [...container.querySelectorAll('.list .name')].map((x) => x.textContent);
  expect(names).toEqual(['Anna Berger', 'Ben Berger', 'Tablet Flur', 'Wohnung', 'Arbeit']);
  const rows = [...container.querySelectorAll('.list li')].map((x) => x.textContent!.replace(/\s+/g, ' '));
  expect(rows[0]).toContain('Zuhause · seit 08:15');
  expect(rows[1]).toContain('Unterwegs');
  expect(rows[3]).toContain('1 Person'); // Wohnung (primary): Anna (Ben is away, the tablet is no person)
  expect(rows[4]).toContain('niemand');
  expect(container.querySelector('.list')!.getAttribute('aria-label')).toBe('Orte auf der Karte');
  expect(container.querySelector('.attribution a')!.textContent).toBe('© OpenStreetMap-Mitwirkende');
  expect(container.querySelector('.attribution a')!.getAttribute('rel')).toContain('noopener');
});

test('markers: people and zones are drawn once; a tap on a row flies there, marks the row and opens the details', async () => {
  const anna = phone('iPhone Anna', minutesAgo(2));
  serve(people([anna], ['Anna Berger']));
  const { container } = render(MapWidget, props());
  await ready();
  await waitFor(() => expect(fake.state.live().length).toBe(1));
  expect(fake.state.live()[0].latlng).toEqual([50.9413, 6.9583]);
  expect(fake.state.live()[0].opts.keyboard).toBe(true);
  expect(fake.state.live()[0].opts.title).toContain('Anna Berger');
  // Zones + the accuracy circle.
  await waitFor(() => expect(fake.state.circles.filter((c) => c.opts.className === 'hs-zone').length).toBe(2));
  expect(fake.state.circles.find((c) => c.opts.className === 'hs-accuracy')!.opts.radius).toBe(12);
  expect(fake.state.circles.find((c) => c.tooltip?.textContent === 'Wohnung')).toBeTruthy();
  expect(fake.state.tiles.map((x) => x.url)).toEqual(['/api/v1/map/tiles/{z}/{x}/{y}.png']);

  const row = await screen.findByRole('button', { name: /Anna Berger/ });
  expect(row.getAttribute('aria-current')).toBeNull();
  await fireEvent.click(row);
  expect(row.getAttribute('aria-current')).toBe('true');
  expect(fake.state.flyTo).toHaveBeenCalledWith([50.9413, 6.9583], 15, expect.anything());
  const info = container.querySelector('.info')!;
  expect(info.textContent).toContain('Anna Berger');
  expect(info.textContent).toContain('iPhone Anna');
  expect(info.textContent).toContain('Zuhause');
  expect(info.textContent).toContain('vor 2 Min.');
  expect(info.textContent).toContain('auf 12 m genau');
  await fireEvent.keyDown(container.querySelector('.map-widget')!, { key: 'Escape' });
  expect(container.querySelector('.info')).toBeNull();
  // Activating the marker itself (tap, Enter) opens the details, too.
  fake.state.live()[0].handlers.click();
  await waitFor(() => expect(container.querySelector('.info')!.textContent).toContain('Anna Berger'));
  // Keyboard: Escape closes, Enter and Space on the focused marker open it again (Leaflet only does this for popups).
  await fireEvent.keyDown(container.querySelector('.map-widget')!, { key: 'Escape' });
  expect(container.querySelector('.info')).toBeNull();
  const press = (keyCode: number) => {
    const preventDefault = vi.fn();
    fake.state.live()[0].handlers.keypress({ originalEvent: { keyCode, preventDefault } });
    return preventDefault;
  };
  expect(press(65)).not.toHaveBeenCalled(); // another key: nothing
  expect(container.querySelector('.info')).toBeNull();
  expect(press(13)).toHaveBeenCalled();
  await waitFor(() => expect(container.querySelector('.info')).toBeTruthy());
  await fireEvent.keyDown(container.querySelector('.map-widget')!, { key: 'Escape' });
  press(32);
  await waitFor(() => expect(container.querySelector('.info')).toBeTruthy());
});

test('a zone row zooms to the circle and lists who is in it', async () => {
  serve(people([phone('iPhone Anna', minutesAgo(2))], ['Anna Berger']));
  const { container } = render(MapWidget, props());
  const row = await screen.findByRole('button', { name: /^Wohnung/ });
  await fireEvent.click(row);
  expect(fake.state.fitBounds).toHaveBeenCalled();
  const info = container.querySelector('.info')!;
  expect(info.textContent).toContain('Wohnung');
  expect(info.textContent).toContain('100 m');
  expect(info.textContent).toContain('Anna Berger');
});

test('live: a marker moves only for a new report, never for the same one again', async () => {
  const anna = phone('iPhone Anna', minutesAgo(2));
  const all = people([anna], ['Anna Berger']);
  serve(all);
  render(MapWidget, props());
  await waitFor(() => expect(fake.state.live().length).toBe(1));
  expect(fake.state.live()[0].setLatLng).not.toHaveBeenCalled();
  // The same report arrives again over the stream: nothing moves.
  const loc = anna.capabilities.find((c) => c.key === 'location')!;
  const same = { capability_id: loc.id, device_id: anna.id, availability: 'available', reported: loc.state.reported, desired: null, pending: false, reported_at: loc.state.reported_at };
  live.push(new Map([[loc.id, same]]));
  await new Promise((r) => setTimeout(r, 20));
  expect(fake.state.live()[0].setLatLng).not.toHaveBeenCalled();
  // A new report: the marker moves once.
  const next = { ...same, reported: { latitude: 50.942, longitude: 6.959, accuracy_m: 8, timestamp: minutesAgo(1) }, reported_at: minutesAgo(1) };
  live.push(new Map([[loc.id, next]]));
  await waitFor(() => expect(fake.state.live()[0].setLatLng).toHaveBeenCalledTimes(1));
  expect(fake.state.live()[0].latlng).toEqual([50.942, 6.959]);
  expect(fake.state.live()).toHaveLength(1);
});

test('layers: buttons with aria-pressed; devices of nobody are off while people exist and on without people', async () => {
  const anna = phone('iPhone Anna', minutesAgo(2));
  const tablet = phone('Tablet Flur', minutesAgo(5));
  serve([...people([anna], ['Anna Berger']), tablet]);
  render(MapWidget, props());
  const persons = await screen.findByRole('button', { name: 'Personen', pressed: true });
  expect(screen.getByRole('button', { name: 'Zonen', pressed: true })).toBeTruthy();
  const devices = screen.getByRole('button', { name: 'Geräte', pressed: false });
  await fireEvent.click(devices);
  expect(screen.getByRole('button', { name: 'Geräte', pressed: true })).toBeTruthy();
  await fireEvent.click(persons);
  expect(screen.getByRole('button', { name: 'Personen', pressed: false })).toBeTruthy();
  cleanup();
  serve([tablet]);
  render(MapWidget, props());
  expect(await screen.findByRole('button', { name: 'Geräte', pressed: true })).toBeTruthy();
  cleanup();
  serve([...people([anna], ['Anna Berger']), tablet]);
  render(MapWidget, props({ show_devices: true, show_persons: false }));
  expect(await screen.findByRole('button', { name: 'Geräte', pressed: true })).toBeTruthy();
  expect(screen.getByRole('button', { name: 'Personen', pressed: false })).toBeTruthy();
});

test('controls: zoom in/out and show all; names for assistive technology', async () => {
  serve(people([phone('iPhone Anna', minutesAgo(2))], ['Anna Berger']));
  const { container } = render(MapWidget, props());
  await ready();
  await fireEvent.click(screen.getByRole('button', { name: 'Vergrößern' }));
  await fireEvent.click(screen.getByRole('button', { name: 'Verkleinern' }));
  expect(fake.state.zoomIn).toHaveBeenCalledTimes(1);
  expect(fake.state.zoomOut).toHaveBeenCalledTimes(1);
  const before = fake.state.fitBounds.mock.calls.length;
  await fireEvent.click(screen.getByRole('button', { name: 'Alles zeigen' }));
  expect(fake.state.fitBounds.mock.calls.length).toBe(before + 1);
  expect(container.querySelector('.canvas')!.getAttribute('aria-label')).toBe('Karte mit den Standorten von Personen, Geräten und Zonen');
});

test('stale position: dimmed and "zuletzt …"; a person without any position stays in the list only', async () => {
  const old = phone('iPhone Anna', new Date(NOW.getTime() - 30 * 3600_000).toISOString());
  const none = dev('iPhone Ben', [cap('presence', 'presence', 'binary_sensor', { on: false })]);
  serve(people([old, none], ['Anna Berger', 'Ben Berger']));
  const { container } = render(MapWidget, props());
  await waitFor(() => expect(container.querySelectorAll('.list li').length).toBeGreaterThan(1));
  const rows = [...container.querySelectorAll('.list li')].map((x) => x.textContent!.replace(/\s+/g, ' '));
  expect(rows[0]).toContain('zuletzt vor 30 Std.');
  expect(rows[1]).toContain('Kein Standort');
  expect(container.querySelectorAll('.list li button').length).toBeGreaterThanOrEqual(1);
  expect(container.querySelector('.list li .plain')).toBeTruthy();
  await waitFor(() => expect(fake.state.live().length).toBe(1)); // Ben has none
});

test('no locations and no zones: the empty text; the map still works', async () => {
  serve([], config({ zones: [] }));
  const { container } = render(MapWidget, props());
  await waitFor(() => expect(container.querySelector('.notice.empty')).toBeTruthy());
  expect(container.querySelector('.notice.empty')!.textContent).toContain('Noch keine Standorte');
});

test('map switched off: no tiles, a note; the list stays', async () => {
  serve(people([phone('iPhone Anna', minutesAgo(2))], ['Anna Berger']), config({ enabled: false }));
  const { container } = render(MapWidget, props());
  await waitFor(() => expect(container.querySelector('.notice')!.textContent).toContain('ausgeschaltet'));
  expect(fake.state.tiles).toEqual([]);
  expect(container.querySelectorAll('.list li').length).toBeGreaterThan(0);
});

test('without the zone endpoint (not allowed to see zones) the people are still shown', async () => {
  serve(people([phone('iPhone Anna', minutesAgo(2))], ['Anna Berger']), 'fail');
  const { container } = render(MapWidget, props());
  await waitFor(() => expect(container.querySelectorAll('.list .name').length).toBeGreaterThan(0));
  expect(container.textContent).toContain('Anna Berger');
  expect(container.textContent).toContain('Keine Zonen');
  await waitFor(() => expect(fake.state.live().length).toBe(1));
});

test('only administrators (not in kiosk mode) get the link to edit zones', async () => {
  serve(people([phone('iPhone Anna', minutesAgo(2))], ['Anna Berger']));
  const first = render(MapWidget, props());
  await waitFor(() => expect(first.container.querySelectorAll('.list li').length).toBeGreaterThan(0));
  expect(first.container.querySelector('.edit-zones')).toBeNull();
  cleanup();
  app.set({ me: { is_admin: true, client: { kiosk: false } } } as never);
  const admin = render(MapWidget, props());
  await waitFor(() => expect(admin.container.querySelector('.edit-zones')).toBeTruthy());
  expect(admin.container.querySelector('.edit-zones')!.getAttribute('href')).toBe('/admin/areas/zones');
  cleanup();
  app.set({ me: { is_admin: true, client: { kiosk: true } } } as never);
  const kiosk = render(MapWidget, props());
  await waitFor(() => expect(kiosk.container.querySelectorAll('.list li').length).toBeGreaterThan(0));
  expect(kiosk.container.querySelector('.edit-zones')).toBeNull();
});

test('options: no list; start at the home; english texts', async () => {
  serve(people([phone('iPhone Anna', minutesAgo(2))], ['Anna Berger']));
  const noList = render(MapWidget, props({ show_list: false }));
  await ready();
  expect(noList.container.querySelector('.list')).toBeNull();
  cleanup();
  fake.state.fitBounds.mockClear();
  render(MapWidget, props({ start: 'home' }));
  await waitFor(() => expect(fake.state.fitBounds).toHaveBeenCalled());
  const [b] = fake.state.fitBounds.mock.calls[0];
  expect(b[0][0]).toBeLessThan(50.9413);
  expect(b[1][0]).toBeGreaterThan(50.9413);
  expect(Math.abs(b[1][0] - b[0][0])).toBeLessThan(0.01); // the home circle, not all
  cleanup();
  locale.set('en');
  render(MapWidget, props());
  expect(await screen.findByRole('button', { name: 'Zoom in' })).toBeTruthy();
  expect(screen.getAllByText('People').length).toBeGreaterThan(0);
});
