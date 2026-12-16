// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import type { Capability, Device } from '$lib/devices';
import { locale } from '$lib/i18n';
import { session } from '$lib/stores/session';
import DetailsOverlay from './DetailsOverlay.svelte';

vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$lib/ws', async () => {
  const { readable } = await import('svelte/store');
  return { states: readable(new Map()) };
});

const COMMANDS = ['turn_on', 'turn_off', 'play', 'pause', 'next', 'previous', 'set_volume', 'send_key'];
const KEYS = ['up', 'down', 'left', 'right', 'select', 'back', 'home', 'menu', 'play_pause', 'volume_up', 'volume_down'];

function player(over: Partial<Capability> = {}): Capability {
  return {
    id: 'c1',
    device_id: 'd1',
    key: 'main',
    name: 'Apple TV',
    type: 'media_player',
    display_type: 'media_player',
    security_relevant: false,
    require_pin: false,
    confirms_state: true,
    attributes: { keys: KEYS },
    level: 'control',
    state: { availability: 'available', reported: { on: true, playing: false }, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false },
    commands: COMMANDS,
    ...over
  } as Capability;
}
const device = (c: Capability, over: Partial<Device> = {}): Device => ({
  id: 'd1',
  name: 'Wohnzimmer',
  area: { id: 'a1', name: 'Wohnzimmer' } as Device['area'],
  manufacturer: '',
  model: '',
  category: '',
  is_group: false,
  capabilities: [c, { ...c, id: 'c2', name: 'Zweite' }],
  ...over
});

let fetchMock: ReturnType<typeof vi.fn>;
const sent = () => fetchMock.mock.calls.map(([, init]) => JSON.parse((init as RequestInit).body as string));
const open = (c: Capability, d: Device = device(c), readOnly = false) => render(DetailsOverlay, { cap: c, device: d, readOnly, onclose: () => {} });

beforeEach(() => {
  locale.set('de');
  session.set({ loaded: true, state: { user: { is_admin: false } } as never });
  fetchMock = vi.fn(async () => new Response(JSON.stringify({ pending: true, skipped: [] }), { status: 200, headers: { 'Content-Type': 'application/json' } }));
  vi.stubGlobal('fetch', fetchMock);
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

test('Medien-Popup: An/Aus-Schalter im Kopf, links neben dem Schließen-Knopf, sendet turn_off', async () => {
  const { container } = open(player());
  const head = container.querySelector('.head') as HTMLElement;
  const sw = within(head).getByRole('switch', { name: 'An/Aus' });
  expect(sw.getAttribute('aria-checked')).toBe('true');
  // Order in the header: title, switch, close button.
  const kids = [...head.children].map((c) => c.tagName + (c.className.includes('head-actions') ? '.actions' : ''));
  expect(kids).toEqual(['H2', 'DIV.actions', 'BUTTON']);
  // Not a second time in the body.
  expect(screen.getAllByRole('switch')).toHaveLength(1);
  await fireEvent.click(sw);
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  expect(sent()[0].name).toBe('turn_off');
});

test('Medien-Popup: Raumzeile entfällt, wenn der Titel den Raum schon nennt', () => {
  const { container } = open(player());
  expect(container.querySelector('.area')).toBeNull();
  cleanup();
  const c = player();
  const other = open(c, device(c, { area: { id: 'a2', name: 'Küche' } as Device['area'] }));
  expect(other.container.querySelector('.area')?.textContent).toBe('Küche');
});

test('Medien-Popup: kein Schalter ohne Ein/Aus oder bei Leserechten; Befehle bleiben gesperrt', () => {
  open(player({ commands: ['play', 'pause', 'send_key'] }));
  expect(screen.queryByRole('switch')).toBeNull();
  cleanup();
  open(player(), device(player()), true);
  expect(screen.queryByRole('switch')).toBeNull();
  cleanup();
  open(player({ level: 'view' }));
  expect(screen.queryByRole('switch')).toBeNull();
});

test('Medien-Popup: unter der Wiedergabe die Fernbedienung wie eine echte', async () => {
  const { container } = open(player());
  const remote = within(container.querySelector('[data-testid="detail-remote"]') as HTMLElement);
  expect(remote.getByRole('group', { name: 'Fernbedienung' })).toBeTruthy();
  await fireEvent.click(remote.getByRole('button', { name: 'OK' }));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  expect(sent()[0]).toMatchObject({ name: 'send_key', args: { key: 'select' } });
  // No channel keys: only the volume rocker.
  expect(remote.queryByRole('group', { name: 'Kanal' })).toBeNull();
});

test('Medien-Popup: Gerät ohne Tasten zeigt keine Fernbedienung', () => {
  const { container } = open(player({ commands: COMMANDS.filter((c) => c !== 'send_key'), attributes: {} }));
  expect(container.querySelector('[data-testid="detail-remote"]')).toBeNull();
});

test('Andere Gerätetypen: Kopf unverändert, kein Kopf-Slot', () => {
  const light = { ...player(), type: 'light', display_type: 'light', commands: ['turn_on', 'turn_off'], attributes: {} } as Capability;
  const { container } = open(light, device(light, { area: { id: 'a2', name: 'Flur' } as Device['area'] }));
  expect(container.querySelector('.head-actions')).toBeNull();
  expect(container.querySelector('.area')?.textContent).toBe('Flur');
});
