// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, render, screen, waitFor } from '@testing-library/svelte';
import { ApiError } from '$lib/api';
import type { Calendar, CalendarEvent } from '$lib/calendar/api';
import type { Capability, Device } from '$lib/devices';
import { locale, t } from '$lib/i18n';
import specs from './builtin-specs.json';
import CalendarAgenda from './builtin/CalendarAgenda.svelte';
import type { WidgetHost, WidgetProps } from './contract';

const api = vi.hoisted(() => ({ request: vi.fn(), devices: [] as unknown[] }));
vi.mock('$lib/api', async (orig) => ({ ...(await orig<typeof import('$lib/api')>()), request: api.request }));
vi.mock('$lib/ws', () => ({
  states: { subscribe: (run: (m: Map<string, unknown>) => void) => (run(new Map()), () => {}) },
  subscribe: () => {},
  unsubscribe: () => {},
  onCalendarsChanged: () => () => {},
  onTasksChanged: () => () => {},
  onAccessChanged: () => () => {},
  onDeviceChanged: () => () => {},
  onReconnected: () => () => {}
}));

const host = { t: (k: string, p?: Record<string, string | number>) => t(k, p), locale: 'de' } as unknown as WidgetHost;
const props = (config: Record<string, unknown>): WidgetProps => ({ config, bound: [], size: { w: 8, h: 6 }, formFactor: 'desktop', readOnly: false, host });

function at(day: string, hhmm: string): string {
  const [y, m, d] = day.split('-').map(Number);
  const [h, mi] = hhmm.split(':').map(Number);
  const off = -new Date(y, m - 1, d, h, mi).getTimezoneOffset();
  const pad = (n: number) => String(Math.abs(n)).padStart(2, '0');
  return `${day}T${hhmm}:00${off >= 0 ? '+' : '-'}${pad(Math.trunc(off / 60))}:${pad(off % 60)}`;
}
const familie: Calendar = { id: 'c1', name: 'Familie', color: '#1e88e5', level: 'edit', writable: true };
const ev = (key: string, title: string, day: string, hhmm: string): CalendarEvent => ({
  calendar_id: 'c1', calendar_name: 'Familie', color: '#1e88e5', uid: key, occ_key: key,
  start: at(day, hhmm), end: at(day, hhmm), all_day: false, title, location: 'Ort', description: '', recurring: false, private: false, editable: true
});

const weatherCap: Capability = {
  id: 'wx1', device_id: 'wd', key: 'weather', name: '', type: 'sensor', display_type: 'sensor', security_relevant: false, require_pin: false, confirms_state: false,
  attributes: {
    weather_contract: 1,
    forecast_daily: [
      { date: '2026-11-24', condition: 'rain', temp_max: 8.4, temp_min: 2.2 },
      { date: '2026-11-25', condition: 'clear', temp_max: 11, temp_min: 4 }
    ]
  },
  level: 'view',
  state: { availability: 'available', reported: { value: 'rain' }, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false },
  commands: []
};
const weatherDevice: Device = { id: 'wd', name: 'Wetter', area: null, manufacturer: '', model: '', category: '', is_group: false, capabilities: [weatherCap] };

let events: CalendarEvent[];

beforeEach(() => {
  cleanup();
  locale.set('de');
  vi.useFakeTimers({ toFake: ['Date'], now: new Date(2026, 10, 24, 10, 0) });
  events = [];
  api.devices = [weatherDevice];
  api.request.mockReset();
  api.request.mockImplementation(async (method: string, path: string) => {
    if (method === 'GET' && path === '/calendars') return { calendars: [familie] };
    if (method === 'GET' && path.startsWith('/calendars/events')) return { events };
    if (method === 'GET' && path === '/devices') return { devices: api.devices };
    throw new ApiError('not_found', 404);
  });
});
afterEach(() => vi.useRealTimers());

test('days goes up to 31 in the schema and in the query', async () => {
  const schema = (specs as unknown as { type: string; config_schema: { properties: Record<string, { maximum?: number }> } }[]).find((s) => s.type === 'calendar_agenda')!.config_schema;
  expect(schema.properties.days.maximum).toBe(31);
  render(CalendarAgenda, props({ days: 31 }));
  await waitFor(() => expect(api.request.mock.calls.some((c) => String(c[1]).startsWith('/calendars/events'))).toBe(true));
  expect(api.request.mock.calls.find((c) => String(c[1]).startsWith('/calendars/events'))![1]).toBe('/calendars/events?from=2026-11-24&to=2026-12-25');
  cleanup();
  render(CalendarAgenda, props({ days: 99 }));
  await waitFor(() => expect(api.request.mock.calls.filter((c) => String(c[1]).startsWith('/calendars/events')).length).toBe(2));
  expect(api.request.mock.calls.filter((c) => String(c[1]).startsWith('/calendars/events'))[1][1]).toBe('/calendars/events?from=2026-11-24&to=2026-12-25');
});

test('compact: one line per event, at most max_events (default 3), calendar still in the accessible name', async () => {
  events = ['a', 'b', 'c', 'd', 'e'].map((k, i) => ev(k, `Termin ${k}`, '2026-11-24', `1${i}:00`));
  const { container } = render(CalendarAgenda, props({ days: 4, compact: true }));
  await screen.findByText('Termin a');
  expect(container.querySelectorAll('.item.compact')).toHaveLength(3);
  expect(container.querySelector('.agenda.compact')).toBeTruthy();
  expect(screen.getByRole('button', { name: /Termin a\s*Ort\s*Familie/ })).toBeTruthy();
  cleanup();
  const two = render(CalendarAgenda, props({ days: 4, compact: true, max_events: 2 }));
  await screen.findByText('Termin a');
  expect(two.container.querySelectorAll('.item')).toHaveLength(2);
  cleanup();
  // not compact: max_items counts, max_events is ignored
  const full = render(CalendarAgenda, props({ days: 4, max_events: 2 }));
  await screen.findByText('Termin a');
  expect(full.container.querySelectorAll('.item')).toHaveLength(5);
  expect(full.container.querySelector('.item.compact')).toBeNull();
});

test('weather per day: symbol with high and low on the heading of each event day', async () => {
  events = [ev('a', 'Zahnarzt', '2026-11-24', '14:00'), ev('b', 'Training', '2026-11-25', '10:00'), ev('c', 'Elternabend', '2026-11-26', '19:00')];
  const { container } = render(CalendarAgenda, props({ days: 4, weather_capability_id: 'wx1' }));
  await waitFor(() => expect(container.querySelectorAll('[data-testid="day-weather"]').length).toBe(2));
  const wx = [...container.querySelectorAll('[data-testid="day-weather"]')].map((x) => x.textContent?.trim());
  expect(wx).toEqual(['8° / 2°', '11° / 4°']);
  expect(container.querySelector('[data-testid="day-weather"] [role="img"]')?.getAttribute('aria-label')).toBe('Regen');
  // the third day has no forecast: heading only
  const heads = [...container.querySelectorAll('h4')];
  expect(heads).toHaveLength(3);
  expect(heads[2].querySelector('[data-testid="day-weather"]')).toBeNull();
});

test('without weather_capability_id (or an unknown one) no weather and no device request', async () => {
  events = [ev('a', 'Zahnarzt', '2026-11-24', '14:00')];
  const plain = render(CalendarAgenda, props({ days: 4 }));
  await screen.findByText('Zahnarzt');
  expect(plain.container.querySelector('[data-testid="day-weather"]')).toBeNull();
  expect(api.request.mock.calls.some((c) => c[1] === '/devices')).toBe(false);
  cleanup();
  const unknown = render(CalendarAgenda, props({ days: 4, weather_capability_id: 'nope' }));
  await screen.findByText('Zahnarzt');
  expect(unknown.container.querySelector('[data-testid="day-weather"]')).toBeNull();
});

test('show_calendar: schema option for agenda and month; false drops dot and name, also compact and from the accessible name', async () => {
  const list = specs as unknown as { type: string; config_schema: { properties: Record<string, { default?: boolean; title?: string; ['x-group']?: string }> } }[];
  for (const type of ['calendar_agenda', 'calendar_month']) {
    const p = list.find((s) => s.type === type)!.config_schema.properties.show_calendar;
    expect(p).toMatchObject({ default: true, title: 'editor.config.show_calendar', 'x-group': 'display' });
  }
  expect(t('editor.config.show_calendar')).toBe('Kalender anzeigen');

  events = [ev('a', 'Zahnarzt', '2026-11-24', '14:00')];
  const on = render(CalendarAgenda, props({ days: 4 }));
  await screen.findByText('Zahnarzt');
  expect(on.container.querySelector('.calname')?.textContent).toBe('Familie');
  expect(on.container.querySelector('.dot')).toBeTruthy();
  cleanup();
  for (const compact of [false, true]) {
    const off = render(CalendarAgenda, props({ days: 4, compact, show_calendar: false }));
    await screen.findByText('Zahnarzt');
    expect(off.container.querySelector('.calname')).toBeNull();
    expect(off.container.querySelector('.dot')).toBeNull();
    expect(screen.getByRole('button', { name: /Zahnarzt/ }).textContent).not.toContain('Familie');
    cleanup();
  }
});

test('EventRow: row is a width container; a long calendar name (e-mail) stays one token in its own ellipsis element', async () => {
  events = [{ ...ev('a', 'Zahnarzt', '2026-11-24', '14:00'), calendar_name: 'sehr.langer.name@example.com' }];
  const { container } = render(CalendarAgenda, props({ days: 4 }));
  await screen.findByText('Zahnarzt');
  expect(container.querySelector('li > .row > .item')).toBeTruthy();
  expect(container.querySelector('.calname')?.textContent).toBe('sehr.langer.name@example.com');
});

test('dense (default): one line per event with the start time, colour dot, location behind the title; the full text stays readable', async () => {
  events = [{ ...ev('a', 'Zahnarzt', '2026-11-24', '14:00'), end: at('2026-11-24', '15:00') }];
  const { container } = render(CalendarAgenda, props({ days: 4 }));
  await screen.findByText('Zahnarzt');
  const item = container.querySelector('.item.dense')!;
  expect(item).toBeTruthy();
  expect(item.querySelector('.t-short')!.textContent).toBe('14:00');
  expect(item.querySelector('.t-short')!.getAttribute('data-end')).toBe('15:00');
  expect(item.querySelector('.loc')!.textContent).toContain('Ort');
  expect(item.querySelector('.dot')).toBeTruthy();
  // No line of its own for location or calendar; the button's name and tooltip carry everything.
  expect(item.querySelector('.sub')).toBeNull();
  expect(item.getAttribute('title')).toBe('14:00 – 15:00 · Zahnarzt · Ort · Familie');
  expect(screen.getByRole('button', { name: /14:00 – 15:00\s*Zahnarzt\s*· Ort\s*Familie/ })).toBeTruthy();
  cleanup();
  const old = render(CalendarAgenda, props({ days: 4, detailed: true }));
  await screen.findByText('Zahnarzt');
  expect(old.container.querySelector('.item.dense')).toBeNull();
  expect(old.container.querySelector('.sub')).toBeTruthy();
});

test('agenda has a title with a muted count, like the other lists', async () => {
  events = [ev('a', 'Zahnarzt', '2026-11-24', '14:00'), ev('b', 'Training', '2026-11-25', '10:00')];
  const { container } = render(CalendarAgenda, props({ days: 4 }));
  await screen.findByText('Zahnarzt');
  expect(container.querySelector('h3')!.textContent).toMatch(/Termine\s*2 Termine/);
  expect(container.querySelector('h3 .count')).toBeTruthy();
  const schema = (specs as unknown as { type: string; config_schema: { properties: Record<string, { default?: boolean }> } }[]).find((s) => s.type === 'calendar_agenda')!.config_schema;
  expect(schema.properties.detailed.default).toBe(false);
});
