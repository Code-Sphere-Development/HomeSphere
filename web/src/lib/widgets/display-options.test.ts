// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { analyze, build, draftOf, validate } from '$lib/admin/schema';
import SchemaForm from '$lib/components/admin/SchemaForm.svelte';
import type { Capability, Device } from '$lib/devices';
import { locale, t } from '$lib/i18n';
import specs from './builtin-specs.json';
import BatteryList from './builtin/BatteryList.svelte';
import OpeningList from './builtin/OpeningList.svelte';
import Presence from './builtin/Presence.svelte';
import TileBody from './builtin/TileBody.svelte';
import TemperatureList from './builtin/TemperatureList.svelte';
import { deviceChoices } from './choices';
import type { WidgetHost, WidgetProps } from './contract';
import { entriesFor, entryIcon, entryName, pickBatteries, presenceOpts, shows } from './display';
import { openingRows, presenceRows } from './home-data';
import { fitRows } from './fit-rows';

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
function cap(key: string, display_type: string, type: string, reported: unknown): Capability {
  return {
    id: `c${++n}`,
    device_id: 'd',
    key,
    name: '',
    type,
    display_type,
    security_relevant: false,
    require_pin: false,
    confirms_state: false,
    attributes: {},
    level: 'view',
    state: { availability: 'available', reported, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false },
    commands: []
  };
}
function dev(name: string, caps: Capability[], area: string | null = null): Device {
  const id = `dev-${++n}`;
  return {
    id,
    name,
    area: area ? { id: `a-${area}`, name: area, position: 0 } : null,
    manufacturer: '',
    model: '',
    category: '',
    is_group: false,
    capabilities: caps.map((c) => ({ ...c, device_id: id }))
  };
}
const idOf = (d: Device, i = 0) => d.capabilities[i].id;

const host = { t: (k: string, p?: Record<string, string | number>) => t(k, p), locale: 'de' } as unknown as WidgetHost;
const props = (config: Record<string, unknown> = {}): WidgetProps => ({ config, bound: [], size: { w: 4, h: 4 }, formFactor: 'desktop', readOnly: false, host });
const schemaOf = (type: string) => specs.find((s) => s.type === type)!.config_schema;

beforeEach(() => {
  locale.set('de');
  api.devices = [];
  api.request.mockImplementation(async (_m: string, path: string) => {
    if (path === '/devices') return { devices: api.devices };
    return { points: [] };
  });
});
afterEach(() => cleanup());

// ------------------------------------------------------------- helpers

test('display helpers: flags default on, trimmed names, icons by mdi name', () => {
  expect(shows({}, 'show_bar')).toBe(true);
  expect(shows({ show_bar: false }, 'show_bar')).toBe(false);
  const cfg = { labels: { a: '  Küche ', b: '', c: 7 }, icons: { a: 'mdi:door', b: 'mdi:nope' } };
  expect(entryName(cfg, 'a', 'Orig')).toBe('Küche');
  expect(entryName(cfg, 'b', 'Orig')).toBe('Orig');
  expect(entryName(cfg, 'c', 'Orig')).toBe('Orig');
  expect(entryName({ labels: 'x' }, 'a', 'Orig')).toBe('Orig');
  expect(entryIcon(cfg, 'a', 'FALLBACK')).not.toBe('FALLBACK');
  expect(entryIcon(cfg, 'b', 'FALLBACK')).toBe('FALLBACK');
  expect(entryIcon(cfg, 'zzz')).toBeUndefined();
});

test('pickBatteries: fixed order of include_ids, exclude_ids, the N weakest', () => {
  const a = dev('A', [cap('battery', 'battery', 'sensor', { value: 50 })]);
  const b = dev('B', [cap('battery', 'battery', 'sensor', { value: 10 })]);
  const c = dev('C', [cap('battery', 'battery', 'sensor', { value: 90 })]);
  const d = dev('D', [cap('battery', 'battery', 'sensor', { value: 30 })]);
  const devices = [a, b, c, d];
  const live = () => undefined;
  const names = (cfg: Record<string, unknown>) => pickBatteries(devices, live, cfg).shown.map((r) => r.name);
  expect(names({})).toEqual(['B', 'D', 'A', 'C']);
  expect(names({ include_ids: [idOf(c), idOf(a), idOf(d)] })).toEqual(['C', 'A', 'D']);
  expect(names({ exclude_ids: [idOf(b)] })).toEqual(['D', 'A', 'C']);
  expect(names({ limit: 2 })).toEqual(['B', 'D']);
  // limit chooses the weakest, an include list still sets the order.
  expect(names({ include_ids: [idOf(c), idOf(a), idOf(d)], limit: 2 })).toEqual(['A', 'D']);
  expect(names({ only_low: true, warn_below: 40 })).toEqual(['B', 'D']);
  expect(pickBatteries(devices, live, { limit: 1 }).all).toHaveLength(4);
});

test('openingRows and presenceRows: include_ids fixes the order, exclude_ids drops', () => {
  const a = dev('A', [cap('o', 'window', 'binary_sensor', { on: true })], 'Bad');
  const b = dev('B', [cap('o', 'door', 'binary_sensor', { on: false })], 'Flur');
  const c = dev('C', [cap('o', 'window', 'binary_sensor', { on: false })], 'Küche');
  const ids = [a, b, c].map((d) => idOf(d));
  const names = (cfg: Record<string, unknown>) => openingRows([a, b, c], () => undefined, cfg).map((r) => r.name);
  expect(names({})).toEqual(['A', 'B', 'C']);
  expect(names({ include_ids: [ids[2], ids[0]] })).toEqual(['C', 'A']);
  expect(names({ exclude_ids: [ids[0]] })).toEqual(['B', 'C']);
  expect(entriesFor('opening_list', [a, b, c], { include_ids: [ids[2], ids[1]] }, () => undefined).map((e) => e.label)).toEqual(['C', 'B']);
  const p1 = cap('person:1', 'presence', 'binary_sensor', { on: false });
  p1.name = 'Anna';
  const p2 = cap('person:2', 'presence', 'binary_sensor', { on: true });
  p2.name = 'Ben';
  const devs = [dev('Helfer', [p1, p2])];
  const pn = (cfg: Record<string, unknown>) => presenceRows(devs, () => undefined, presenceOpts(cfg)).map((r) => r.name);
  expect(pn({})).toEqual(['Ben', 'Anna']); // home first
  expect(pn({ include_ids: [p1.id, p2.id] })).toEqual(['Anna', 'Ben']);
  expect(pn({ exclude_ids: [p1.id] })).toEqual(['Ben']);
});

test('entriesFor lists what the widget shows, in the order of the widget', () => {
  const door = dev('Haustür', [cap('o', 'door', 'binary_sensor', { on: true })], 'Flur');
  const win = dev('Fenster', [cap('o', 'window', 'binary_sensor', { on: false })], 'Bad');
  const closedOnly = entriesFor('opening_list', [win, door], { show_closed: false }, () => undefined);
  expect(closedOnly.map((e) => e.label)).toEqual(['Haustür']);
  expect(entriesFor('opening_list', [win, door], {}, () => undefined).map((e) => e.label)).toEqual(['Haustür', 'Fenster']);
  expect(entriesFor('opening_list', [win, door], {}, () => undefined)[0].value).toBe(idOf(door));
  expect(entriesFor('text', [door], {})).toEqual([]);
  const b1 = dev('Zwei', [cap('battery', 'battery', 'sensor', { value: 80 })]);
  const b2 = dev('Eins', [cap('battery', 'battery', 'sensor', { value: 20 })]);
  // The limit and only_low do not hide entries from the settings: all of the include set can be renamed.
  expect(entriesFor('battery_list', [b1, b2], { limit: 1, only_low: true }, () => undefined).map((e) => e.label)).toEqual(['Eins', 'Zwei']);
});

// ------------------------------------------------------------- schema and form

test('the display schemas become a form: group, per-entry maps, ordered list', () => {
  const choices = { entry: [{ value: 'c1', label: 'Tür' }], ...deviceChoices([dev('Sensor', [cap('battery', 'battery', 'sensor', { value: 1 })])]) };
  const fields = analyze(schemaOf('battery_list'), {}, choices)!;
  const by = Object.fromEntries(fields.map((f) => [f.name, f]));
  expect(by.labels).toMatchObject({ kind: 'map', mapKind: 'text', maxLength: 60, group: 'display' });
  expect(by.icons).toMatchObject({ kind: 'map', mapKind: 'icon', maxLength: 64 });
  expect(by.labels.options).toEqual([{ value: 'c1', label: 'Tür' }]);
  expect(by.include_ids).toMatchObject({ kind: 'array', ordered: true });
  expect(by.include_ids.options).toHaveLength(1);
  expect(by.show_bar).toMatchObject({ kind: 'boolean', def: true, group: 'display' });
  expect(analyze(schemaOf('tile'), {}, {})!.find((f) => f.name === 'icon')!.kind).toBe('icon');
});

test('maps: draft from the stored value, validation of icons, build drops empty entries', () => {
  const fields = analyze(schemaOf('opening_list'), {}, { entry: [{ value: 'c1', label: 'A' }] })!;
  const stored = { labels: { c1: 'Haustür', gone: 'Alt' }, icons: { c1: 'mdi:door' } };
  const draft = draftOf(fields, stored);
  expect(draft.labels).toEqual(stored.labels);
  draft.labels = { c1: ' Eingang ', gone: '' };
  draft.icons = { c1: 'door' };
  expect(validate(fields, draft)).toEqual({});
  const out = build(fields, draft, stored);
  expect(out.labels).toEqual({ c1: 'Eingang' });
  expect(out.icons).toEqual({ c1: 'mdi:door' });
  draft.icons = { c1: 'mdi:does-not-exist' };
  expect(validate(fields, draft).icons).toBeTruthy();
  draft.icons = {};
  draft.labels = {};
  expect('labels' in build(fields, draft, stored)).toBe(false);
  draft.labels = { c1: 'x'.repeat(61) };
  expect(validate(fields, draft).labels).toBeTruthy();
});

test('a box that is on by default sends false when switched off', () => {
  const fields = analyze(schemaOf('battery_list'), {}, {})!;
  const draft = draftOf(fields, {});
  expect(draft.show_bar).toBe(true);
  draft.show_bar = false;
  expect(build(fields, draft, {}).show_bar).toBe(false);
  draft.show_bar = true;
  expect(build(fields, draft, {}).show_bar).toBe(true);
});

test('the settings form: Anzeige section, names and icons per entry, order of the list', async () => {
  const a = dev('Haustür', [cap('o', 'door', 'binary_sensor', { on: false })], 'Flur');
  const b = dev('Fenster', [cap('o', 'window', 'binary_sensor', { on: false })], 'Bad');
  const entry = entriesFor('opening_list', [a, b], {}, () => undefined);
  expect(entry.map((e) => e.label)).toEqual(['Fenster', 'Haustür']); // both closed: by room
  const onsubmit = vi.fn();
  render(SchemaForm, { schema: schemaOf('opening_list'), value: { labels: { [entry[1].value]: 'Eingang' } }, onsubmit, choices: { entry }, formId: 'f' });
  expect(screen.getByText('Anzeige')).toBeTruthy();
  const nameInput = screen.getByPlaceholderText('Haustür') as HTMLInputElement;
  expect(nameInput.value).toBe('Eingang');
  await fireEvent.input(screen.getByPlaceholderText('Fenster'), { target: { value: 'Bad-Fenster' } });
  const icons = screen.getAllByPlaceholderText('mdi:…');
  expect(icons).toHaveLength(2);
  await fireEvent.input(icons[1], { target: { value: 'door' } });
  await fireEvent.click(screen.getByLabelText('Status anzeigen'));
  document.getElementById('f')!.dispatchEvent(new Event('submit', { cancelable: true }));
  expect(onsubmit).toHaveBeenCalledTimes(1);
  const v = onsubmit.mock.calls[0][0] as Record<string, unknown>;
  expect(v.labels).toEqual({ [entry[1].value]: 'Eingang', [entry[0].value]: 'Bad-Fenster' });
  expect(v.icons).toEqual({ [entry[1].value]: 'mdi:door' });
  expect(v.show_status).toBe(false);
  expect(v.show_closed).toBe(true);
});

test('the include list for batteries keeps the order and can be moved', async () => {
  const x = dev('X', [cap('battery', 'battery', 'sensor', { value: 5 })]);
  const y = dev('Y', [cap('battery', 'battery', 'sensor', { value: 6 })]);
  const choices = deviceChoices([x, y]);
  const onsubmit = vi.fn();
  render(SchemaForm, { schema: schemaOf('battery_list'), value: { include_ids: [idOf(y), idOf(x)] }, onsubmit, choices: { ...choices, entry: [] }, formId: 'g' });
  await fireEvent.click(screen.getByLabelText('Y nach unten'));
  document.getElementById('g')!.dispatchEvent(new Event('submit', { cancelable: true }));
  expect((onsubmit.mock.calls[0][0] as { include_ids: string[] }).include_ids).toEqual([idOf(x), idOf(y)]);
});

// ------------------------------------------------------------- widgets

test('BatteryList: custom names and icons, hidden bar and date, N weakest', async () => {
  const mk = (name: string, v: number) => dev(name, [{ ...cap('battery', 'battery', 'sensor', { value: v }), state: { ...cap('battery', 'battery', 'sensor', { value: v }).state, reported_at: '2026-12-01T10:00:00Z' } }]);
  const a = mk('A', 15);
  const b = mk('B', 55);
  const c = mk('C', 95);
  api.devices = [a, b, c];
  const { container, unmount } = render(BatteryList, props());
  await waitFor(() => expect(container.querySelectorAll('li').length).toBe(3));
  expect(container.querySelectorAll('li .bar').length).toBe(3);
  expect(container.querySelectorAll('li .date').length).toBe(3);
  unmount();
  const second = render(BatteryList, props({ show_bar: false, show_date: false, labels: { [idOf(a)]: 'Rauchmelder' }, icons: { [idOf(a)]: 'mdi:door' }, limit: 2 }));
  await waitFor(() => expect(second.container.querySelectorAll('li').length).toBe(2));
  expect(second.container.querySelectorAll('li .bar').length).toBe(0);
  expect(second.container.querySelectorAll('li .date').length).toBe(0);
  const first = second.container.querySelector('li .nm')!;
  expect(first.textContent).toContain('Rauchmelder');
  expect(first.querySelector('svg')).toBeTruthy();
  // Every row has its level icon, a's own icon wins over it.
  const icons = [...second.container.querySelectorAll('li .nm svg path')].map((x) => x.getAttribute('d'));
  expect(icons).toHaveLength(2);
  expect(icons[0]).not.toBe(icons[1]);
});

test('BatteryList: show_icon off hides the icons, show_area puts the room under the name', async () => {
  api.devices = [dev('A', [cap('battery', 'battery', 'sensor', { value: 15 })], 'Küche')];
  const { container } = render(BatteryList, props({ show_icon: false, show_area: true, show_date: false }));
  await waitFor(() => expect(container.querySelectorAll('li').length).toBe(1));
  expect(container.querySelectorAll('li .nm svg').length).toBe(0);
  expect(container.querySelector('li .area')!.textContent).toBe('Küche');
});

test('BatteryList: replace hint sits under the name; a custom icon is shown even without show_icon', async () => {
  const a = dev('A', [cap('battery', 'battery', 'sensor', { value: 60, replace: true })]);
  api.devices = [a];
  const { container } = render(BatteryList, props({ show_icon: false, show_date: false, icons: { [idOf(a)]: 'mdi:door' } }));
  await waitFor(() => expect(container.querySelectorAll('li').length).toBe(1));
  expect(container.querySelector('li .sub .replace')!.textContent).toBe('tauschen');
  expect(container.querySelectorAll('li .nm svg').length).toBe(1);
  expect(container.querySelector('li .ico.auto')).toBeNull();
});

test('BatteryList: the "more" line opens a dialog with the complete list', async () => {
  api.devices = [15, 55, 95].map((v, k) => dev(`D${k}`, [cap('battery', 'battery', 'sensor', { value: v })]));
  // jsdom has no layout: one row fits into the tile.
  const proto = HTMLElement.prototype;
  Object.defineProperty(proto, 'clientHeight', { get: () => 10, configurable: true });
  Object.defineProperty(proto, 'scrollHeight', {
    get(this: HTMLElement) {
      return this.classList.contains('health') ? (Array.from(this.querySelectorAll<HTMLElement>('li')).filter((li) => li.style.display !== 'none').length + (this.querySelector('.more-rows') ? 1 : 0)) * 10 : 10;
    },
    configurable: true
  });
  try {
    const { container } = render(BatteryList, props());
    const more = await waitFor(() => {
      const b = container.querySelector<HTMLButtonElement>('.more-rows button');
      expect(b).toBeTruthy();
      return b!;
    });
    expect(more.textContent).toBe('+2 weitere');
    expect(screen.queryByRole('dialog')).toBeNull();
    await fireEvent.click(more);
    const dialog = screen.getByRole('dialog');
    expect(dialog.querySelectorAll('li').length).toBe(3);
    await fireEvent.click(screen.getByLabelText('Schließen'));
    expect(screen.queryByRole('dialog')).toBeNull();
  } finally {
    delete (proto as unknown as Record<string, unknown>).clientHeight;
    delete (proto as unknown as Record<string, unknown>).scrollHeight;
  }
});

test('BatteryList: explicit list in a fixed order', async () => {
  const mk = (name: string, v: number) => dev(name, [cap('battery', 'battery', 'sensor', { value: v })]);
  const a = mk('A', 15);
  const b = mk('B', 55);
  const c = mk('C', 95);
  api.devices = [a, b, c];
  const { container } = render(BatteryList, props({ include_ids: [idOf(c), idOf(a)] }));
  await waitFor(() => expect(container.querySelectorAll('li').length).toBe(2));
  expect([...container.querySelectorAll('li .nm')].map((x) => x.textContent)).toEqual(['C', 'A']);
});

test('OpeningList grid: icon and name only, state by colour, N columns', async () => {
  const door = dev('Haustür', [cap('o', 'door', 'binary_sensor', { on: true })], 'Flur');
  const win = dev('Fenster', [cap('o', 'window', 'binary_sensor', { on: false })], 'Bad');
  api.devices = [door, win];
  const { container } = render(OpeningList, props({ layout: 'grid', columns: 4, labels: { [idOf(door)]: 'Eingang' } }));
  await waitFor(() => expect(container.querySelectorAll('li.cell').length).toBe(2));
  const ul = container.querySelector('ul')!;
  expect(ul.classList.contains('grid')).toBe(true);
  expect(ul.style.getPropertyValue('--cols')).toBe('4');
  const cells = [...container.querySelectorAll('li.cell')];
  expect(cells.map((x) => x.querySelector('.name')!.textContent)).toEqual(['Eingang', 'Fenster']);
  expect(cells[0].getAttribute('data-state')).toBe('open');
  expect(cells[0].querySelector('.status')).toBeNull();
  expect(cells[0].querySelector('.meta')).toBeNull();
  expect(cells[0].getAttribute('title')).toBeTruthy();
});

test('OpeningList list: hide room, status and icon', async () => {
  const door = dev('Haustür', [cap('o', 'door', 'binary_sensor', { on: true })], 'Flur');
  api.devices = [door];
  const { container, unmount } = render(OpeningList, props());
  await waitFor(() => expect(container.querySelectorAll('li').length).toBe(1));
  expect(container.querySelector('li .meta')!.textContent).toBe('Flur');
  expect(container.querySelector('li .status')).toBeTruthy();
  expect(container.querySelector('li svg')).toBeTruthy();
  unmount();
  const second = render(OpeningList, props({ show_area: false, show_status: false, show_icon: false }));
  await waitFor(() => expect(second.container.querySelectorAll('li').length).toBe(1));
  expect(second.container.querySelector('li .meta')).toBeNull();
  expect(second.container.querySelector('li .status')).toBeNull();
  expect(second.container.querySelector('li svg')).toBeNull();
});

test('Presence: own names and icons, no state line, no avatar', async () => {
  const p = cap('person:1', 'presence', 'binary_sensor', { on: true });
  p.name = 'Collin';
  api.devices = [dev('Helfer', [p])];
  const id = p.id;
  void id;
  const device = api.devices[0] as Device;
  const { container, unmount } = render(Presence, props({ labels: { [idOf(device)]: 'Papa' }, icons: { [idOf(device)]: 'mdi:home' } }));
  await waitFor(() => expect(container.querySelectorAll('li').length).toBe(1));
  expect(container.querySelector('li .name')!.textContent).toBe('Papa');
  expect(container.querySelector('li .avatar svg')).toBeTruthy();
  expect(container.querySelector('li .meta')).toBeTruthy();
  unmount();
  const second = render(Presence, props({ show_detail: false, show_icon: false }));
  await waitFor(() => expect(second.container.querySelectorAll('li').length).toBe(1));
  expect(second.container.querySelector('li .meta')).toBeNull();
  expect(second.container.querySelector('li .avatar')).toBeNull();
});

test('TemperatureList: hide room headings, humidity and trend; own name', async () => {
  const hum = cap('h', 'humidity', 'sensor', { value: 40 });
  const temp = cap('t', 'temperature', 'sensor', { value: 21 });
  const d = dev('Sensor', [temp, hum], 'Bad');
  api.devices = [d];
  const { container, unmount } = render(TemperatureList, props());
  await waitFor(() => expect(container.querySelectorAll('li').length).toBe(1));
  expect(container.querySelector('h4')).toBeNull();
  expect(container.querySelector('li .name')!.textContent).toBe('Bad'); // the room names the row
  expect(container.querySelector('li .hum')).toBeTruthy();
  unmount();
  const second = render(TemperatureList, props({ show_area: false, show_humidity: false, show_trend: false, labels: { [idOf(d)]: 'Bad oben' } }));
  await waitFor(() => expect(second.container.querySelectorAll('li').length).toBe(1));
  expect(second.container.querySelector('li .hum')).toBeNull();
  expect(second.container.querySelector('li .name')!.textContent).toBe('Bad oben');
});

// ------------------------------------------------------------- "+N weitere"

function listNode(count: number, fits: number) {
  const node = document.createElement('div');
  const ul = document.createElement('ul');
  node.append(ul);
  for (let i = 0; i < count; i++) ul.append(document.createElement('li'));
  // A fake layout: every visible row is 10 px, the "more" line 10 px too, the box holds `fits` rows.
  const visible = () => [...node.querySelectorAll('li')].filter((li) => li.style.display !== 'none').length;
  Object.defineProperty(node, 'scrollHeight', { get: () => (visible() + (node.querySelector('.more-rows') ? 1 : 0)) * 10, configurable: true });
  Object.defineProperty(node, 'clientHeight', { get: () => fits * 10, configurable: true });
  return node;
}

test('fitRows hides the rows that do not fit and says how many are missing', async () => {
  const node = listNode(10, 6);
  document.body.append(node);
  const action = fitRows(node, (k) => `+${k} weitere`);
  await waitFor(() => expect(node.querySelector('.more-rows')).toBeTruthy());
  const hidden = [...node.querySelectorAll('li')].filter((li) => li.style.display === 'none').length;
  // 5 rows + the "more" line fill 6; 5 are hidden.
  expect(hidden).toBe(5);
  expect(node.querySelector('.more-rows')!.textContent).toBe('+5 weitere');
  action.update((k) => `+${k} more`);
  await waitFor(() => expect(node.querySelector('.more-rows')!.textContent).toBe('+5 more'));
  action.destroy();
  expect(node.querySelector('.more-rows')).toBeNull();
  node.remove();
});

test('fitRows with a row selector only hides those rows', async () => {
  const node = document.createElement('div');
  const hours = document.createElement('ul');
  hours.className = 'hours';
  const days = document.createElement('ul');
  days.className = 'days';
  for (let i = 0; i < 3; i++) hours.append(document.createElement('li'));
  for (let i = 0; i < 6; i++) days.append(document.createElement('li'));
  node.append(hours, days);
  const shown = () => [...node.querySelectorAll('li')].filter((li) => li.style.display !== 'none').length;
  Object.defineProperty(node, 'scrollHeight', { get: () => (shown() + (node.querySelector('.more-rows') ? 1 : 0)) * 10, configurable: true });
  Object.defineProperty(node, 'clientHeight', { get: () => 70, configurable: true });
  document.body.append(node);
  const action = fitRows(node, { text: (k) => `+${k}`, rows: '.days li' });
  await waitFor(() => expect(node.querySelector('.more-rows')).toBeTruthy());
  expect([...hours.querySelectorAll('li')].every((li) => li.style.display !== 'none')).toBe(true);
  expect([...days.querySelectorAll('li')].filter((li) => li.style.display === 'none').length).toBe(3);
  expect(node.querySelector('.more-rows')!.textContent).toBe('+3');
  action.destroy();
  node.remove();
});

test('fitRows leaves a list that fits alone', async () => {
  const node = listNode(4, 6);
  document.body.append(node);
  const action = fitRows(node, (k) => `+${k}`);
  await new Promise((r) => requestAnimationFrame(() => r(null)));
  expect(node.querySelector('.more-rows')).toBeNull();
  expect([...node.querySelectorAll('li')].every((li) => li.style.display !== 'none')).toBe(true);
  action.destroy();
  node.remove();
});

test('i18n of the new texts exists in both languages', () => {
  for (const l of ['de', 'en'] as const) {
    locale.set(l);
    expect(t('widgets.more_rows', { n: 3 })).toContain('3');
    expect(t('editor.config_group.display')).not.toBe('editor.config_group.display');
  }
});

test('TileBody: show_state false hides the state line, but problems stay visible', () => {
  const base = { host, capId: 'c', name: 'Lampe', icon: 'M0 0', text: 'An', active: true };
  const first = render(TileBody, base);
  expect(first.container.querySelector('[data-testid=tile-state]')!.textContent).toContain('An');
  first.unmount();
  const second = render(TileBody, { ...base, showState: false });
  expect(second.container.querySelector('[data-testid=tile-state]')).toBeNull();
  second.unmount();
  const third = render(TileBody, { ...base, showState: false, unavailable: true });
  expect(third.container.querySelector('[data-testid=tile-state]')).toBeTruthy();
});
