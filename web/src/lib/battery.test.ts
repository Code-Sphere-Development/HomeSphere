import { expect, test } from 'vitest';
import { batteryRows } from './battery';
import type { Device } from './devices';

const dev = (id: string, name: string, value: unknown, display = 'battery'): Device =>
  ({
    id,
    name,
    capabilities: [{ id: `${id}-b`, display_type: display, state: { reported: value === undefined ? null : { value }, reported_at: '2026-11-26T08:00:00Z' } }]
  }) as unknown as Device;

test('battery rows: lowest first, unknown last, then by name; levels like the core', () => {
  const rows = batteryRows([dev('a', 'Zeta', 80), dev('b', 'Alpha', 15), dev('c', 'Beta', undefined), dev('d', 'Gamma', 5), dev('e', 'Lampe', 1, 'brightness'), dev('f', 'Aal', 80)]);
  expect(rows.map((r) => [r.name, r.percent, r.level])).toEqual([
    ['Gamma', 5, 'problem'],
    ['Alpha', 15, 'warning'],
    ['Aal', 80, 'ok'],
    ['Zeta', 80, 'ok'],
    ['Beta', null, 'unknown']
  ]);
});

test('battery rows prefer the live state', () => {
  const rows = batteryRows([dev('a', 'Zeta', 80)], () => ({ reported: { value: 12 }, reported_at: '2026-11-26T09:00:00Z' }));
  expect(rows[0]).toMatchObject({ percent: 12, level: 'warning', reportedAt: '2026-11-26T09:00:00Z' });
});

test('a device with two batteries gives two rows with distinct keys', () => {
  const d = {
    id: 'x',
    name: 'Fernbedienung',
    capabilities: [
      { id: 'x-1', display_type: 'battery', state: { reported: { value: 50 }, reported_at: null } },
      { id: 'x-2', display_type: 'battery', state: { reported: { value: 40 }, reported_at: null } }
    ]
  } as unknown as Device;
  expect(batteryRows([d]).map((r) => r.capabilityId)).toEqual(['x-2', 'x-1']);
});

test('a battery the device wants replaced is at least a warning', () => {
  const d = { id: 'r', name: 'Sensor', capabilities: [{ id: 'r-b', display_type: 'battery', state: { reported: { value: 90, replace: true }, reported_at: null } }] } as unknown as Device;
  expect(batteryRows([d])[0]).toMatchObject({ percent: 90, replace: true, level: 'warning' });
});

test('batteryIcon: step by percentage, charging, critical and unknown', async () => {
  const { batteryIcon } = await import('./battery');
  const m = await import('@mdi/js');
  const r = (percent: number | null, level: 'ok' | 'warning' | 'problem' | 'unknown' = 'ok', charging: 'charging' | 'full' | null = null) => batteryIcon({ percent, level, charging });
  expect(r(null, 'unknown')).toBe(m.mdiBatteryUnknown);
  expect(r(100)).toBe(m.mdiBattery);
  expect(r(96)).toBe(m.mdiBattery);
  expect(r(83)).toBe(m.mdiBattery80);
  expect(r(15, 'warning')).toBe(m.mdiBattery20);
  expect(r(4, 'problem')).toBe(m.mdiBatteryAlert);
  expect(r(50, 'ok', 'charging')).toBe(m.mdiBatteryCharging50);
  expect(r(100, 'ok', 'full')).toBe(m.mdiBattery);
});
