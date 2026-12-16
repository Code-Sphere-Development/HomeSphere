// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { writable } from 'svelte/store';
import type { Capability, Device } from '$lib/devices';
import { energyRange, resetEnergyCache, type EnergyData } from '$lib/energy';
import { locale } from '$lib/i18n';
import type { CapState as WsCapState } from '$lib/ws';
import { aggregated } from './aggregate';
import EnergyFlow from './builtin/EnergyFlow.svelte';
import EnergyStats from './builtin/EnergyStats.svelte';
import EnergyUsage from './builtin/EnergyUsage.svelte';
import PowerList from './builtin/PowerList.svelte';
import type { BoundCapability, WidgetProps } from './contract';
import { createHost, type HostDeps } from './host';

const api = vi.hoisted(() => ({ request: vi.fn() }));
vi.mock('$lib/api', async (orig) => ({ ...(await orig<typeof import('$lib/api')>()), request: api.request }));
const ws = vi.hoisted(() => ({ subscribe: vi.fn(), unsubscribe: vi.fn() }));
vi.mock('$lib/ws', () => ({
  states: { subscribe: (run: (m: Map<string, unknown>) => void) => (run(new Map()), () => {}) },
  subscribe: ws.subscribe,
  unsubscribe: ws.unsubscribe,
  onAccessChanged: () => () => {},
  onDeviceChanged: () => () => {},
  onReconnected: () => () => {}
}));

function cap(id: string, unit: string, reported: unknown, over: Partial<Capability> = {}): Capability {
  return {
    id,
    device_id: `d-${id}`,
    key: id,
    name: id,
    type: 'sensor',
    display_type: 'sensor',
    security_relevant: false,
    require_pin: false,
    confirms_state: false,
    attributes: { unit },
    level: 'view',
    state: { availability: 'available', reported, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false },
    commands: [],
    ...over
  };
}

const dev = (name: string, caps: Capability[]): Device => ({
  id: `d-${caps[0].id}`,
  name,
  area: null,
  manufacturer: '',
  model: '',
  category: '',
  is_group: false,
  capabilities: caps
});

function props(bound: BoundCapability[] = []): WidgetProps {
  const deps = {
    states: writable(new Map<string, WsCapState>()),
    state: (id: string) => bound.find((b) => b.cap.id === id)?.cap.state,
    run: vi.fn(async () => 'sent' as const),
    openDetails: vi.fn(),
    openStream: () => null
  } as HostDeps;
  return { config: {}, bound, size: { w: 4, h: 4 }, formFactor: 'desktop', readOnly: false, host: createHost(bound, deps) };
}


const data = (over: Partial<EnergyData> = {}): EnergyData => ({
  range: 'week',
  period: 'day',
  from: '2030-06-06T00:00:00Z',
  to: '2030-06-12T12:00:00Z',
  unit: 'kWh',
  kwh: 9,
  meters: 3,
  total: [
    { start: '2030-06-10T00:00:00Z', kwh: 3, top: [{ device_id: 'b', name: 'Trockner', kwh: 2 }, { device_id: 'a', name: 'Licht', kwh: 1 }] },
    { start: '2030-06-11T00:00:00Z', kwh: 6 }
  ],
  prev_total: [
    { start: '2030-06-03T00:00:00Z', kwh: 4 },
    { start: '2030-06-04T00:00:00Z', kwh: 5 }
  ],
  compare: { kwh: 9, prev_kwh: 8, has_prev: true },
  devices: [
    { device_id: 'a', name: 'Licht', kwh: 3 },
    { device_id: 'b', name: 'Trockner', kwh: 4 },
    { device_id: 'c', name: 'Router', kwh: 2 }
  ],
  price_ct_per_kwh: null,
  ...over
});

let devicesAnswer: Device[] = [];
let energyAnswer: (range: string) => EnergyData = () => data();

const area = (id: string, name: string) => ({ id, name, position: 0, floor_id: null });

beforeEach(() => {
  locale.set('de');
  resetEnergyCache();
  energyAnswer = () => data();
  devicesAnswer = [];
  energyRange.set('week');
  ws.subscribe.mockReset();
  api.request.mockReset();
  api.request.mockImplementation(async (_m: string, path: string) => {
    if (path.startsWith('/devices')) return { devices: devicesAnswer };
    if (path.startsWith('/energy/power-trend')) return { points: [{ ts: '2030-06-12T11:00:00Z', watts: 100 }, { ts: '2030-06-12T11:55:00Z', watts: 700 }], peak: 700 };
    const range = new URL(path, 'http://x').searchParams.get('range') ?? 'week';
    return energyAnswer(range);
  });
});
afterEach(() => cleanup());

test('the figure cards: now with peak, today and 7 days with the change, no cost without a price', async () => {
  devicesAnswer = [dev('Herd', [cap('p1', 'W', { value: 500 })])];
  energyAnswer = (r) => (r === 'day' ? data({ range: 'day', kwh: 1.5, compare: { kwh: 1.5, prev_kwh: 2, has_prev: true } }) : data({ compare: { kwh: 9, prev_kwh: 8.3, has_prev: true } }));
  render(EnergyStats, { props: props() });
  expect(await screen.findByText(/▼ 25 % weniger/)).toBeTruthy(); // today: text, not only an arrow
  expect(screen.getByText(/▲ 8 % mehr/)).toBeTruthy(); // week
  expect(screen.getByText('Jetzt').closest('section')?.textContent).toContain('500');
  expect(screen.getByText(/Spitze 700 W/)).toBeTruthy();
  expect(screen.queryByText('Kosten heute')).toBeNull();
  expect(document.body.textContent).not.toContain('€');
  expect(api.request.mock.calls.some((c) => String(c[1]).includes('range=mtd'))).toBe(false); // the month is only asked for with a price
});

test('no comparison instead of "0 %" or "∞" without earlier data', async () => {
  energyAnswer = (r) => data({ range: r as EnergyData['range'], compare: { kwh: 3, prev_kwh: 0, has_prev: false } });
  render(EnergyStats, { props: props() });
  await screen.findByText('Heute');
  expect(document.body.textContent).not.toMatch(/%|∞|gegenüber/);
});

test('with a price the cost card shows today, the price and the month so far', async () => {
  energyAnswer = (r) => data({ range: r as EnergyData['range'], kwh: r === 'mtd' ? 40 : 2, price_ct_per_kwh: 33 });
  render(EnergyStats, { props: props() });
  const card = (await screen.findByText('Kosten heute')).closest('section');
  expect(card?.textContent).toContain('0,66');
  expect(card?.textContent).toContain('bei 33 ct/kWh');
  await waitFor(() => expect(card?.textContent).toContain('Monat bisher 13,20'));
});

test('the chart: axis labels are not cut off, a bar shows value, comparison and biggest consumers by keyboard', async () => {
  energyAnswer = () => data({ total: [{ start: '2030-06-10T00:00:00Z', kwh: 1234.5, top: [{ device_id: 'b', name: 'Trockner', kwh: 900 }] }, { start: '2030-06-11T00:00:00Z', kwh: 800 }], prev_total: [{ start: '2030-06-03T00:00:00Z', kwh: 1000 }, { start: '2030-06-04T00:00:00Z', kwh: 700 }], kwh: 2034.5, price_ct_per_kwh: 30 });
  render(EnergyUsage, { props: props() });
  const chart = await screen.findByRole('group', { name: /Pfeiltasten wechseln/ });
  const labels = [...document.querySelectorAll('text.ylab')];
  expect(labels.length).toBe(3);
  // The room left of the plot holds the widest label: the right-aligned text starts at x >= its width.
  const widest = Math.max(...labels.map((l) => (l.textContent ?? '').length));
  for (const l of labels) expect(Number(l.getAttribute('x'))).toBeGreaterThanOrEqual(widest * 5.5);
  expect(labels.map((l) => l.textContent)).toContain('2.000 kWh');
  await fireEvent.focus(chart);
  await fireEvent.keyDown(chart, { key: 'ArrowLeft' });
  const tip = await screen.findByRole('status', { name: '' });
  expect(tip.textContent).toContain('1.235 kWh');
  expect(tip.textContent).toContain('Vergleich (7 Tage davor): 1.000 kWh');
  expect(tip.textContent).toContain('Kosten: 370,35');
  expect(tip.textContent).toContain('Trockner');
  expect(document.querySelector('table.sr-only')).toBeTruthy();
});

test('"Gerade an": standby below 5 W and devices without a value left out', async () => {
  devicesAnswer = [
    dev('Kaffee', [cap('p1', 'W', { value: 1180 })]),
    dev('TV', [cap('p2', 'W', { value: 124 })]),
    dev('Trockner', [cap('p3', 'W', { value: 2.1 })]),
    dev('Kaputt', [cap('p4', 'W', null as unknown)])
  ];
  render(PowerList, { props: props() });
  const items = await screen.findAllByRole('listitem');
  expect(items.map((li) => li.querySelector('.name')?.textContent)).toEqual(['Kaffee', 'TV', 'Trockner · Standby']);
  expect(screen.getByRole('group', { name: 'Gerade an' }).textContent).toContain('3 Geräte · 1,31 kW');
});

test('the distribution: rooms and devices as a table, small devices folded per room, no room last, a room can be picked', async () => {
  devicesAnswer = [
    { ...dev('Herd Küche', [cap('p1', 'W', { value: 1 })]), id: 'a', area: area('k', 'Küche') },
    { ...dev('Lampe', [cap('p2', 'W', { value: 1 })]), id: 'b', area: area('w', 'Wohnzimmer') },
    { ...dev('Stehlampe 1', [cap('p3', 'W', { value: 1 })]), id: 'c', area: area('w', 'Wohnzimmer') },
    { ...dev('Stehlampe 2', [cap('p4', 'W', { value: 1 })]), id: 'd', area: area('w', 'Wohnzimmer') },
    { ...dev('Server', [cap('p5', 'W', { value: 1 })]), id: 'e', area: null }
  ];
  energyAnswer = () =>
    data({
      devices: [
        { device_id: 'a', name: 'Herd Küche', kwh: 50 },
        { device_id: 'b', name: 'Lampe', kwh: 30 },
        { device_id: 'c', name: 'Stehlampe 1', kwh: 0.5 },
        { device_id: 'd', name: 'Stehlampe 2', kwh: 0.5 },
        { device_id: 'e', name: 'Server', kwh: 19 }
      ]
    });
  render(EnergyFlow, { props: props() });
  const table = await screen.findByRole('table', { name: /Energieverteilung, 7 Tage: 100 kWh in 2 Räumen auf 5 Geräte/ });
  const rows = within(table).getAllByRole('row').slice(1).map((r) => r.textContent);
  expect(rows[0]).toContain('Küche');
  expect(rows[0]).toContain('Herd'); // the room is taken off the name
  expect(rows.some((r) => r?.includes('Wohnzimmer') && r.includes('Sonstige') && r.includes('1 kWh'))).toBe(true);
  expect(rows.at(-1)).toContain('Ohne Raum');
  const chip = screen.getByRole('button', { name: /^Küche/ });
  expect(chip.getAttribute('aria-pressed')).toBe('false');
  await fireEvent.click(chip);
  expect(screen.getByRole('button', { name: /^Küche/ }).getAttribute('aria-pressed')).toBe('true');
  expect(document.querySelectorAll('.room.dim').length).toBe(2); // the other two rooms fade
  // Period switch: "Jetzt" reads the power, not the statistics.
  await fireEvent.click(screen.getByRole('button', { name: 'Jetzt' }));
  expect(screen.getByRole('button', { name: 'Jetzt' }).getAttribute('aria-pressed')).toBe('true');
});

test('the distribution starts with "Jetzt" when there are power sensors but no energy counters', async () => {
  devicesAnswer = [{ ...dev('Herd', [cap('p1', 'W', { value: 100 })]), area: area('k', 'Küche') }];
  energyAnswer = () => data({ meters: 0, kwh: 0, total: [], devices: [] });
  render(EnergyFlow, { props: props() });
  await waitFor(() => expect(screen.getByRole('button', { name: 'Jetzt' }).getAttribute('aria-pressed')).toBe('true'));
});
