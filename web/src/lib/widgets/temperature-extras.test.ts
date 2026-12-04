// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, render, waitFor } from '@testing-library/svelte';
import { analyze, build, draftOf, validate } from '$lib/admin/schema';
import type { Capability, Device } from '$lib/devices';
import { locale, t } from '$lib/i18n';
import { PALETTE, paletteVar } from '$lib/palette';
import specs from './builtin-specs.json';
import TemperatureList from './builtin/TemperatureList.svelte';
import { deviceChoices } from './choices';
import type { WidgetHost, WidgetProps } from './contract';
import { entryColor } from './display';
import { cachedHistory, clearHistoryCache } from './history-cache';
import { temperatureGroups } from './home-data';

const api = vi.hoisted(() => ({ devices: [] as unknown[], history: {} as Record<string, unknown[]>, calls: [] as string[], request: vi.fn() }));
vi.mock('$lib/api', async (orig) => ({ ...(await orig<typeof import('$lib/api')>()), request: api.request }));
vi.mock('$lib/ws', () => ({
  states: { subscribe: (run: (m: Map<string, unknown>) => void) => (run(new Map()), () => {}) },
  subscribe: () => {},
  unsubscribe: () => {},
  onAccessChanged: () => () => {},
  onDeviceChanged: () => () => {},
  onReconnected: () => () => {}
}));

let n = 0;
function cap(key: string, display_type: string, reported: unknown, over: Partial<Capability> = {}): Capability {
  return {
    id: `x${++n}`,
    device_id: 'd',
    key,
    name: '',
    type: 'sensor',
    display_type,
    security_relevant: false,
    require_pin: false,
    confirms_state: false,
    attributes: {},
    level: 'view',
    state: { availability: 'available', reported, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false },
    commands: [],
    ...over
  };
}
function dev(name: string, caps: Capability[], area = 'Wohnzimmer'): Device {
  const id = `dev-${++n}`;
  return { id, name, area: { id: `a-${area}`, name: area, position: 0 }, manufacturer: '', model: '', category: '', is_group: false, capabilities: caps.map((c) => ({ ...c, device_id: id })) };
}
const host = { t: (k: string, p?: Record<string, string | number>) => t(k, p), locale: 'de' } as unknown as WidgetHost;
const props = (config: Record<string, unknown> = {}): WidgetProps => ({ config, bound: [], size: { w: 4, h: 4 }, formFactor: 'desktop', readOnly: false, host });
const hist = (values: number[]) => values.map((v, i) => ({ ts: new Date(Date.UTC(2026, 11, 4, i)).toISOString(), availability: 'available', reported: { value: v } }));

beforeEach(() => {
  locale.set('de');
  clearHistoryCache();
  api.calls = [];
  api.history = {};
  api.devices = [];
  api.request.mockReset();
  api.request.mockImplementation(async (_m: string, path: string) => {
    if (path === '/devices') return { devices: api.devices };
    const m = /^\/capabilities\/([^/]+)\/history/.exec(path);
    if (m) {
      api.calls.push(`${m[1]}|${/from=([^&]+)/.exec(path)?.[1] ? 'r' : ''}`);
      return { points: api.history[m[1]] ?? [] };
    }
    throw new Error(`unexpected ${path}`);
  });
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

test('the palette is fixed: names map to design tokens, anything else is refused', () => {
  expect(PALETTE).toHaveLength(12);
  expect(paletteVar('teal')).toBe('var(--color-tile-teal)');
  expect(paletteVar('#ff0000')).toBeUndefined();
  expect(paletteVar('url(x)')).toBeUndefined();
  expect(paletteVar(undefined)).toBeUndefined();
  expect(entryColor({ colors: { a: 'red', b: 'javascript:1', c: 5 } }, 'a')).toBe('var(--color-tile-red)');
  expect(entryColor({ colors: { a: 'red', b: 'javascript:1', c: 5 } }, 'b')).toBeUndefined();
  expect(entryColor({}, 'a')).toBeUndefined();
});

test('colors map in the settings form: colour per entry, only palette values', () => {
  const schema = (specs as { type: string; config_schema: unknown }[]).find((s) => s.type === 'temperature_list')!.config_schema;
  const fields = analyze(schema, {}, { entry: [{ value: 'a', label: 'Wohnzimmer' }] })!;
  const f = fields.find((x) => x.name === 'colors')!;
  expect(f.kind).toBe('map');
  expect(f.mapKind).toBe('color');
  expect(draftOf(fields, { colors: { a: 'blue' } }).colors).toEqual({ a: 'blue' });
  expect(validate(fields, { ...draftOf(fields, {}), colors: { a: 'blue' } }).colors).toBeUndefined();
  expect(validate(fields, { ...draftOf(fields, {}), colors: { a: '#fff' } }).colors).toBeTruthy();
  expect(build(fields, { ...draftOf(fields, {}), colors: { a: 'green', b: '' } }, {}).colors).toEqual({ a: 'green' });
});

test('include_ids may name humidity and pressure sensors; without include only temperatures', () => {
  const t1 = cap('t', 'temperature', { value: 21 });
  const h1 = cap('h', 'humidity', { value: 48 });
  const p1 = cap('p', 'pressure', { value: 1013 });
  const d = dev('Wetterstation', [t1, h1, p1]);
  const ids = d.capabilities.map((c) => c.id);
  const rows = (cfg: Record<string, unknown>) => temperatureGroups([d], () => undefined, cfg).flatMap((g) => g.rows);
  expect(rows({}).map((r) => r.kind)).toEqual(['temperature']);
  const picked = rows({ include_ids: [ids[2], ids[1]] });
  expect(picked.map((r) => [r.kind, r.value, r.unit])).toEqual([
    ['humidity', 48, '%'],
    ['pressure', 1013, 'hPa']
  ]);
  expect(picked.every((r) => r.humidity === null)).toBe(true);
  expect(rows({ include_ids: [ids[0]] })[0].humidity).toBe(48);
  // exclude still wins; a non-measure sensor is never listed
  expect(rows({ include_ids: ids, exclude_ids: [ids[1]] }).map((r) => r.kind).sort()).toEqual(['pressure', 'temperature']);
  const choices = deviceChoices([d])['measure-capability'];
  expect(choices.map((c) => c.value).sort()).toEqual([...ids].sort());
  expect(choices.find((c) => c.value === ids[1])!.label).toContain('Luftfeuchte');
});

test('cachedHistory: one request per capability and range, shared and limited in parallel', async () => {
  const release: (() => void)[] = [];
  let inFlight = 0;
  let peak = 0;
  api.request.mockImplementation(async (_m: string, path: string) => {
    inFlight++;
    peak = Math.max(peak, inFlight);
    await new Promise<void>((r) => release.push(r));
    inFlight--;
    return { points: [{ ts: path, availability: 'available', reported: { value: 1 } }] };
  });
  const ps = ['a', 'b', 'c', 'd', 'e'].map((id) => cachedHistory(id, '24h'));
  const again = cachedHistory('a', '24h');
  expect(again).toBe(ps[0]);
  await Promise.resolve();
  await Promise.resolve();
  await new Promise((r) => setTimeout(r, 0));
  expect(peak).toBeLessThanOrEqual(3);
  while (release.length > 0) {
    release.shift()!();
    await new Promise((r) => setTimeout(r, 0));
  }
  await Promise.all(ps);
  expect(api.request).toHaveBeenCalledTimes(5);
  expect(peak).toBe(3);
});

test('cachedHistory: expires after ten minutes and does not cache failures', async () => {
  await cachedHistory('a', '1h', 1_000);
  await cachedHistory('a', '1h', 1_000 + 9 * 60_000);
  expect(api.request).toHaveBeenCalledTimes(1);
  await cachedHistory('a', '1h', 1_000 + 11 * 60_000);
  expect(api.request).toHaveBeenCalledTimes(2);
  api.request.mockRejectedValueOnce(new Error('boom'));
  await expect(cachedHistory('b', '24h')).rejects.toThrow('boom');
  await expect(cachedHistory('b', '24h')).resolves.toEqual([]);
});

test('TemperatureList: sparkline and colour per entry; the 24 h history is only fetched with the option and when on screen', async () => {
  const t1 = cap('t', 'temperature', { value: 22 });
  const d = dev('Wohnzimmer', [t1]);
  api.devices = [d];
  api.history = { [d.capabilities[0].id]: hist([19, 20, 22, 21, 23]) };

  // without the option: no 24 h request
  const plain = render(TemperatureList, props());
  await waitFor(() => expect(plain.container.querySelectorAll('li').length).toBe(1));
  expect(plain.container.querySelector('[data-testid="sparkline"]')).toBeNull();
  const rangeOf = () => api.request.mock.calls.filter((c) => String(c[1]).includes('/history')).map((c) => String(c[1]));
  const hours = (path: string) => {
    const q = new URLSearchParams(path.split('?')[1]);
    return (Date.parse(q.get('to')!) - Date.parse(q.get('from')!)) / 3_600_000;
  };
  expect(rangeOf().every((p) => hours(p) <= 1.01)).toBe(true);
  plain.unmount();

  // with the option, but offscreen: still nothing
  let visible: (v: boolean) => void = () => {};
  vi.stubGlobal(
    'IntersectionObserver',
    class {
      constructor(cb: (e: { isIntersecting: boolean }[]) => void) {
        visible = (v) => cb([{ isIntersecting: v }]);
      }
      observe() {}
      disconnect() {}
    }
  );
  clearHistoryCache();
  api.request.mockClear();
  const { container } = render(TemperatureList, props({ show_sparkline: true, show_trend: false, colors: { [d.capabilities[0].id]: 'teal', bogus: 'hotpink' } }));
  await waitFor(() => expect(container.querySelectorAll('li').length).toBe(1));
  expect(rangeOf()).toHaveLength(0);
  visible(true);
  await waitFor(() => expect(container.querySelector('[data-testid="sparkline"] path')).toBeTruthy());
  expect(rangeOf().some((p) => hours(p) > 23)).toBe(true);
  expect(container.querySelector('li')!.getAttribute('style')).toContain('--color-tile-teal');
  expect(container.querySelector('.dot')).toBeTruthy();
});

test('TemperatureList: humidity row from include_ids is shown with its unit', async () => {
  const h1 = cap('h', 'humidity', { value: 48 });
  const d = dev('Wetterstation', [cap('t', 'temperature', { value: 21 }), h1]);
  api.devices = [d];
  const { container } = render(TemperatureList, props({ include_ids: [d.capabilities[1].id], show_trend: false }));
  await waitFor(() => expect(container.querySelectorAll('li').length).toBe(1));
  expect(container.querySelector('.value')!.textContent).toBe('48 %');
});
