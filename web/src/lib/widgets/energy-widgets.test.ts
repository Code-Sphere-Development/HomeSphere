// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { writable } from 'svelte/store';
import type { Capability, Device } from '$lib/devices';
import { energyRange, resetEnergyCache, type EnergyData } from '$lib/energy';
import { locale } from '$lib/i18n';
import type { CapState as WsCapState } from '$lib/ws';
import { aggregated } from './aggregate';
import EnergyByDevice from './builtin/EnergyByDevice.svelte';
import EnergyUsage from './builtin/EnergyUsage.svelte';
import InfoEnergy from './builtin/InfoEnergy.svelte';
import InfoPower from './builtin/InfoPower.svelte';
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
  kwh: 12.5,
  meters: 3,
  total: [
    { start: '2030-06-10T00:00:00Z', kwh: 5 },
    { start: '2030-06-11T00:00:00Z', kwh: 7.5 }
  ],
  devices: [
    { device_id: 'a', name: 'Kühlschrank', kwh: 2 },
    { device_id: 'b', name: 'Trockner', kwh: 6 },
    { device_id: 'c', name: 'Licht', kwh: 1 },
    { device_id: 'd', name: 'Router', kwh: 3.5 }
  ],
  ...over
});

let devicesAnswer: Device[] = [];
let energyAnswer: (range: string) => EnergyData = () => data();

beforeEach(() => {
  locale.set('de');
  resetEnergyCache();
  energyAnswer = () => data();
  devicesAnswer = [];
  energyRange.set('week');
  ws.subscribe.mockReset();
  ws.unsubscribe.mockReset();
  api.request.mockReset();
  api.request.mockImplementation(async (_m: string, path: string) => {
    if (path.startsWith('/devices')) return { devices: devicesAnswer };
    const range = new URL(path, 'http://x').searchParams.get('range') ?? 'week';
    return energyAnswer(range);
  });
});
afterEach(() => cleanup());

test('the ranking lists devices highest first, four in view, the rest folds into "n weitere" that opens it', async () => {
  const many = Array.from({ length: 10 }, (_, i) => ({ device_id: `x${i}`, name: `Gerät ${i}`, kwh: 10 - i }));
  energyAnswer = () => data({ devices: many, kwh: 55 });
  render(EnergyByDevice, { props: props() });
  const table = await screen.findByRole('table');
  const rows = () => within(table).getAllByRole('row').slice(1);
  expect(rows()).toHaveLength(5); // four devices and the fold row
  expect(within(rows()[0]).getByRole('rowheader').textContent).toContain('Gerät 0');
  expect(rows()[0].textContent).toContain('10 kWh');
  expect(rows()[0].textContent).toContain('18 %'); // 10 of 55
  expect(rows()[4].textContent).toContain('6 weitere');
  expect(rows()[4].textContent).toContain('21 kWh'); // 6 + 5 + 4 + 3 + 2 + 1
  await fireEvent.click(screen.getByRole('button', { name: /6 weitere/ }));
  expect(rows()).toHaveLength(10);
  await fireEvent.click(screen.getByRole('button', { name: 'Weniger anzeigen' }));
  expect(rows()).toHaveLength(5);
});

test('the ranking: one device beyond the limit is shown itself; the bar names every device; no price, no cost column', async () => {
  const five = Array.from({ length: 5 }, (_, i) => ({ device_id: `x${i}`, name: `Gerät ${i}`, kwh: 5 - i }));
  energyAnswer = () => data({ devices: five, kwh: 15 });
  render(EnergyByDevice, { props: props() });
  const table = await screen.findByRole('table');
  expect(within(table).getAllByRole('row').slice(1)).toHaveLength(5);
  expect(screen.queryByText(/weitere/)).toBeNull();
  expect(screen.getByRole('img', { name: /Gerät 0 33 %/ })).toBeTruthy();
  expect(table.textContent).not.toContain('€');
});

test('the ranking shows the cost per device when a price is set', async () => {
  energyAnswer = () => data({ price_ct_per_kwh: 30 });
  render(EnergyByDevice, { props: props() });
  const table = await screen.findByRole('table');
  const first = within(table).getAllByRole('row')[1];
  expect(first.textContent).toContain('Trockner');
  expect(first.textContent).toContain('1,80'); // 6 kWh at 30 ct
  expect(screen.getAllByText(/bei 30 ct\/kWh/).length).toBeGreaterThan(0);
});

test('the range switch is shared: choosing a period reloads both consumption widgets', async () => {
  render(EnergyByDevice, { props: props() });
  render(EnergyUsage, { props: props() });
  await screen.findAllByRole('table');
  expect(api.request).toHaveBeenCalledTimes(1); // one request for both
  const today = screen.getAllByRole('button', { name: 'Heute' });
  expect(today).toHaveLength(2);
  expect(screen.getAllByRole('button', { name: '7 Tage' })[0].getAttribute('aria-pressed')).toBe('true');
  await fireEvent.click(today[0]);
  await waitFor(() => expect(api.request).toHaveBeenCalledWith('GET', '/energy/consumption?range=day'));
  await waitFor(() => expect(screen.getAllByRole('button', { name: 'Heute' })[1].getAttribute('aria-pressed')).toBe('true'));
});

test('the chart widget shows the total, the meter note and an explicit empty state', async () => {
  render(EnergyUsage, { props: props() });
  await screen.findByRole('group', { name: /Verbrauch, 7 Tage: 12,5 kWh/ });
  expect(document.querySelector('.total')?.textContent).toBe('12,5 kWh');
  expect(screen.getByText(/Summe von 3 Zählern/)).toBeTruthy();
  cleanup();
  resetEnergyCache();
  energyAnswer = () => data({ kwh: 0, meters: 0, total: [{ start: '2030-06-11T00:00:00Z', kwh: 0 }], devices: [] });
  render(EnergyUsage, { props: props() });
  expect(await screen.findByText(/noch keinen Verbrauch/)).toBeTruthy();
});

test('a failed request says so', async () => {
  api.request.mockRejectedValue(new Error('down'));
  render(EnergyByDevice, { props: props() });
  expect(await screen.findByText('Energiedaten nicht verfügbar.')).toBeTruthy();
});

test('the power list sorts highest first with units W/kW and subscribes exactly the power sensors', async () => {
  devicesAnswer = [
    dev('Lampe', [cap('p1', 'W', { value: 40 })]),
    dev('Herd', [cap('p2', 'kW', { value: 1.5 })]),
    dev('Zähler', [cap('e1', 'kWh', { value: 100 })]),
    dev('Router', [cap('p3', 'W', { value: 10 })])
  ];
  render(PowerList, { props: props() });
  const items = await screen.findAllByRole('listitem');
  expect(items.map((li) => li.querySelector('.name')?.textContent)).toEqual(['Herd', 'Lampe', 'Router']);
  expect(items[0].textContent).toContain('1,5 kW');
  expect(items[1].textContent).toContain('40 W');
  expect(screen.getByRole('group', { name: 'Gerade an' }).textContent).toContain('3 Geräte · 1,55 kW'); // count and total
  await waitFor(() => expect(ws.subscribe).toHaveBeenCalledWith(expect.arrayContaining(['p1', 'p2', 'p3'])));
  expect(ws.subscribe.mock.calls.flat(2)).not.toContain('e1');
});

test('the power chip sums the bound power sensors in W/kW and shows a dash without a value', () => {
  const a = cap('p1', 'W', { value: 400 });
  const b = cap('p2', 'kW', { value: 0.9 });
  const gone = cap('p3', 'W', { value: 5 }, { state: { ...cap('x', 'W', {}).state, availability: 'unavailable' } });
  const bound = [a, b, gone].map((c) => ({ cap: c, device: dev(c.id, [c]) }));
  render(InfoPower, { props: props(bound) });
  expect(screen.getByText('1,3 kW')).toBeTruthy();
  cleanup();
  render(InfoPower, { props: props([]) });
  expect(screen.getByText('–')).toBeTruthy();
});

test('the energy chip shows today\'s consumption (en: decimal point)', async () => {
  energyAnswer = (range) => data({ range: range as EnergyData['range'], kwh: 3.456 });
  locale.set('en');
  render(InfoEnergy, { props: props() });
  expect(await screen.findByText('3.46 kWh')).toBeTruthy();
  expect(screen.getByText('today')).toBeTruthy();
  expect(api.request).toHaveBeenCalledWith('GET', '/energy/consumption?range=day');
});

test('aggregated gives the power chip the viewer\'s power sensors, not groups or hidden ones', () => {
  const devices = [
    dev('Lampe', [cap('p1', 'W', { value: 1 })]),
    dev('Versteckt', [cap('p2', 'W', { value: 1 }, { level: 'none' })]),
    { ...dev('Gruppe', [cap('p3', 'W', { value: 1 })]), is_group: true },
    dev('Zähler', [cap('e1', 'kWh', { value: 1 })])
  ];
  expect(aggregated({ type: 'info_power' }, devices).map((b) => b.cap.id)).toEqual(['p1']);
  expect(aggregated({ type: 'info_count', config: { display_type: 'sensor' } }, devices).map((b) => b.cap.id)).toEqual(['p1', 'e1']);
});
