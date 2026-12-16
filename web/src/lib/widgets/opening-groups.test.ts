// @vitest-environment happy-dom
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { Capability, Device } from '$lib/devices';
import { locale, t } from '$lib/i18n';
import OpeningList from './builtin/OpeningList.svelte';
import type { WidgetHost, WidgetProps } from './contract';
import { openCount, openingRows } from './home-data';

const api = vi.hoisted(() => ({ devices: [] as unknown[], request: vi.fn() }));
vi.mock('$lib/api', async (orig) => ({ ...(await orig<typeof import('$lib/api')>()), request: api.request }));
vi.mock('$lib/ws', () => ({
  states: { subscribe: (run: (m: Map<string, unknown>) => void) => (run(new Map()), () => {}) },
  subscribe: () => {},
  unsubscribe: () => {},
  onAccessChanged: () => () => {},
  onDeviceChanged: () => () => {},
  onReconnected: () => () => {}
}));

let n = 0;
function cap(display: string, reported: unknown, over: Partial<Capability> = {}): Capability {
  return {
    id: `c${++n}`,
    device_id: 'd',
    key: 'k',
    name: '',
    type: 'binary_sensor',
    display_type: display,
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
const at = (c: Capability, iso: string): Capability => ({ ...c, state: { ...c.state, reported_at: iso } });
function dev(name: string, caps: Capability[], area: string | null = null, isGroup = false): Device {
  const id = `dev-${++n}`;
  return {
    id,
    name,
    area: area ? { id: `a-${area}`, name: area, position: 0 } : null,
    manufacturer: '',
    model: '',
    category: '',
    is_group: isGroup,
    capabilities: caps.map((c) => ({ ...c, device_id: id }))
  };
}
/** A contact group over the given contact capabilities (the state as the core derives it). */
function group(name: string, members: Capability[], area: string | null = null, display = 'window', over: Partial<Capability> = {}): Device {
  const open = members.filter((m) => (m.state.reported as { on: boolean }).on).length;
  return dev(name, [cap(display, { on: open > 0, on_count: open, member_count: members.length }, { members: members.map((m) => m.id), ...over })], area, true);
}
const w = (name: string, on: boolean, area: string | null = null, iso: string | null = null) => {
  const c = cap('window', { on });
  return dev(name, [iso ? at(c, iso) : c], area);
};
const contact = (d: Device) => d.capabilities[0];

const host = { t: (k: string, p?: Record<string, string | number>) => t(k, p), get locale() { return 'de'; } } as unknown as WidgetHost;
const props = (config: Record<string, unknown> = {}): WidgetProps => ({ config, bound: [], size: { w: 4, h: 4 }, formFactor: 'desktop', readOnly: false, host });
const names = (rows: { name: string }[]) => rows.map((r) => r.name);

beforeEach(() => {
  locale.set('de');
  api.devices = [];
  api.request.mockImplementation(async (_m: string, path: string) => {
    if (path === '/devices') return { devices: api.devices };
    throw new Error(`unexpected ${path}`);
  });
});
afterEach(() => cleanup());

test('a group replaces its members; open if one is open, the earliest open time counts', () => {
  const a = w('Fenster A', false);
  const b = w('Fenster B', true, null, '2026-12-03T09:00:00.000Z');
  const c = w('Fenster C', true, null, '2026-12-03T08:00:00.000Z');
  const g = group('Obergeschoss', [contact(a), contact(b), contact(c)]);
  const rows = openingRows([a, b, c, g], () => undefined, {});
  expect(names(rows)).toEqual(['Obergeschoss']);
  expect(rows[0].state).toBe('open');
  expect(rows[0].since).toBe('2026-12-03T08:00:00.000Z');
  expect(rows[0].members?.map((m) => m.name)).toEqual(['Fenster B', 'Fenster C', 'Fenster A']);
  // The header counts the physical windows, not the rows.
  expect(openCount(rows)).toBe(2);
});

test('a group of closed contacts is closed; a contact without a group stays a row; unavailable is unknown', () => {
  const a = w('A', false);
  const b = w('B', false);
  const lone = w('Einzeln', true);
  const rows = openingRows([a, b, lone, group('Zu', [contact(a), contact(b)])], () => undefined, {});
  expect(rows.map((r) => [r.name, r.state])).toEqual([
    ['Einzeln', 'open'],
    ['Zu', 'closed']
  ]);
  const u = dev('U', [cap('window', { on: false }, { state: { ...cap('window', {}).state, availability: 'unavailable', reported: {} } })]);
  expect(openingRows([u, group('G', [contact(u)])], () => undefined, {})[0].state).toBe('unknown');
});

test('a contact in two groups is in both and not alone; nested groups show the outermost only', () => {
  const a = w('A', false);
  const b = w('B', false);
  const c = w('C', false);
  const g1 = group('G1', [contact(a), contact(b)]);
  const g2 = group('G2', [contact(b), contact(c)]);
  expect(names(openingRows([a, b, c, g1, g2], () => undefined, {}))).toEqual(['G1', 'G2']);
  const outer = group('Alle', [contact(a), contact(b), contact(c)]);
  expect(names(openingRows([a, b, c, g1, outer], () => undefined, {}))).toEqual(['Alle']);
});

test('members the viewer does not see are missing; a group without members falls back to nothing', () => {
  const a = w('A', false);
  const hidden = { ...w('Versteckt', true), capabilities: [{ ...cap('window', { on: true }), level: 'none' }] };
  // The core already leaves a hidden member out of `members`.
  const g = group('Teil', [contact(a)]);
  const rows = openingRows([a, hidden as Device, g], () => undefined, {});
  expect(names(rows)).toEqual(['Teil']);
  expect(rows[0].members?.map((m) => m.name)).toEqual(['A']);
  // An older core sends no `members`: the group is skipped, the contacts show.
  const old = { ...g, capabilities: [{ ...g.capabilities[0], members: undefined }] };
  expect(names(openingRows([a, old], () => undefined, {}))).toEqual(['A']);
});

test('option combine_groups off: only single contacts, as before', () => {
  const a = w('A', true);
  const g = group('G', [contact(a)]);
  const rows = openingRows([a, g], () => undefined, { combine_groups: false });
  expect(names(rows)).toEqual(['A']);
  expect(rows[0].members).toBeUndefined();
});

test('room filter: a group is in if it or one of its members is', () => {
  const a = w('A', false, 'Bad');
  const b = w('B', false, 'Küche');
  const g = group('G', [contact(a), contact(b)], 'Flur');
  expect(names(openingRows([a, b, g], () => undefined, { area_ids: ['a-Bad'] }))).toEqual(['G']);
  expect(names(openingRows([a, b, g], () => undefined, { area_ids: ['a-Flur'] }))).toEqual(['G']);
  expect(names(openingRows([a, b, g], () => undefined, { area_ids: ['a-Keller'] }))).toEqual([]);
});

test('widget: one row for the group, "1 von 3 offen" in the warning colour, expands and collapses', async () => {
  const a = w('Fenster A', false);
  const b = w('Fenster B', true, null, '2026-12-03T08:00:00.000Z');
  const c = w('Fenster C', false);
  api.devices = [a, b, c, group('Obergeschoss', [contact(a), contact(b), contact(c)], 'Flur')];
  const { container } = render(OpeningList, props());
  await waitFor(() => expect(container.querySelectorAll('ul.rows > li').length).toBe(1));
  const li = container.querySelector('li.group') as HTMLElement;
  expect(li.getAttribute('data-state')).toBe('open');
  expect(li.textContent).toContain('1 von 3 offen');
  expect(li.textContent).toContain('Flur · 3 Fenster');
  expect(screen.getAllByText('1 offen').length).toBeGreaterThan(0);
  const button = li.querySelector('button') as HTMLButtonElement;
  expect(button.getAttribute('aria-expanded')).toBe('false');
  expect(li.querySelector('ul.members')).toBeNull();
  await fireEvent.click(button);
  expect(button.getAttribute('aria-expanded')).toBe('true');
  expect(button.getAttribute('aria-controls')).toBe(li.querySelector('ul.members')!.id);
  expect([...li.querySelectorAll('.members .name')].map((x) => x.textContent)).toEqual(['Fenster B', 'Fenster A', 'Fenster C']);
  await fireEvent.click(button);
  expect(button.getAttribute('aria-expanded')).toBe('false');
  expect(li.querySelector('ul.members')).toBeNull();
});

test('widget: closed group says "geschlossen" and hides with show_closed off; lone contacts keep their row', async () => {
  const a = w('A', false);
  const b = w('B', false);
  const lone = w('Haustür', true);
  api.devices = [a, b, lone, group('Zu', [contact(a), contact(b)])];
  const first = render(OpeningList, props());
  await waitFor(() => expect(first.container.querySelectorAll('ul.rows > li').length).toBe(2));
  expect(first.container.querySelector('li.group')!.textContent).toContain('geschlossen');
  first.unmount();
  const second = render(OpeningList, props({ show_closed: false }));
  await waitFor(() => expect(second.container.querySelectorAll('ul.rows > li').length).toBe(1));
  expect(second.container.querySelector('li.group')).toBeNull();
  expect([...second.container.querySelectorAll('.name')].map((x) => x.textContent)).toEqual(['Haustür']);
});
