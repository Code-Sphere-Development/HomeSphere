import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import type { Capability, Device } from './devices';
import {
  chartRows,
  energyOf,
  formatEnergy,
  formatPower,
  loadEnergy,
  periodLabel,
  powerCapabilities,
  powerRows,
  resetEnergyCache,
  topDevices,
  totalWatts,
  watts,
  type EnergyData
} from './energy';
import { setLocale } from './i18n';

const api = vi.hoisted(() => ({ request: vi.fn() }));
vi.mock('./api', async (orig) => ({ ...(await orig<typeof import('./api')>()), request: api.request }));

function cap(id: string, unit: string, over: Partial<Capability> = {}, reported: unknown = { value: 0 }): Capability {
  return {
    id,
    device_id: 'd',
    key: id,
    name: id,
    type: 'sensor',
    display_type: 'sensor',
    security_relevant: false,
    require_pin: false,
    confirms_state: false,
    attributes: unit ? { unit } : {},
    level: 'view',
    state: { availability: 'available', reported, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false },
    commands: [],
    ...over
  };
}

function device(id: string, name: string, caps: Capability[], over: Partial<Device> = {}): Device {
  return { id, name, area: null, manufacturer: '', model: '', category: '', is_group: false, capabilities: caps, ...over };
}

beforeEach(() => {
  setLocale('de');
  resetEnergyCache();
  api.request.mockReset();
});
afterEach(() => setLocale('de'));

describe('energyOf', () => {
  test('tells power and counters by their unit', () => {
    expect(energyOf(cap('a', 'W'))).toEqual({ kind: 'power', factor: 1 });
    expect(energyOf(cap('a', 'kW'))).toEqual({ kind: 'power', factor: 1000 });
    expect(energyOf(cap('a', 'kWh'))).toEqual({ kind: 'energy', factor: 1 });
    expect(energyOf(cap('a', 'Wh'))).toEqual({ kind: 'energy', factor: 0.001 });
    expect(energyOf(cap('a', ' KWH '))).toEqual({ kind: 'energy', factor: 1 });
  });
  test('the unit of the state counts when the capability has none; sensors only', () => {
    expect(energyOf(cap('a', '', {}, { value: 1, unit: 'W' }))?.kind).toBe('power');
    expect(energyOf(cap('a', '°C'))).toBeNull();
    expect(energyOf(cap('a', ''))).toBeNull();
    expect(energyOf(cap('a', 'W', { type: 'number' }))).toBeNull();
  });
});

describe('watts and powerRows', () => {
  test('converts kW and leaves out unavailable or unreported sensors', () => {
    expect(watts(cap('a', 'kW', {}, { value: 1.5 }), undefined)).toBe(1500);
    expect(watts(cap('a', 'W', {}, { value: 20 }), undefined)).toBe(20);
    const gone = cap('a', 'W', {}, { value: 20 });
    gone.state.availability = 'unavailable';
    expect(watts(gone, undefined)).toBeNull();
    expect(watts(cap('a', 'W', {}, {}), undefined)).toBeNull();
    expect(watts(cap('a', 'kWh', {}, { value: 3 }), undefined)).toBeNull();
  });

  test('sorts highest first, then by name, with shares of the total', () => {
    const devs = [
      device('d1', 'Zeta', [cap('c1', 'W', {}, { value: 100 })]),
      device('d2', 'Alpha', [cap('c2', 'W', {}, { value: 100 })]),
      device('d3', 'Herd', [cap('c3', 'kW', {}, { value: 1.8 })]),
      device('d4', 'Mehrfach', [cap('c4', 'W', {}, { value: 20 }), cap('c5', 'W', {}, { value: 30 })]),
      device('d5', 'Ohne Wert', [cap('c6', 'W', {}, {})]),
      device('d6', 'Temperatur', [cap('c7', '°C', {}, { value: 21 })])
    ];
    const rows = powerRows(devs);
    expect(rows.map((r) => [r.name, r.watts])).toEqual([
      ['Herd', 1800],
      ['Alpha', 100],
      ['Zeta', 100],
      ['Mehrfach', 50]
    ]);
    expect(rows.reduce((a, r) => a + r.share, 0)).toBeCloseTo(1);
    expect(rows[0].share).toBeCloseTo(1800 / 2050);
    expect(totalWatts(rows)).toBe(2050);
    expect(totalWatts([])).toBeNull();
  });

  test('live states win over the loaded ones; groups and hidden sensors are left out', () => {
    const devs = [
      device('d1', 'Stecker', [cap('c1', 'W', {}, { value: 10 })]),
      device('g', 'Gruppe', [cap('cg', 'W', {}, { value: 999 })], { is_group: true }),
      device('d2', 'Versteckt', [cap('c2', 'W', { level: 'none' }, { value: 999 })])
    ];
    const live = (id: string) => (id === 'c1' ? { capability_id: 'c1', device_id: 'd1', availability: 'available', reported: { value: 75 }, desired: null, pending: false } : undefined);
    expect(powerRows(devs, live).map((r) => [r.name, r.watts])).toEqual([['Stecker', 75]]);
    expect(powerCapabilities(devs).map((p) => p.cap.id)).toEqual(['c1']);
  });

  test('a total of zero gives no shares', () => {
    expect(powerRows([device('d1', 'Aus', [cap('c1', 'W', {}, { value: 0 })])])[0].share).toBe(0);
  });
});

describe('formatting', () => {
  test('power in W below a kilowatt, then kW (de)', () => {
    expect(formatPower(0)).toBe('0 W');
    expect(formatPower(849.6)).toBe('850 W');
    expect(formatPower(1000)).toBe('1 kW');
    expect(formatPower(1250)).toBe('1,25 kW');
    expect(formatPower(12345)).toBe('12,35 kW');
  });
  test('power (en)', () => {
    setLocale('en');
    expect(formatPower(1250)).toBe('1.25 kW');
    expect(formatPower(850)).toBe('850 W');
  });
  test('energy: fewer decimals the larger it is (de)', () => {
    expect(formatEnergy(0.456)).toBe('0,46 kWh');
    expect(formatEnergy(9.994)).toBe('9,99 kWh');
    expect(formatEnergy(12.34)).toBe('12,3 kWh');
    expect(formatEnergy(1234.5)).toMatch(/^1\.23[45] kWh$/);
    expect(formatEnergy(0)).toBe('0 kWh');
  });
  test('energy (en)', () => {
    setLocale('en');
    expect(formatEnergy(0.456)).toBe('0.46 kWh');
    expect(formatEnergy(1234.5)).toMatch(/^1,23[45] kWh$/);
  });
});

describe('topDevices', () => {
  const dev = (id: string, name: string, kwh: number) => ({ device_id: id, name, kwh });
  test('sorts descending, keeps the top N and sums the rest as Sonstige', () => {
    const rows = topDevices([dev('a', 'Klein', 1), dev('b', 'Groß', 6), dev('c', 'Mittel', 2), dev('d', 'Winzig', 0.5), dev('e', 'Null', 0.5)], 2, 'Sonstige');
    expect(rows.map((r) => [r.name, r.kwh])).toEqual([
      ['Groß', 6],
      ['Mittel', 2],
      ['Sonstige', 2]
    ]);
    expect(rows[2].deviceId).toBeNull();
    expect(rows.reduce((a, r) => a + r.share, 0)).toBeCloseTo(1);
    expect(rows[0].share).toBeCloseTo(0.6);
  });
  test('ties by name then id; no Sonstige for a single device beyond the limit', () => {
    const rows = topDevices([dev('b', 'Gleich', 1), dev('a', 'Gleich', 1), dev('c', 'Anders', 1)], 2, 'Sonstige');
    expect(rows.map((r) => r.deviceId)).toEqual(['c', 'a', 'b']);
  });
  test('few devices stay as they are; none gives none', () => {
    expect(topDevices([dev('a', 'A', 3)], 8, 'Sonstige')).toHaveLength(1);
    expect(topDevices([], 8, 'Sonstige')).toEqual([]);
    expect(topDevices([dev('a', 'A', 0)], 8, 'Sonstige')[0].share).toBe(0);
  });
});

describe('consumption data', () => {
  const data: EnergyData = {
    range: 'week',
    period: 'day',
    from: '2030-06-06T00:00:00Z',
    to: '2030-06-12T00:00:00Z',
    unit: 'kWh',
    kwh: 3,
    meters: 1,
    total: [
      { start: '2030-06-10T00:00:00Z', kwh: 1 },
      { start: '2030-06-11T00:00:00Z', kwh: 2 }
    ],
    devices: []
  };
  test('chart rows are meter bars', () => {
    const rows = chartRows(data);
    expect(rows.map((r) => r.increase)).toEqual([1, 2]);
    expect(rows[0]).toMatchObject({ start: '2030-06-10T00:00:00Z', min: 0, max: 1 });
  });
  test('labels follow the period and the language', () => {
    expect(periodLabel('month', '2030-06-15T12:00:00Z')).toMatch(/^Jun/);
    setLocale('en');
    expect(periodLabel('month', '2030-06-15T12:00:00Z')).toBe('Jun');
    expect(periodLabel('day', '2030-06-15T12:00:00Z')).toBe('Jun 15');
  });
  test('one request per range, shared and reused; force and failures ask again', async () => {
    api.request.mockResolvedValue(data);
    const [a, b] = await Promise.all([loadEnergy('week'), loadEnergy('week')]);
    expect(a).toBe(b);
    await loadEnergy('week');
    await loadEnergy('day');
    expect(api.request).toHaveBeenCalledTimes(2);
    expect(api.request).toHaveBeenCalledWith('GET', '/energy/consumption?range=week');
    await loadEnergy('week', true);
    expect(api.request).toHaveBeenCalledTimes(3);
    api.request.mockRejectedValueOnce(new Error('x'));
    await expect(loadEnergy('month')).rejects.toThrow();
    await Promise.resolve();
    api.request.mockResolvedValue(data);
    await loadEnergy('month');
    expect(api.request).toHaveBeenCalledTimes(5);
  });
});
