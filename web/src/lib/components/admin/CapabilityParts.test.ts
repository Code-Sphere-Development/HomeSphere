// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import type { AdminCapability } from '$lib/admin/types';
import type { Capability } from '$lib/devices';
import CapabilityParts from './CapabilityParts.svelte';

const ALL = ['turn_on', 'turn_off', 'toggle', 'set_brightness', 'set_color_temp', 'set_color'];

const admin: AdminCapability = {
  id: 'l1',
  device_id: 'd1',
  key: 'light',
  name: 'Licht',
  type: 'light',
  display_override: '',
  display_type: 'light',
  security_relevant: false,
  confirms_state: true,
  require_pin: false,
  expected_offline: false,
  offline_windows: [],
  stale_after_seconds: null,
  position: 0,
  availability: 'available'
};

function view(commands: string[], reported: unknown, availability = 'available'): Capability {
  return {
    id: 'l1',
    device_id: 'd1',
    key: 'light',
    name: 'Licht',
    type: 'light',
    display_type: 'light',
    security_relevant: false,
    require_pin: false,
    confirms_state: true,
    attributes: { min_kelvin: 2000, max_kelvin: 6500 },
    level: 'control',
    state: { availability, reported, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false },
    commands
  } as Capability;
}

const FULL = { on: true, brightness: 50, color_temp: 3000, color: '#ff0000' };

let fetchMock: ReturnType<typeof vi.fn>;
const sent = () => fetchMock.mock.calls.map((c) => JSON.parse((c[1] as RequestInit).body as string));
const partsOf = (container: HTMLElement) => [...container.querySelectorAll('.cap-row')].map((r) => r.getAttribute('data-part'));

beforeEach(() => {
  locale.set('de');
  fetchMock = vi.fn(
    async () => new Response(JSON.stringify({ pending: true, skipped: [] }), { status: 200, headers: { 'Content-Type': 'application/json' } })
  );
  vi.stubGlobal('fetch', fetchMock);
});
afterEach(() => vi.unstubAllGlobals());

function mount(v: Capability | undefined, extra: Record<string, unknown> = {}) {
  const onsettings = vi.fn();
  const onstats = vi.fn();
  const r = render(CapabilityParts, { props: { cap: admin, view: v, onsettings, onstats, ...extra } });
  return { ...r, onsettings, onstats };
}

test('one row per part in the order on/off, brightness, colour temperature, colour', () => {
  const { container } = mount(view(ALL, FULL));
  expect(partsOf(container)).toEqual(['power', 'brightness', 'color_temp', 'color']);
  expect([...container.querySelectorAll('.cap-row')].map((r) => r.getAttribute('aria-label'))).toEqual([
    'An/Aus',
    'Helligkeit',
    'Farbtemperatur',
    'Farbe'
  ]);
  expect(screen.getByText('50 %')).toBeTruthy();
  expect(screen.getByText('3000 K')).toBeTruthy();
  expect(screen.getByText('#FF0000')).toBeTruthy();
});

test('only rows for offered commands exist', () => {
  const { container } = mount(view(['turn_on', 'turn_off', 'set_brightness'], { on: false, brightness: 10 }));
  expect(partsOf(container)).toEqual(['power', 'brightness']);
  expect(screen.queryByLabelText('Licht: Farbtemperatur')).toBeNull();
  expect(screen.queryByLabelText('Licht: Farbe')).toBeNull();
});

test('colour temperature and colour rows exist by their commands, without a reported value they show a dash', () => {
  const { container } = mount(view(ALL, { on: true, brightness: 50 }));
  expect(partsOf(container)).toEqual(['power', 'brightness', 'color_temp', 'color']);
  const kelvinRow = container.querySelector('[data-part="color_temp"]') as HTMLElement;
  const colorRow = container.querySelector('[data-part="color"]') as HTMLElement;
  expect(within(kelvinRow).getByText('–')).toBeTruthy();
  expect(within(colorRow).getByText('–')).toBeTruthy();
});

test('a mode change of the lamp does not remove a row', async () => {
  const r = mount(view(ALL, FULL));
  expect(partsOf(r.container)).toHaveLength(4);
  await r.rerender({ cap: admin, view: view(ALL, { on: true, brightness: 50 }), onsettings: r.onsettings, onstats: r.onstats });
  expect(partsOf(r.container)).toEqual(['power', 'brightness', 'color_temp', 'color']);
});

test('a light that only offers toggle gets the on/off row, which sends toggle', async () => {
  const { container } = mount(view(['toggle'], { on: false }));
  expect(partsOf(container)).toEqual(['power']);
  await fireEvent.click(screen.getByRole('switch', { name: 'Licht: An/Aus' }));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  expect(sent()[0]).toMatchObject({ name: 'toggle' });
});

test('a light without any known part never gets the whole dashboard control into a slim row', () => {
  const { container } = mount(view(['set_effect'], { on: true, brightness: 50 }));
  expect(partsOf(container)).toEqual([null]);
  expect(screen.queryByRole('switch')).toBeNull();
  expect(screen.queryByRole('slider')).toBeNull();
  expect(container.querySelector('.field')).toBeNull();
});

test('every control is named "<capability>: <part>"', () => {
  mount(view(ALL, FULL));
  expect(screen.getByRole('switch', { name: 'Licht: An/Aus' })).toBeTruthy();
  expect(screen.getByRole('slider', { name: 'Licht: Helligkeit' })).toBeTruthy();
  expect(screen.getByRole('slider', { name: 'Licht: Farbtemperatur' })).toBeTruthy();
  expect(screen.getByLabelText('Licht: Farbe')).toBeTruthy();
});

test('each row sends its own command with its own arguments', async () => {
  mount(view(ALL, FULL));
  await fireEvent.click(screen.getByRole('switch', { name: 'Licht: An/Aus' }));
  await fireEvent.change(screen.getByRole('slider', { name: 'Licht: Helligkeit' }), { target: { value: '80' } });
  await fireEvent.change(screen.getByRole('slider', { name: 'Licht: Farbtemperatur' }), { target: { value: '4000' } });
  await fireEvent.change(screen.getByLabelText('Licht: Farbe'), { target: { value: '#00ff00' } });
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(4));
  expect(sent()).toMatchObject([
    { name: 'turn_off' },
    { name: 'set_brightness', args: { value: 80 } },
    { name: 'set_color_temp', args: { kelvin: 4000 } },
    { name: 'set_color', args: { rgb: '#00ff00' } }
  ]);
});

test('statistics and settings are only on the first row, the others keep the column', () => {
  const { container } = mount(view(ALL, FULL));
  expect(screen.getAllByRole('button', { name: /Einstellungen/ })).toHaveLength(1);
  expect(screen.getAllByRole('button', { name: /Statistik/ })).toHaveLength(1);
  const rows = [...container.querySelectorAll('.cap-row')] as HTMLElement[];
  expect(within(rows[0]).getByRole('button', { name: /Einstellungen/ })).toBeTruthy();
  for (const r of rows.slice(1)) {
    expect(r.querySelectorAll('.tools .icon-btn.blank')).toHaveLength(2);
    expect(r.querySelectorAll('.tools button')).toHaveLength(0);
  }
});

test("the first row's buttons call the capability's handlers", async () => {
  const { onsettings, onstats } = mount(view(ALL, FULL));
  await fireEvent.click(screen.getByRole('button', { name: /Einstellungen/ }));
  await fireEvent.click(screen.getByRole('button', { name: /Statistik/ }));
  expect(onsettings).toHaveBeenCalledTimes(1);
  expect(onstats).toHaveBeenCalledTimes(1);
});

test('a group shows "x von y an" and offers the colour rows without reported values', () => {
  const { container } = mount(view(ALL, { on: true, on_count: 3, member_count: 5 }), { isGroup: true });
  expect(screen.getByText('3 von 5 an')).toBeTruthy();
  expect(partsOf(container)).toEqual(['power', 'brightness', 'color_temp', 'color']);
});

test('a single light shows no group count', () => {
  mount(view(ALL, { ...FULL, on_count: 3, member_count: 5 }));
  expect(screen.queryByText('3 von 5 an')).toBeNull();
});

test('an error of a part stays with its row', async () => {
  fetchMock.mockImplementationOnce(
    async () => new Response(JSON.stringify({ error: 'kaputt' }), { status: 500, headers: { 'Content-Type': 'application/json' } })
  );
  const { container } = mount(view(ALL, FULL));
  await fireEvent.change(screen.getByRole('slider', { name: 'Licht: Helligkeit' }), { target: { value: '20' } });
  const row = container.querySelector('[data-part="brightness"]') as HTMLElement;
  await waitFor(() => expect(within(row).getByRole('alert')).toBeTruthy());
});

test('an unavailable light says so once, in the first row; the other controls are only disabled', () => {
  const { container } = mount(view(ALL, FULL, 'unavailable'));
  expect(container.querySelectorAll('[data-status]')).toHaveLength(1);
  expect(screen.getAllByText('nicht verfügbar')).toHaveLength(1);
  expect(container.querySelector('[data-part="power"] [data-status="unavailable"]')).not.toBeNull();
  expect((screen.getByRole('slider', { name: 'Licht: Helligkeit' }) as HTMLInputElement).disabled).toBe(true);
  expect((screen.getByLabelText('Licht: Farbe') as HTMLInputElement).disabled).toBe(true);
});

test('the local "wird geschaltet" of a command stays in the row that sent it', async () => {
  const { container } = mount(view(ALL, FULL));
  await fireEvent.change(screen.getByRole('slider', { name: 'Licht: Helligkeit' }), { target: { value: '70' } });
  const row = container.querySelector('[data-part="brightness"]') as HTMLElement;
  await waitFor(() => expect(row.querySelector('[data-status="pending"]')).not.toBeNull());
  expect(container.querySelectorAll('[data-status="pending"]')).toHaveLength(1);
});

test('with several lights in a box their rows carry the light\'s name', () => {
  const { container } = mount(view(ALL, FULL), { prefix: 'Decke' });
  expect([...container.querySelectorAll('.cap-row')].map((r) => r.getAttribute('aria-label'))).toEqual([
    'Decke · An/Aus',
    'Decke · Helligkeit',
    'Decke · Farbtemperatur',
    'Decke · Farbe'
  ]);
  expect(screen.getByText('Decke · Helligkeit')).toBeTruthy();
  expect(screen.getByRole('slider', { name: 'Licht: Helligkeit' })).toBeTruthy();
});

test('a pending state shows its badge only in the first row', () => {
  const v = view(ALL, FULL);
  const { container } = mount({ ...v, state: { ...v.state, pending: true } } as Capability);
  expect(container.querySelectorAll('[data-status="pending"]')).toHaveLength(1);
  expect(container.querySelector('[data-part="power"] [data-status="pending"]')).not.toBeNull();
});

test('without the viewer form it is the plain row with the capability name', () => {
  const { container } = mount(undefined);
  expect([...container.querySelectorAll('.cap-row')].map((r) => r.getAttribute('aria-label'))).toEqual(['Licht']);
  expect(partsOf(container)).toEqual([null]);
});

test('english names', () => {
  locale.set('en');
  const { container } = mount(view(ALL, FULL));
  expect([...container.querySelectorAll('.cap-row')].map((r) => r.getAttribute('aria-label'))).toEqual([
    'On/off',
    'Brightness',
    'Colour temperature',
    'Colour'
  ]);
});
