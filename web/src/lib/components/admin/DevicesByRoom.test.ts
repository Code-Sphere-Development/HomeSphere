// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import type { AdminDevice } from '$lib/admin/types';
import DevicesByRoom from './DevicesByRoom.svelte';

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
const dev = (id: string, name: string, area_id: string | null, availability = 'available') =>
  ({ id, name, area_id, is_group: false, capabilities: [], sources: [{ plugin_id: 'zigbee', external_id: id, identifiers: [] }], availability }) as unknown as AdminDevice;
const areas = [
  { id: 'k', name: 'Küche', position: 0, floor_id: 'eg' },
  { id: 'b', name: 'Bad', position: 1, floor_id: 'og' }
];
const floors = [
  { id: 'og', name: 'Obergeschoss', level: 1, icon: '' },
  { id: 'eg', name: 'Erdgeschoss', level: 0, icon: '' }
];
let patches: { url: string; body: unknown }[];

beforeEach(() => {
  locale.set('de');
  patches = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      patches.push({ url, body: JSON.parse(String(init?.body)) });
      return json({});
    })
  );
});
afterEach(() => vi.unstubAllGlobals());

const devices = [dev('d1', 'Stehlampe', 'k'), dev('d2', 'Sensor', null, 'unavailable'), dev('d3', 'Aktor', null)];

test('"Ohne Raum" first and open; rooms by floor with their devices as links', () => {
  render(DevicesByRoom, { devices, areas, floors, pluginName: (id: string) => (id === 'zigbee' ? 'Zigbee' : id), onchanged: () => {} });
  const rooms = [...document.querySelectorAll('details')];
  expect(rooms.map((r) => r.querySelector('.title')!.textContent)).toEqual(['Ohne Raum', 'Küche', 'Bad']);
  expect(rooms[0].open).toBe(true);
  expect(rooms[1].open).toBe(false);
  expect(screen.getAllByRole('heading', { level: 4 }).map((h) => h.textContent)).toEqual(['Erdgeschoss', 'Obergeschoss']);
  expect(within(rooms[1]).getByRole('link', { name: 'Stehlampe' }).getAttribute('href')).toBe('/admin/devices/d1');
  expect(within(rooms[0]).getByText(/Zigbee · Nicht erreichbar/)).toBeTruthy();
  expect(rooms[0].textContent).toContain('2 Geräte');
});

test('a room chosen for a device is saved at once; several devices at a time, too', async () => {
  const onchanged = vi.fn();
  render(DevicesByRoom, { devices, areas, floors, pluginName: (id: string) => id, onchanged });
  await fireEvent.change(screen.getByLabelText('Raum für Sensor'), { target: { value: 'b' } });
  await waitFor(() => expect(patches).toEqual([{ url: '/api/v1/admin/devices/d2', body: { area_id: 'b' } }]));
  await waitFor(() => expect(onchanged).toHaveBeenCalled());
  expect(await screen.findByText('„Sensor“ ist jetzt in Bad.')).toBeTruthy();

  patches = [];
  await fireEvent.click(screen.getByLabelText('Sensor auswählen'));
  await fireEvent.click(screen.getByLabelText('Aktor auswählen'));
  const bulk = screen.getByLabelText('Ausgewählte (2) zuweisen an') as HTMLSelectElement;
  const orig = bulk.querySelector.bind(bulk);
  bulk.querySelector = ((q: string) => (q === ':checked' ? [...bulk.options].find((o) => o.value === 'k') : orig(q))) as typeof bulk.querySelector;
  await fireEvent.change(bulk, { target: { value: 'k' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Zuweisen' }));
  await waitFor(() => expect(patches.map((p) => p.url)).toEqual(['/api/v1/admin/devices/d2', '/api/v1/admin/devices/d3']));
  expect(await screen.findByText('2 Geräte sind jetzt in Küche.')).toBeTruthy();
});

test('a failed single choice resets its select and shows the error; the list is reloaded', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => json({ error: { code: 'internal', message: 'kaputt' } }, 500)));
  const onchanged = vi.fn();
  render(DevicesByRoom, { devices, areas, floors, pluginName: (id: string) => id, onchanged });
  const select = screen.getByLabelText('Raum für Sensor') as HTMLSelectElement;
  await fireEvent.change(select, { target: { value: 'b' } });
  await waitFor(() => expect(screen.getByRole('alert')).toBeTruthy());
  expect(select.value).toBe('');
  expect(onchanged).toHaveBeenCalled();
  expect(screen.getByRole('status').textContent).toBe('');
});

test('a partly failed bulk assignment reports what was saved, keeps only the rest chosen and reloads', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => (url.endsWith('/d3') ? json({ error: { code: 'internal', message: 'kaputt' } }, 500) : json({})))
  );
  const onchanged = vi.fn();
  render(DevicesByRoom, { devices, areas, floors, pluginName: (id: string) => id, onchanged });
  await fireEvent.click(screen.getByLabelText('Sensor auswählen'));
  await fireEvent.click(screen.getByLabelText('Aktor auswählen'));
  const bulk = screen.getByLabelText('Ausgewählte (2) zuweisen an') as HTMLSelectElement;
  const orig = bulk.querySelector.bind(bulk);
  bulk.querySelector = ((q: string) => (q === ':checked' ? [...bulk.options].find((o) => o.value === 'k') : orig(q))) as typeof bulk.querySelector;
  await fireEvent.change(bulk, { target: { value: 'k' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Zuweisen' }));
  expect(await screen.findByText('„Sensor“ ist jetzt in Küche.')).toBeTruthy();
  expect(screen.getByRole('alert')).toBeTruthy();
  expect(onchanged).toHaveBeenCalled();
  // The saved device left the choice, the failed one stays chosen.
  expect((screen.getByLabelText('Sensor auswählen') as HTMLInputElement).checked).toBe(false);
  expect((screen.getByLabelText('Aktor auswählen') as HTMLInputElement).checked).toBe(true);
  expect(screen.getByLabelText('Ausgewählte (1) zuweisen an')).toBeTruthy();
});

test('without any floor there are no floor headings; with floors there are', () => {
  const flat = areas.map((a) => ({ ...a, floor_id: null }));
  const { unmount } = render(DevicesByRoom, { devices, areas: flat, floors: [], pluginName: (id: string) => id, onchanged: () => {} });
  expect(screen.queryAllByRole('heading', { level: 4 })).toHaveLength(0);
  expect(screen.getAllByText('Küche').length).toBeGreaterThan(0);
  unmount();
  render(DevicesByRoom, { devices, areas, floors, pluginName: (id: string) => id, onchanged: () => {} });
  expect(screen.getAllByRole('heading', { level: 4 }).map((h) => h.textContent)).toEqual(['Erdgeschoss', 'Obergeschoss']);
});

test('disabled devices are not part of the health view', () => {
  const list = [dev('d1', 'Stehlampe', 'k'), { ...dev('d2', 'Alter Sensor', null, 'unavailable'), disabled: true } as AdminDevice];
  render(DevicesByRoom, { devices: list, areas, floors, pluginName: (id: string) => id, onchanged: () => {} });
  expect(screen.queryByText('Alter Sensor')).toBeNull();
  expect(screen.getByRole('link', { name: 'Stehlampe' })).toBeTruthy();
});
