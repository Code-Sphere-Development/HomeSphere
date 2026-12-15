// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, render, screen, waitFor, within } from '@testing-library/svelte';
import { batteryRows } from '$lib/battery';
import type { Capability, Device } from '$lib/devices';
import { locale, t } from '$lib/i18n';
import type { CapState as WsCapState } from '$lib/ws';
import { aggregated } from './aggregate';
import { registerBuiltins } from './builtin';
import BatteryList from './builtin/BatteryList.svelte';
import InfoWeather from './builtin/InfoWeather.svelte';
import OpeningList from './builtin/OpeningList.svelte';
import Presence from './builtin/Presence.svelte';
import TemperatureList from './builtin/TemperatureList.svelte';
import Weather from './builtin/Weather.svelte';
import { deviceChoices } from './choices';
import type { WidgetHost, WidgetProps } from './contract';
import { openingRows, presenceEntries, presenceRows, temperatureGroups, trendOf, upcomingDays, upcomingHours, weatherView } from './home-data';
import { clearHistoryCache } from './history-cache';
import { createRegistry } from './registry';
import { weatherIcon } from './weather-icons';

const api = vi.hoisted(() => ({ devices: [] as unknown[], history: {} as Record<string, unknown[]>, request: vi.fn() }));
vi.mock('$lib/api', async (orig) => ({ ...(await orig<typeof import('$lib/api')>()), request: api.request }));
const live = vi.hoisted(() => ({ map: new Map<string, unknown>() }));
vi.mock('$lib/ws', () => ({
  states: { subscribe: (run: (m: Map<string, unknown>) => void) => (run(live.map), () => {}) },
  subscribe: () => {},
  unsubscribe: () => {},
  onAccessChanged: () => () => {},
  onDeviceChanged: () => () => {},
  onReconnected: () => () => {}
}));

let n = 0;
function cap(key: string, display_type: string, type: string, reported: unknown, over: Partial<Capability> = {}): Capability {
  const id = `c${++n}`;
  return {
    id,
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
    state: { availability: 'available', reported, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false },
    commands: [],
    ...over
  };
}
const withTime = (c: Capability, at: string): Capability => ({ ...c, state: { ...c.state, reported_at: at } });
function dev(name: string, caps: Capability[], area: string | null = null): Device {
  const id = `dev-${++n}`;
  return {
    id,
    name,
    area: area ? { id: `a-${area}`, name: area, position: 0 } : null,
    manufacturer: '',
    model: '',
    category: '',
    is_group: false,
    capabilities: caps.map((c) => ({ ...c, device_id: id }))
  };
}

const host = { t: (k: string, p?: Record<string, string | number>) => t(k, p), get locale() { return locale_(); } } as unknown as WidgetHost;
let current: 'de' | 'en' = 'de';
const locale_ = () => current;
const props = (config: Record<string, unknown> = {}): WidgetProps => ({ config, bound: [], size: { w: 4, h: 4 }, formFactor: 'desktop', readOnly: false, host });
const tr = (k: string, p?: Record<string, string | number>) => t(k, p);

function serve(devices: Device[], history: Record<string, unknown[]> = {}) {
  api.devices = devices;
  api.history = history;
}

beforeEach(() => {
  current = 'de';
  locale.set('de');
  live.map = new Map();
  serve([]);
  api.request.mockImplementation(async (_m: string, path: string) => {
    if (path === '/devices') return { devices: api.devices };
    const m = /^\/capabilities\/([^/]+)\/history/.exec(path);
    if (m) return { points: api.history[m[1]] ?? [] };
    throw new Error(`unexpected ${path}`);
  });
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

// ------------------------------------------------------------- pure data

const weatherCap = (extra: Record<string, unknown> = {}, reported: Record<string, unknown> = {}) =>
  cap('weather', 'sensor', 'sensor', {
    value: 'rain',
    temperature: 7.4,
    apparent_temperature: 4.9,
    humidity: 81,
    wind_speed: 14.2,
    is_day: true,
    ...reported
  }, {
    attributes: {
      weather_contract: 1,
      location_name: 'Zuhause',
      attribution: 'Wetterdaten: Open-Meteo.com (CC BY 4.0)',
      value_labels: { rain: { de: 'Regen', en: 'Rain' }, clear: { de: 'Klar', en: 'Clear' } },
      forecast_daily: [
        { date: '2026-12-04', condition: 'snow', temp_max: 1, temp_min: -2, precipitation_probability: 60 },
        { date: '2026-12-03', condition: 'rain', temp_max: 8.1, temp_min: 2.3, precipitation_probability: 80 },
        { date: '2026-12-05', condition: 'clear', temp_max: 3, temp_min: -4, precipitation_probability: 5 },
        { date: '2026-12-06', condition: 'bogus', temp_max: 4, temp_min: 0, precipitation_probability: 0 }
      ],
      forecast_hourly: [
        { time: '2026-12-03T11:00:00Z', condition: 'cloudy', temperature: 6, precipitation_probability: 40, is_day: true },
        { time: '2026-12-03T12:00:00Z', condition: 'clear', temperature: 7, precipitation_probability: 0, is_day: false },
        { time: '2026-12-03T13:00:00Z', condition: 'rain', temperature: 5, precipitation_probability: 90, is_day: false }
      ],
      ...extra
    }
  });

test('weatherView follows the contract: sorted days, unknown condition, labels per language', () => {
  const c = weatherCap();
  const v = weatherView(c, c.state, 'de', tr);
  expect(v.daily.map((d) => d.date)).toEqual(['2026-12-03', '2026-12-04', '2026-12-05', '2026-12-06']);
  expect(v.daily[3].condition).toBe('unknown');
  expect(v).toMatchObject({ condition: 'rain', conditionLabel: 'Regen', temperature: 7.4, apparent: 4.9, humidity: 81, wind: 14.2, location: 'Zuhause' });
  expect(weatherView(c, c.state, 'en', tr).conditionLabel).toBe('Rain');
  // A condition without a plugin label falls back to the built-in text.
  const s = { ...c.state, reported: { value: 'fog' } };
  expect(weatherView(c, s, 'de', tr).conditionLabel).toBe('Nebel');
  // Forecasts in the state win over the attributes.
  const s2 = { ...c.state, reported: { value: 'rain', forecast_daily: [{ date: '2026-12-09', condition: 'snow' }] } };
  expect(weatherView(c, s2, 'de', tr).daily.map((d) => d.date)).toEqual(['2026-12-09']);
});

test('upcoming days drop the past and cut to n; hours start with the current one', () => {
  const c = weatherCap();
  const v = weatherView(c, c.state, 'de', tr);
  expect(upcomingDays(v.daily, new Date(2026, 11, 4, 9), 2).map((d) => d.date)).toEqual(['2026-12-04', '2026-12-05']);
  expect(upcomingHours(v.hourly, new Date('2026-12-03T11:50:00Z'), 5).map((h) => h.condition)).toEqual(['clear', 'rain']);
});

test('weather icons: day and night variants, every condition has a symbol', () => {
  expect(weatherIcon('clear', true)).not.toBe(weatherIcon('clear', false));
  expect(weatherIcon('partly_cloudy', true)).not.toBe(weatherIcon('partly_cloudy', false));
  const icons = ['clear', 'partly_cloudy', 'cloudy', 'fog', 'drizzle', 'rain', 'heavy_rain', 'freezing_rain', 'snow', 'sleet', 'showers', 'snow_showers', 'thunderstorm', 'hail', 'windy', 'unknown'] as const;
  for (const c of icons) expect(weatherIcon(c)).toMatch(/^M/);
});

test('presence rows: persons and app devices, home first then by name, anyone left out', () => {
  const person = (name: string, on: boolean | undefined, extra = {}) =>
    cap(`person:${name}`, 'presence', 'binary_sensor', on === undefined ? null : { on, ...extra }, { name, ...(on === undefined ? { state: { ...cap('x', 'x', 'x', null).state, availability: 'unavailable' } } : {}) });
  const presence = dev('Anwesenheit', [
    person('Zoe', false),
    person('Anna', true, { uncertain: true }),
    person('Ben', true),
    cap('anyone', 'presence', 'binary_sensor', { on: true }, { name: 'Jemand zu Hause' }),
    person('Chris', undefined)
  ]);
  const phone = dev('Annas iPhone', [
    withTime(cap('presence', 'presence', 'binary_sensor', { on: true }), '2026-12-03T08:00:00Z'),
    cap('zone', 'sensor', 'sensor', { value: 'home' }, { attributes: { value_labels: { home: 'Zuhause' } } })
  ]);
  const rows = presenceRows([presence, phone], () => undefined);
  expect(rows.map((r) => [r.name, r.kind])).toEqual([
    ['Anna', 'home'],
    ['Annas iPhone', 'home'],
    ['Ben', 'home'],
    ['Zoe', 'away'],
    ['Chris', 'unknown']
  ]);
  expect(rows.find((r) => r.name === 'Annas iPhone')).toMatchObject({ zone: 'Zuhause', person: false, since: '2026-12-03T08:00:00Z' });
  expect(rows[0].uncertain).toBe(true);
  expect(presenceRows([presence, phone], () => undefined, { devices: false }).map((r) => r.name)).toEqual(['Anna', 'Ben', 'Zoe', 'Chris']);
  // The live state wins.
  const zoe = presence.capabilities.find((c) => c.name === 'Zoe')!;
  const liveState = { capability_id: zoe.id, device_id: presence.id, availability: 'available', reported: { on: true }, desired: null, pending: false } satisfies WsCapState;
  expect(presenceRows([presence], (id) => (id === zoe.id ? liveState : undefined)).find((r) => r.name === 'Zoe')!.kind).toBe('home');
});

test('temperature groups: rooms by name, no room last, sensors by name, humidity of the same device, filters', () => {
  const t = (name: string, area: string | null, v: number, humidity?: number, extra: Partial<Capability> = {}) =>
    dev(name, [cap('t', 'temperature', 'sensor', { value: v }, { attributes: { unit: '°C' }, ...extra }), ...(humidity === undefined ? [] : [cap('h', 'humidity', 'sensor', { value: humidity })])], area);
  const devices = [t('Sensor B', 'Küche', 21, 50), t('Sensor A', 'Küche', 20), t('Keller', null, 12), t('Bad', 'Bad', 24.5, 61), t('Aus', 'Bad', 0, undefined, { state: { ...cap('x', 'x', 'x', null).state, availability: 'unavailable' } })];
  const g = temperatureGroups(devices, () => undefined, {});
  expect(g.map((x) => x.area)).toEqual(['Bad', 'Küche', '']);
  expect(g[0].rows.map((r) => [r.name, r.value, r.humidity])).toEqual([
    ['Aus', null, null],
    ['Bad', 24.5, 61]
  ]);
  expect(g[1].rows.map((r) => r.name)).toEqual(['Sensor A', 'Sensor B']);
  expect(g[1].rows[1].humidity).toBe(50);
  expect(temperatureGroups(devices, () => undefined, { area_ids: ['a-Küche'] }).map((x) => x.area)).toEqual(['Küche']);
  const keller = devices[2].capabilities[0].id;
  expect(temperatureGroups(devices, () => undefined, { include_ids: [keller] }).flatMap((x) => x.rows.map((r) => r.name))).toEqual(['Keller']);
  expect(temperatureGroups(devices, () => undefined, { exclude_ids: [keller] }).map((x) => x.area)).toEqual(['Bad', 'Küche']);
});

test('trend: rising, falling, steady; nothing without history', () => {
  const pts = (vs: number[]) => vs.map((v, i) => ({ ts: String(i), availability: 'available', reported: { value: v } }));
  expect(trendOf(pts([19, 19.5, 20, 21]), 21.5)).toBe('up');
  expect(trendOf(pts([22, 21.5, 21, 20.5]), 20)).toBe('down');
  expect(trendOf(pts([20, 20.1, 20, 20.2]), 20.1)).toBe('flat');
  expect(trendOf(pts([20]), 20)).toBeNull();
  expect(trendOf(pts([20, 21]), null)).toBeNull();
});

test('opening rows: open first (longest open first), then closed by room and name, unknown last', () => {
  const o = (name: string, type: 'door' | 'window', area: string | null, on: boolean | undefined, at: string | null = null) =>
    dev(name, [{ ...cap('o', type, 'binary_sensor', on === undefined ? null : { on }, on === undefined ? { state: { ...cap('x', 'x', 'x', null).state, availability: 'unavailable' } } : {}), state: { ...cap('o', type, 'binary_sensor', { on }).state, reported_at: at, ...(on === undefined ? { availability: 'unavailable', reported: null } : {}) } }], area);
  const devices = [
    o('Bad Fenster', 'window', 'Bad', false),
    o('Küche Fenster', 'window', 'Küche', true, '2026-12-03T10:00:00Z'),
    o('Haustür', 'door', 'Flur', true, '2026-12-03T07:00:00Z'),
    o('Keller', 'window', null, false),
    o('Garage', 'door', 'Garage', undefined),
    o('Atrium', 'door', 'Atrium', false)
  ];
  const rows = openingRows(devices, () => undefined, {});
  expect(rows.map((r) => [r.name, r.state])).toEqual([
    ['Haustür', 'open'],
    ['Küche Fenster', 'open'],
    ['Atrium', 'closed'],
    ['Bad Fenster', 'closed'],
    ['Keller', 'closed'],
    ['Garage', 'unknown']
  ]);
  expect(openingRows(devices, () => undefined, { area_ids: ['a-Bad'] }).map((r) => r.name)).toEqual(['Bad Fenster']);
  // Other binary sensors are no openings.
  expect(openingRows([dev('Bewegung', [cap('m', 'motion', 'binary_sensor', { on: true })])], () => undefined, {})).toEqual([]);
});

test('battery rows: custom limits and the charging state of the same device', () => {
  const d = dev('Handy', [cap('battery', 'battery', 'sensor', { value: 45 }), cap('battery_state', 'sensor', 'sensor', { value: 'charging' })]);
  const plain = dev('Sensor', [cap('battery', 'battery', 'sensor', { value: 30 })]);
  const rows = batteryRows([d, plain], () => undefined, { warning: 50, problem: 35 });
  expect(rows.map((r) => [r.name, r.level, r.charging])).toEqual([
    ['Sensor', 'problem', null],
    ['Handy', 'warning', 'charging']
  ]);
  // Defaults stay those of the core.
  expect(batteryRows([plain])[0].level).toBe('ok');
});

test('the presence chip counts persons, not their phones, and never "anyone"', () => {
  const people = dev('Anwesenheit', [cap('person:1', 'presence', 'binary_sensor', { on: true }, { name: 'Anna' }), cap('anyone', 'presence', 'binary_sensor', { on: true })]);
  const phone = dev('iPhone', [cap('presence', 'presence', 'binary_sensor', { on: true })]);
  expect(aggregated({ type: 'info_count', config: { display_type: 'presence' } }, [people, phone]).map((b) => b.device.name)).toEqual(['Anwesenheit']);
  // Without persons the devices count.
  expect(aggregated({ type: 'info_count', config: { display_type: 'presence' } }, [phone]).map((b) => b.device.name)).toEqual(['iPhone']);
});

test('device choices: rooms, weather and temperature capabilities, sorted by name', () => {
  const w = dev('Wetter Zuhause', [weatherCap()]);
  const a = dev('Sensor', [cap('t', 'temperature', 'sensor', { value: 1 })], 'Küche');
  const b = dev('Sensor', [cap('t', 'temperature', 'sensor', { value: 1 })], 'Bad');
  const c = deviceChoices([w, a, b]);
  expect(c.area.map((x) => x.label)).toEqual(['Bad', 'Küche']);
  expect(c['weather-capability']).toEqual([{ value: w.capabilities[0].id, label: 'Wetter Zuhause (Zuhause)' }]);
  expect(c['temperature-capability'].map((x) => x.label)).toEqual(['Bad: Sensor', 'Küche: Sensor']);
});

test('the new widget types are registered, the chips only in the subheader', () => {
  const r = createRegistry();
  registerBuiltins(r);
  for (const type of ['weather', 'presence', 'temperature_list', 'opening_list']) {
    const w = r.getWidget(type)!;
    expect(w.spec.binding).toBe('none');
    expect(w.spec.zone).toBeUndefined();
    expect(w.spec.title.de && w.spec.title.en).toBeTruthy();
  }
  expect(r.getWidget('info_weather')!.spec.zone).toBe('subheader');
  expect(r.getWidget('weather')!.spec.configSchema).toMatchObject({ properties: { capability_id: { format: 'weather-capability' } } });
});

// ------------------------------------------------------------- components

function setWeather(extra: Record<string, unknown> = {}, reported: Record<string, unknown> = {}) {
  const w = dev('Wetter', [weatherCap(extra, reported)]);
  serve([w]);
  return w;
}

test('Weather shows current conditions, the days from today and the attribution', async () => {
  vi.useFakeTimers({ toFake: ['Date'] });
  vi.setSystemTime(new Date(2026, 11, 3, 12, 0));
  setWeather();
  const { container } = render(Weather, props({ days: 3 }));
  await waitFor(() => expect(screen.getByText('7,4 °C')).toBeTruthy());
  expect(screen.getByText(/Regen · Zuhause/)).toBeTruthy();
  expect(screen.getByText('4,9 °C')).toBeTruthy(); // feels like
  expect(screen.getByText('81 %')).toBeTruthy();
  expect(screen.getByText('14 km/h')).toBeTruthy();
  const rows = [...container.querySelectorAll('.days li')].map((li) => li.textContent!.replace(/\s+/g, ' ').trim());
  expect(rows).toHaveLength(3);
  expect(rows[0]).toContain('Heute');
  expect(rows[0]).toContain('80 %');
  expect(rows[0]).toContain('8°');
  expect(rows[0]).toContain('2°');
  expect(rows[1]).toContain('Morgen');
  expect(container.querySelector('.hours')).toBeNull();
  expect(screen.getByText('Wetterdaten: Open-Meteo.com (CC BY 4.0)')).toBeTruthy();
});

test('Weather: hourly strip on demand, clamps the days, picks the configured capability', async () => {
  vi.useFakeTimers({ toFake: ['Date'] });
  vi.setSystemTime(new Date('2026-12-03T11:20:00Z'));
  const w = setWeather();
  const other = dev('Zweiter Ort', [cap('weather', 'sensor', 'sensor', { value: 'snow', temperature: -3 }, { attributes: { weather_contract: 1 } })]);
  serve([w, other]);
  const { container, unmount } = render(Weather, props({ days: 99, show_hourly: true }));
  await waitFor(() => expect(container.querySelector('.hours')).not.toBeNull());
  expect(container.querySelectorAll('.hours li').length).toBeGreaterThan(0);
  expect(container.querySelectorAll('.days li').length).toBeLessThanOrEqual(7);
  unmount();
  render(Weather, props({ capability_id: other.capabilities[0].id }));
  await waitFor(() => expect(screen.getByText('-3 °C')).toBeTruthy());
});

test('Weather: no weather service, and English texts', async () => {
  serve([dev('Lampe', [cap('x', 'light', 'light', { on: true })])]);
  const { unmount } = render(Weather, props());
  await waitFor(() => expect(screen.getByText('Kein Wetterdienst eingerichtet.')).toBeTruthy());
  unmount();
  vi.useFakeTimers({ toFake: ['Date'] });
  vi.setSystemTime(new Date(2026, 11, 3, 12, 0));
  setWeather();
  locale.set('en');
  current = 'en';
  render(Weather, props({ days: 2 }));
  await waitFor(() => expect(screen.getByText(/Rain · Zuhause/)).toBeTruthy());
  expect(screen.getByText('Feels like')).toBeTruthy();
  expect(screen.getByText('Today')).toBeTruthy();
  expect(screen.getByText('Tomorrow')).toBeTruthy();
});

test('InfoWeather shows temperature and condition of the weather capability', async () => {
  setWeather();
  const { container } = render(InfoWeather, props());
  await waitFor(() => expect(container.textContent).toContain('7,4 °C'));
  expect(container.textContent).toContain('Regen');
});

test('Presence lists home first with initials, zone and since; empty state; persons only', async () => {
  vi.useFakeTimers({ toFake: ['Date'] });
  vi.setSystemTime(new Date('2026-12-03T12:00:00'));
  const people = dev('Anwesenheit', [
    cap('person:z', 'presence', 'binary_sensor', { on: false }, { name: 'Zoe Zett' }),
    withTime(cap('person:a', 'presence', 'binary_sensor', { on: true }, { name: 'Anna Berg' }), new Date('2026-12-03T08:15:00').toISOString())
  ]);
  const phone = dev('Annas iPhone', [cap('presence', 'presence', 'binary_sensor', { on: false }), cap('zone', 'sensor', 'sensor', { value: 'work' }, { attributes: { value_labels: { work: 'Arbeit' } } })]);
  serve([people, phone]);
  const { container, unmount } = render(Presence, props());
  await waitFor(() => expect(container.querySelectorAll('li').length).toBe(3));
  const names = [...container.querySelectorAll('.name')].map((x) => x.textContent);
  expect(names).toEqual(['Anna Berg', 'Annas iPhone', 'Zoe Zett']);
  expect([...container.querySelectorAll('.avatar')].map((x) => x.textContent)).toEqual(['AB', 'AI', 'ZZ']);
  expect(container.querySelector('li')!.textContent).toMatch(/Zu Hause/);
  expect(container.querySelector('li')!.textContent).toMatch(/seit 08:15/);
  expect(container.querySelectorAll('li')[1].textContent).toMatch(/Unterwegs · Arbeit/);
  expect(screen.getAllByText('1 von 3 zu Hause').length).toBeGreaterThan(0);
  unmount();
  render(Presence, props({ show_devices: false }));
  await waitFor(() => expect(document.querySelectorAll('li').length).toBe(2));
  cleanup();
  serve([]);
  render(Presence, props());
  await waitFor(() => expect(screen.getAllByText('Keine Personen oder Geräte mit Anwesenheit.').length).toBeGreaterThan(0));
});

test('TemperatureList groups by room, shows humidity and the trend from the history', async () => {
  const warm = dev('Wohnzimmer', [cap('t', 'temperature', 'sensor', { value: 22 }, { attributes: { unit: '°C' } }), cap('h', 'humidity', 'sensor', { value: 45 })], 'Wohnzimmer');
  const cold = dev('Bad', [cap('t', 'temperature', 'sensor', { value: 19.5 }, { attributes: { unit: '°C' } })], 'Bad');
  serve([warm, cold], {
    [warm.capabilities[0].id]: [18, 19, 20, 21].map((v, i) => ({ ts: String(i), availability: 'available', reported: { value: v } })),
    [cold.capabilities[0].id]: []
  });
  const { container } = render(TemperatureList, props());
  await waitFor(() => expect(container.querySelectorAll('li').length).toBe(2));
  expect(container.querySelector('h4')).toBeNull();
  // One sensor per room: the room is the row's name, the sensor's name its tooltip.
  expect([...container.querySelectorAll('li .name')].map((x) => x.textContent)).toEqual(['Bad', 'Wohnzimmer']);
  expect([...container.querySelectorAll('li')].map((x) => x.getAttribute('title'))).toEqual(['Bad (Bad)', 'Wohnzimmer (Wohnzimmer) · 45 %']);
  expect(screen.getByText('22 °C')).toBeTruthy();
  expect(screen.getByText('19,5 °C')).toBeTruthy();
  expect(screen.getByText('45 %')).toBeTruthy();
  await waitFor(() => expect(screen.getByRole('img', { name: 'steigend' })).toBeTruthy());
  expect(screen.queryAllByRole('img', { name: /fallend|gleichbleibend/ })).toHaveLength(0);
});

test('TemperatureList: empty state and area filter', async () => {
  const { unmount } = render(TemperatureList, props());
  await waitFor(() => expect(screen.getAllByText('Keine Temperatursensoren.').length).toBeGreaterThan(0));
  unmount();
  serve([dev('A', [cap('t', 'temperature', 'sensor', { value: 1 })], 'Küche'), dev('B', [cap('t', 'temperature', 'sensor', { value: 2 })], 'Bad')]);
  const { container } = render(TemperatureList, props({ area_ids: ['a-Bad'] }));
  await waitFor(() => expect(container.querySelectorAll('li').length).toBe(1));
  expect(container.querySelector('li .name')!.textContent).toBe('Bad');
});

test('OpeningList: open first with "offen seit", count in the header, closed after', async () => {
  vi.useFakeTimers({ toFake: ['Date'] });
  vi.setSystemTime(new Date('2026-12-03T12:00:00'));
  const open = (name: string, type: 'door' | 'window', on: boolean, at: string | null, area: string) =>
    dev(name, [{ ...cap('o', type, 'binary_sensor', { on }), state: { ...cap('o', type, 'binary_sensor', { on }).state, reported_at: at } }], area);
  serve([
    open('Fenster Bad', 'window', false, null, 'Bad'),
    open('Haustür', 'door', true, new Date('2026-12-03T07:30:00').toISOString(), 'Flur'),
    open('Fenster Küche', 'window', true, new Date('2026-12-03T09:05:00').toISOString(), 'Küche')
  ]);
  const { container, unmount } = render(OpeningList, props());
  await waitFor(() => expect(container.querySelectorAll('li').length).toBe(3));
  expect([...container.querySelectorAll('.name')].map((x) => x.textContent)).toEqual(['Haustür', 'Fenster Küche', 'Fenster Bad']);
  expect(screen.getAllByText('2 offen').length).toBeGreaterThan(0);
  expect(screen.getByText('offen seit 07:30')).toBeTruthy();
  expect(screen.getByText('geschlossen')).toBeTruthy();
  unmount();
  render(OpeningList, props({ show_closed: false }));
  await waitFor(() => expect(document.querySelectorAll('li').length).toBe(2));
  expect(screen.queryByText('geschlossen')).toBeNull();
});

test('OpeningList: all closed and empty states, English', async () => {
  serve([dev('Fenster', [cap('o', 'window', 'binary_sensor', { on: false })])]);
  const { container, unmount } = render(OpeningList, props());
  await waitFor(() => expect(container.querySelector('.count')!.textContent).toBe('Alles geschlossen'));
  unmount();
  serve([]);
  const second = render(OpeningList, props());
  await waitFor(() => expect(screen.getAllByText('Keine Fenster- oder Türsensoren.').length).toBeGreaterThan(0));
  second.unmount();
  locale.set('en');
  serve([dev('Window', [cap('o', 'window', 'binary_sensor', { on: true })])]);
  render(OpeningList, props());
  await waitFor(() => expect(screen.getAllByText('1 open').length).toBeGreaterThan(0));
});

test('BatteryList: lowest first, colour level, charging, thresholds and only_low', async () => {
  const phone = dev('HomeSphere App', [cap('battery', 'battery', 'sensor', { value: 40 }), cap('battery_state', 'sensor', 'sensor', { value: 'charging' })]);
  const door = dev('Türsensor', [cap('battery', 'battery', 'sensor', { value: 8 })]);
  const lamp = dev('Fernbedienung', [cap('battery', 'battery', 'sensor', { value: 75 })]);
  serve([lamp, phone, door]);
  const { container, unmount } = render(BatteryList, props());
  await waitFor(() => expect(container.querySelectorAll('li').length).toBe(3));
  expect([...container.querySelectorAll('li')].map((li) => [li.querySelector('span')!.textContent, li.getAttribute('data-level')])).toEqual([
    ['Türsensor', 'problem'],
    ['HomeSphere App', 'ok'],
    ['Fernbedienung', 'ok']
  ]);
  // With the automatic level icon (charging variant) "lädt" is read as text, not shown twice.
  expect(container.querySelector('.pct .sr-only')!.textContent).toBe('lädt');
  expect(screen.queryByRole('img', { name: 'lädt' })).toBeNull();
  unmount();
  const noIcon = render(BatteryList, props({ show_icon: false }));
  await waitFor(() => expect(noIcon.container.querySelectorAll('li').length).toBe(3));
  expect(screen.getByRole('img', { name: 'lädt' })).toBeTruthy();
  noIcon.unmount();
  const second = render(BatteryList, props({ warn_below: 50, critical_below: 20, only_low: true }));
  await waitFor(() => expect(second.container.querySelectorAll('li').length).toBe(2));
  expect([...second.container.querySelectorAll('li')].map((li) => li.getAttribute('data-level'))).toEqual(['problem', 'warning']);
  second.unmount();
  serve([lamp]);
  render(BatteryList, props({ only_low: true }));
  await waitFor(() => expect(screen.getAllByText('Alle Batterien in Ordnung.').length).toBeGreaterThan(0));
});

test('BatteryList: the compact summary names the lowest battery and counts the low ones', async () => {
  const door = dev('Türsensor', [cap('battery', 'battery', 'sensor', { value: 8 })]);
  const lamp = dev('Fernbedienung', [cap('battery', 'battery', 'sensor', { value: 75 })]);
  serve([lamp, door]);
  const { container } = render(BatteryList, props());
  await waitFor(() => expect(container.querySelector('.summary .big')?.textContent).toBe('8 %'));
  expect(container.querySelector('.summary .sname')?.textContent).toBe('Türsensor');
  expect(container.querySelector('.summary')?.getAttribute('data-level')).toBe('problem');
  expect(container.querySelector('.summary .meta')?.textContent).toBe('1 niedrig');
});

test('BatteryList without batteries says so', async () => {
  serve([dev('Lampe', [cap('x', 'light', 'light', { on: true })])]);
  render(BatteryList, props());
  await waitFor(() => expect(screen.getAllByText('Keine Geräte mit Batterie.').length).toBeGreaterThan(0));
  expect(within(document.body).queryAllByRole('listitem')).toHaveLength(0);
});

test('weather plugin shape: plain-string value_labels, null values, offset timestamps', () => {
  const c = cap(
    'weather',
    'sensor',
    'sensor',
    { value: 'cloudy', temperature: null, apparent_temperature: null, humidity: null, wind_speed: null, is_day: null, updated_at: '2026-12-03T12:00:00+01:00' },
    {
      attributes: {
        weather_contract: 1,
        location_name: null,
        attribution: null,
        value_labels: { cloudy: 'Bewölkt' },
        forecast_daily: [{ date: '2026-12-03', condition: null, temp_max: null, temp_min: 2, precipitation_probability: null, sunrise: '2026-12-03T08:01:00+01:00' }, { date: null }],
        forecast_hourly: [{ time: '2026-12-03T13:00:00+01:00', condition: 'cloudy', temperature: null, precipitation_probability: null, is_day: null }, { time: null }]
      }
    }
  );
  const v = weatherView(c, c.state, 'de', tr);
  expect(v).toMatchObject({ conditionLabel: 'Bewölkt', temperature: null, apparent: null, humidity: null, wind: null, isDay: true, location: '', attribution: '' });
  expect(v.daily).toEqual([{ date: '2026-12-03', condition: 'unknown', max: null, min: 2, rain: null }]);
  expect(v.hourly).toHaveLength(1);
  expect(v.hourly[0].hour.getTime()).toBe(Date.parse('2026-12-03T12:00:00Z'));
  expect(upcomingHours(v.hourly, new Date('2026-12-03T11:45:00Z'), 3)).toHaveLength(1);
});

test('Weather renders with null values', async () => {
  serve([dev('Wetter', [cap('weather', 'sensor', 'sensor', { value: 'cloudy', temperature: null, humidity: null }, { attributes: { weather_contract: 1, attribution: null, forecast_daily: [{ date: '2099-01-01', condition: null, temp_max: null, temp_min: null, precipitation_probability: null }] } })])]);
  const { container } = render(Weather, props());
  await waitFor(() => expect(container.querySelector('.temp')!.textContent).toBe('–'));
  expect(container.querySelectorAll('.days li')).toHaveLength(1);
});

// ------------------------------------------------------------- U2: Listen-Widgets

const onFloor = (d: Device, floor: string | null): Device => ({ ...d, area: d.area ? { ...d.area, floor_id: floor } : null });
const temp = (name: string, area: string | null, v: number, floor: string | null = null) =>
  onFloor(dev(name, [cap('t', 'temperature', 'sensor', { value: v }, { attributes: { unit: '°C' } })], area), floor);

test('temperature groups: floor (in the order of the device list), then room, "ohne Raum" last', () => {
  // The core sends the devices sorted by floor level: f-eg comes before f-og by list position.
  const devices = [temp('A', 'Zimmer', 20, 'f-eg'), temp('B', 'Bad', 21, 'f-eg'), temp('C', 'Arbeit', 19, 'f-og'), temp('D', 'Keller', 15), temp('E', null, 12)];
  expect(temperatureGroups(devices, () => undefined, {}).map((g) => g.area)).toEqual(['Bad', 'Zimmer', 'Arbeit', 'Keller', '']);
});

test('TemperatureList: one row per sensor, no headings; room as name, "Raum · Sensor" for several, label wins', async () => {
  const k1 = onFloor(dev('Klimasensor Küche', [cap('t', 'temperature', 'sensor', { value: 20 }, { attributes: { unit: '°C' } })], 'Küche'), 'f1');
  const k2 = onFloor(dev('Backofen', [cap('t', 'temperature', 'sensor', { value: 80 }, { attributes: { unit: '°C' } })], 'Küche'), 'f1');
  const b = onFloor(dev('Klimasensor Bad', [cap('t', 'temperature', 'sensor', { value: 23 }, { attributes: { unit: '°C' } })], 'Bad'), 'f1');
  serve([b, k1, k2]);
  const { container, unmount } = render(TemperatureList, props());
  await waitFor(() => expect(container.querySelectorAll('li').length).toBe(3));
  expect(container.querySelector('section, h4')).toBeNull();
  expect([...container.querySelectorAll('li .name')].map((x) => x.textContent)).toEqual(['Bad', 'Küche · Backofen', 'Küche · Klimasensor']);
  expect(container.querySelectorAll('li')[0].getAttribute('title')).toBe('Klimasensor Bad (Bad)');
  unmount();
  const off = render(TemperatureList, props({ show_area: false, labels: { [k1.capabilities[0].id]: 'Eigen' } }));
  await waitFor(() => expect(off.container.querySelectorAll('li').length).toBe(3));
  expect([...off.container.querySelectorAll('li .name')].map((x) => x.textContent)).toEqual(['Klimasensor Bad', 'Backofen', 'Eigen']);
});

test('TemperatureList: sparkline in a column of its own, never as a background', async () => {
  const d = dev('Sensor', [cap('t', 'temperature', 'sensor', { value: 20 }, { attributes: { unit: '°C' } })], 'Bad');
  const pts = [18, 19, 21].map((v, i) => ({ ts: String(i), availability: 'available', reported: { value: v } }));
  serve([d], { [d.capabilities[0].id]: pts });
  vi.stubGlobal(
    'IntersectionObserver',
    class {
      constructor(cb: (e: { isIntersecting: boolean }[]) => void) {
        cb([{ isIntersecting: true }]);
      }
      observe() {}
      disconnect() {}
    }
  );
  const { container } = render(TemperatureList, props({ show_sparkline: true }));
  await waitFor(() => expect(container.querySelector('[data-testid="sparkline"]')).toBeTruthy());
  expect(container.querySelector('.has-spark')).toBeTruthy();
  expect(container.querySelector('li > .sparkcell > svg.spark')).toBeTruthy();
});

test('TemperatureList: no line column is reserved while there is no history', async () => {
  clearHistoryCache();
  const d = dev('Sensor', [cap('t', 'temperature', 'sensor', { value: 20 }, { attributes: { unit: '°C' } })], 'Bad');
  serve([d], { [d.capabilities[0].id]: [] });
  vi.stubGlobal(
    'IntersectionObserver',
    class {
      constructor(cb: (e: { isIntersecting: boolean }[]) => void) {
        cb([{ isIntersecting: true }]);
      }
      observe() {}
      disconnect() {}
    }
  );
  const { container } = render(TemperatureList, props({ show_sparkline: true }));
  await waitFor(() => expect(container.querySelectorAll('li').length).toBe(1));
  expect(container.querySelector('.has-spark')).toBeNull();
  expect(container.querySelector('.sparkcell')).toBeNull();
});

test('Presence: one line per person, the phone muted behind the state, a zone that repeats the state left out, header "n von m"', async () => {
  vi.useFakeTimers({ toFake: ['Date'] });
  vi.setSystemTime(new Date('2026-12-03T12:00:00'));
  const phone = (name: string, on: boolean, zone: [string, string]) =>
    dev(name, [cap('presence', 'presence', 'binary_sensor', { on }), cap('zone', 'sensor', 'sensor', { value: zone[0] }, { attributes: { value_labels: { [zone[0]]: zone[1] } } })]);
  const annasPhone = phone('iPhone Anna', true, ['home', 'Zuhause']);
  const bensPhone = phone('iPhone Ben', false, ['work', 'Arbeit']);
  const tablet = dev('Tablet Flur', [cap('presence', 'presence', 'binary_sensor', { on: true })]);
  const since = new Date('2026-12-03T08:15:00').toISOString();
  const people = dev('Anwesenheit', []);
  const person = (name: string, on: boolean, source: Device) =>
    withTime(cap(`person:${name}`, 'presence', 'binary_sensor', { on }, { name, device_id: people.id, attributes: { sources: [source.capabilities[0].id] } }), since);
  people.capabilities = [person('Anna Berger', true, annasPhone), person('Ben Berger', false, bensPhone)];
  serve([people, annasPhone, bensPhone, tablet]);
  const { container, unmount } = render(Presence, props());
  await waitFor(() => expect(container.querySelectorAll('li').length).toBe(3));
  expect([...container.querySelectorAll('.name')].map((x) => x.textContent)).toEqual(['Anna Berger', 'Tablet Flur', 'Ben Berger']);
  const metas = [...container.querySelectorAll('li .meta')].map((x) => x.textContent);
  expect(metas[0]).toBe('Zu Hause seit 08:15 · iPhone Anna'); // "Zuhause" repeats the state: left out
  expect(metas[1]).toBe('Zu Hause');
  expect(metas[2]).toBe('Unterwegs · Arbeit seit 08:15 · iPhone Ben');
  expect(screen.getAllByText('2 von 3 zu Hause').length).toBeGreaterThan(0);
  unmount();
  const persons = render(Presence, props({ show_devices: false }));
  await waitFor(() => expect(persons.container.querySelectorAll('li').length).toBe(2));
  expect(persons.container.querySelector('li .meta')!.textContent).toBe('Zu Hause seit 08:15');
});

test('presenceEntries: a person without sources stays alone, its phone is an entry of its own', () => {
  const phone = dev('iPhone', [cap('presence', 'presence', 'binary_sensor', { on: true })]);
  const people = dev('Anwesenheit', [cap('person:a', 'presence', 'binary_sensor', { on: true }, { name: 'Anna' })]);
  const entries = presenceEntries(presenceRows([people, phone], () => undefined));
  expect(entries.map((e) => [e.name, e.devices.length])).toEqual([
    ['Anna', 0],
    ['iPhone', 0]
  ]);
});

test('OpeningList: short state on the right ("seit 07:30"), full text as accessible name, closed as "geschlossen" plus "zu"', async () => {
  vi.useFakeTimers({ toFake: ['Date'] });
  vi.setSystemTime(new Date('2026-12-03T12:00:00'));
  const o = (name: string, on: boolean, at: string | null) => dev(name, [{ ...cap('o', 'window', 'binary_sensor', { on }), state: { ...cap('o', 'window', 'binary_sensor', { on }).state, reported_at: at } }], 'Bad');
  serve([o('Fenster mit sehr langem Namen im Badezimmer', true, new Date('2026-12-03T07:30:00').toISOString()), o('Fenster zu', false, null)]);
  const { container } = render(OpeningList, props());
  await waitFor(() => expect(container.querySelectorAll('li').length).toBe(2));
  const open = container.querySelectorAll('li')[0];
  expect(open.querySelector('.status > [aria-hidden]')!.textContent).toBe('seit 07:30');
  expect(open.querySelector('.status .sr')!.textContent).toBe('offen seit 07:30');
  expect(open.querySelector('.status')!.getAttribute('title')).toBe('offen seit 07:30');
  const closed = container.querySelectorAll('li')[1];
  expect(closed.querySelector('.status .long')!.textContent).toBe('geschlossen');
  expect(closed.querySelector('.status .short')!.textContent).toBe('zu');
});
