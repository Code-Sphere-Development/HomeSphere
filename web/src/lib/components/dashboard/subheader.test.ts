// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import type { SubWidget } from '$lib/dashboards';
import type { Capability, Device } from '$lib/devices';
import { locale } from '$lib/i18n';
import Subheader from './Subheader.svelte';

// The ids the subheader keeps subscribed (the live watcher of the page).
const watched = vi.hoisted(() => ({ ids: [] as string[] }));
vi.mock('$lib/live', () => ({
  createCapabilityWatcher: () => ({
    set: (ids: string[]) => (watched.ids = [...ids].sort()),
    stop: () => (watched.ids = [])
  })
}));

function cap(id: string, display_type: string, reported: unknown, over: Partial<Capability> = {}): Capability {
  const type = ['door', 'window', 'motion', 'water'].includes(display_type)
    ? 'binary_sensor'
    : ['temperature', 'humidity', 'air_quality'].includes(display_type)
      ? 'sensor'
      : display_type;
  return {
    id,
    device_id: `d-${id}`,
    key: 'main',
    name: '',
    type,
    display_type,
    security_relevant: false,
    require_pin: false,
    confirms_state: true,
    attributes: {},
    level: 'control',
    state: { availability: 'available', reported, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false },
    commands: [],
    ...over
  };
}

function dev(c: Capability, over: Partial<Device> = {}): Device {
  return { id: c.device_id, name: `Gerät ${c.id}`, area: null, manufacturer: '', model: '', category: '', is_group: false, capabilities: [c], ...over };
}

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });

beforeEach(() => {
  locale.set('de');
  watched.ids = [];
  vi.stubGlobal('fetch', vi.fn(async () => json({ error: { code: 'not_found' } }, 404)));
});

afterEach(() => vi.unstubAllGlobals());

// Every chip shows value/label pairs (info_tasks: two of them).
const valueOf = (label: string) => screen.getByText(label).closest('.pair')!.querySelector('.value')!.textContent!.trim();

test('info_count counts only the lights of the viewer\'s device list that are on (no groups)', async () => {
  const lights = [cap('l1', 'light', { on: true }), cap('l2', 'light', { on: true }), cap('l3', 'light', { on: false })];
  const group = dev(cap('g', 'light', { on: true, on_count: 2, member_count: 2 }), { is_group: true });
  const sw = dev(cap('s', 'switch', { on: true }));
  const subheader: SubWidget[] = [{ id: 'i1', type: 'info_count', config: { display_type: 'light' } }];
  const devices = [...lights.map((c) => dev(c)), group, sw];
  const { rerender } = render(Subheader, { subheader, devices });
  expect(valueOf('Lichter an')).toBe('2');
  // It subscribes exactly the capabilities it counts.
  expect(watched.ids).toEqual(['l1', 'l2', 'l3']);
  // A light the viewer no longer gets (rights changed) is not counted any more.
  await rerender({ subheader, devices: devices.filter((d) => d.id !== 'd-l1') });
  expect(valueOf('Lichter an')).toBe('1');
  expect(watched.ids).toEqual(['l2', 'l3']);
});

test('info_count with an area counts only that area; without matching devices it shows "–"', () => {
  const kitchen = { id: 'a1', name: 'Küche', position: 0 };
  const devices = [dev(cap('w1', 'window', { on: true }), { area: kitchen }), dev(cap('w2', 'window', { on: true }))];
  render(Subheader, {
    subheader: [
      { id: 'i1', type: 'info_count', area_id: 'a1', config: { display_type: 'window' } },
      { id: 'i2', type: 'info_count', config: { display_type: 'door' } }
    ],
    devices
  });
  expect(valueOf('Fenster offen')).toBe('1');
  expect(valueOf('Türen offen')).toBe('–');
});

test('info_average shows the mean of the available measurements with the unit', () => {
  const t1 = cap('t1', 'temperature', { value: 20, unit: '°C' });
  const t2 = cap('t2', 'temperature', { value: 23, unit: '°C' });
  const t3 = cap('t3', 'temperature', { value: 99, unit: '°C' }, { state: { availability: 'unavailable', reported: { value: 99 }, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false } });
  render(Subheader, {
    subheader: [
      { id: 'i1', type: 'info_average', config: { display_type: 'temperature' } },
      { id: 'i2', type: 'info_average', config: { display_type: 'humidity' } }
    ],
    devices: [dev(t1), dev(t2), dev(t3)]
  });
  expect(valueOf('Ø Temperatur')).toBe('21,5 °C');
  expect(valueOf('Ø Luftfeuchte')).toBe('–');
});

test('info_value shows the capability with its name and opens its details on click', async () => {
  const alarm = cap('al', 'alarm', { mode: 'armed_away' }, { type: 'alarm' });
  render(Subheader, { subheader: [{ id: 'i1', type: 'info_value', capability_id: 'al' }], devices: [dev(alarm, { name: 'Alarmanlage' })] });
  const button = screen.getByRole('button', { name: /Alarmanlage/ });
  await fireEvent.click(button);
  expect(screen.getByRole('dialog', { name: 'Alarmanlage' })).toBeTruthy();
});

test('info_health counts the open problems of the health report', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      if (url.endsWith('/health')) return json({ status: 'problems', checked_at: null, problems: [{}, {}, {}] });
      if (url.endsWith('/devices')) return json({ devices: [] });
      return json({ error: { code: 'not_found' } }, 404);
    })
  );
  render(Subheader, { subheader: [{ id: 'i1', type: 'info_health' }], devices: [] });
  await waitFor(() => expect(valueOf('Probleme')).toBe('3'));
});

test('info_tasks shows due today and overdue over the visible lists', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      if (url.endsWith('/tasks/lists')) return json({ lists: [{ id: 'l1', overdue_count: 2 }, { id: 'l2', overdue_count: 1 }] });
      const task = (due_date: string, done_at: string | null = null) => ({ id: due_date, due_date, done_at, overdue: due_date < '2026-11-24' });
      if (url.endsWith('/tasks/lists/l1'))
        return json({ today: '2026-11-24', next_day_at: '2026-11-25T00:00:00Z', list: { id: 'l1' }, tasks: [task('2026-11-24'), task('2026-11-20'), task('2026-11-30')] });
      if (url.endsWith('/tasks/lists/l2'))
        return json({ today: '2026-11-24', next_day_at: '2026-11-25T00:00:00Z', list: { id: 'l2' }, tasks: [task('2026-11-24'), task('')] });
      return json({ error: { code: 'not_found' } }, 404);
    })
  );
  render(Subheader, { subheader: [{ id: 'i1', type: 'info_tasks' }], devices: [] });
  await waitFor(() => expect(valueOf('heute fällig')).toBe('2'));
  expect(valueOf('überfällig')).toBe('3');
});

test('an empty subheader renders no element', () => {
  const { container } = render(Subheader, { subheader: [], devices: [] });
  expect(container.querySelector('.subheader')).toBeNull();
  // Nothing the viewer may see: no element either (and nothing reveals the hidden capability).
  const other = render(Subheader, { subheader: [{ id: 'i1', type: 'info_value', capability_id: 'hidden' }], devices: [] });
  expect(other.container.querySelector('.subheader')).toBeNull();
});

test('the chip list has an accessible name, and leaving the page ends the live subscription', () => {
  const subheader: SubWidget[] = [{ id: 'i1', type: 'info_count', config: { display_type: 'light' } }];
  const { unmount } = render(Subheader, { subheader, devices: [dev(cap('l1', 'light', { on: true }))] });
  expect(screen.getByRole('list', { name: 'Infozeile' })).toBeTruthy();
  expect(watched.ids).toEqual(['l1']);
  unmount();
  expect(watched.ids).toEqual([]);
});

test('info_value chips of one device are told apart by the value ("Wohnzimmer · Luftfeuchte"); own names and single chips stay as they are', () => {
  const room = { id: 'a1', name: 'Wohnzimmer', position: 0 };
  const t = cap('t1', 'temperature', { value: 21.8 }, { device_id: 'sensor' });
  const h = cap('h1', 'humidity', { value: 46 }, { device_id: 'sensor' });
  const sensor: Device = { id: 'sensor', name: 'Klimasensor Wohnzimmer', area: room, manufacturer: '', model: '', category: '', is_group: false, capabilities: [t, h] };
  const other = dev(cap('x', 'temperature', { value: 5 }), { name: 'Außenfühler' });
  const named = render(Subheader, {
    subheader: [
      { id: 'i1', type: 'info_value', capability_id: 't1' },
      { id: 'i2', type: 'info_value', capability_id: 'h1' },
      { id: 'i3', type: 'info_value', capability_id: 'x' }
    ],
    devices: [sensor, other]
  });
  const labels = [...named.container.querySelectorAll('.label')].map((e) => e.textContent);
  expect(labels).toEqual(['Wohnzimmer · Temperatur', 'Wohnzimmer · Luftfeuchte', 'Außenfühler']);
  named.unmount();
  // an own name wins; the other chip of the device is then no longer ambiguous
  const own = render(Subheader, {
    subheader: [
      { id: 'i1', type: 'info_value', capability_id: 't1', config: { name: 'Raumtemperatur' } },
      { id: 'i2', type: 'info_value', capability_id: 'h1' }
    ],
    devices: [sensor]
  });
  expect([...own.container.querySelectorAll('.label')].map((e) => e.textContent)).toEqual(['Raumtemperatur', 'Klimasensor Wohnzimmer']);
});
