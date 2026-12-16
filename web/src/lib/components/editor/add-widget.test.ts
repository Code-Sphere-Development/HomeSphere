// @vitest-environment happy-dom
import { tick } from 'svelte';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import type { Area, Capability, Device } from '$lib/devices';
import { locale } from '$lib/i18n';
import '$lib/widgets/builtin';
import { getWidget, registry } from '$lib/widgets/registry';
import TileFrame from '../dashboard/TileFrame.svelte';
import AddWidget from './AddWidget.svelte';
import { deviceGroups, kindsFor, overviewItems, pairOf, reachable, sizeSteps, type Draft } from './adder';
import { paletteEntries } from './palette';

function cap(id: string, display_type: string, over: Partial<Capability> = {}): Capability {
  return {
    id,
    device_id: `d-${id}`,
    key: id,
    name: '',
    type: display_type,
    display_type,
    security_relevant: false,
    require_pin: false,
    confirms_state: true,
    attributes: {},
    level: 'control',
    state: { availability: 'available', reported: { on: true }, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false },
    commands: ['turn_on', 'turn_off', 'toggle'],
    ...over
  };
}

function device(id: string, name: string, caps: Capability[], over: Partial<Device> = {}): Device {
  return {
    id,
    name,
    area: null,
    manufacturer: '',
    model: '',
    category: '',
    is_group: false,
    capabilities: caps.map((c) => ({ ...c, device_id: id })),
    ...over
  };
}

const wohnzimmer: Area = { id: 'a-wz', name: 'Wohnzimmer', position: 0, floor_id: 'f0' };
const bad: Area = { id: 'a-bad', name: 'Bad', position: 0, floor_id: 'f1' };
const floors = [
  { id: 'f1', name: 'Obergeschoss', level: 1, icon: '' },
  { id: 'f0', name: 'Erdgeschoss', level: 0, icon: '' }
];

const lamp = device('d-lamp', 'Stehlampe Wohnzimmer', [cap('c-lamp', 'light', { type: 'light' })], { area: wohnzimmer });
const climate = device(
  'd-klima',
  'Klimasensor',
  [
    cap('c-temp', 'temperature', { type: 'sensor', commands: [], level: 'view', state: { availability: 'available', reported: { value: 21.5, unit: '°C' }, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false } }),
    cap('c-hum', 'humidity', { type: 'sensor', commands: [], level: 'view', state: { availability: 'available', reported: { value: 48, unit: '%' }, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false } }),
    cap('c-bat', 'battery', { type: 'sensor', commands: [], level: 'view' })
  ],
  { area: bad }
);
const loose = device('d-loose', 'Zimmerbrunnen', [cap('c-brunnen', 'switch', { type: 'switch' })]);
const sections = [
  { id: 's1', title: 'Wohnzimmer', area_id: 'a-wz' },
  { id: 's2', title: 'Mehr', area_id: '' }
];

const devices = [lamp, climate, loose];
const areas = [wohnzimmer, bad];

type Props = Partial<Parameters<typeof render<typeof AddWidget>>[1]>;
function open(over: Record<string, unknown> = {}) {
  const onadd = vi.fn((_d: Draft, _l: string, s: string, _k: boolean): string => s);
  const oncancel = vi.fn();
  const r = render(AddWidget, { devices, areas, floors, sections, sectionId: 's2', formFactor: 'desktop', cols: 12, onadd, oncancel, ...over } as never);
  return { ...r, onadd, oncancel, dialog: screen.getByRole('dialog') };
}

const fetchSpy = vi.fn(async () => new Response('{}', { status: 200, headers: { 'Content-Type': 'application/json' } }));
beforeEach(() => {
  locale.set('de');
  fetchSpy.mockClear();
  vi.stubGlobal('fetch', fetchSpy);
});
afterEach(() => vi.unstubAllGlobals());

/** An entry of the list (the section choice in the footer has options, too). */
const option = (d: HTMLElement, name: RegExp | string) => within(within(d).getByRole('listbox')).getByRole('option', { name });
const looks = (d: HTMLElement) =>
  within(d)
    .getAllByRole('radio')
    .filter((r) => r.getAttribute('name')?.endsWith('-kind'))
    .map((r) => r.closest('label')!.textContent!.replace(/Vorschlag/, '').trim());

// --- tabs and search ----------------------------------------------------------------------

test('tabs are a tablist with arrow keys; the dialog has a title and the search keeps its focus while typing', async () => {
  const { dialog } = open();
  expect(within(dialog).getByRole('heading', { name: 'Widget hinzufügen' })).toBeTruthy();
  const tabs = within(dialog).getAllByRole('tab');
  expect(tabs.map((t) => t.textContent)).toEqual(['Geräte', 'Übersichten']);
  expect(tabs[0].getAttribute('aria-selected')).toBe('true');
  await fireEvent.keyDown(tabs[0], { key: 'ArrowRight' });
  await waitFor(() => expect(within(dialog).getByRole('tab', { name: 'Übersichten' }).getAttribute('aria-selected')).toBe('true'));
  expect(within(dialog).getByRole('tabpanel')).toBeTruthy();

  const search = within(dialog).getByRole('searchbox') as HTMLInputElement;
  search.focus();
  await fireEvent.input(search, { target: { value: 'wet' } });
  expect(within(dialog).getByRole('option', { name: /^Wetter/ })).toBeTruthy();
  expect(document.activeElement).toBe(search);
});

test('search finds a device by its name, its room or one of its capabilities', async () => {
  const { dialog } = open();
  const search = within(dialog).getByRole('searchbox');
  const names = () => within(within(dialog).getByRole('listbox')).getAllByRole('option').map((o) => o.querySelector('.n')!.textContent);
  await fireEvent.input(search, { target: { value: 'obergeschoss' } }); // the room's floor
  expect(names()).toEqual(['Ganzer Raum', 'Klimasensor']);
  await fireEvent.input(search, { target: { value: 'luftfeuchte' } }); // a capability
  expect(names()).toEqual(['Klimasensor']);
  await fireEvent.input(search, { target: { value: 'wohnzimmer stehlampe' } }); // room and name
  expect(names()).toEqual(['Stehlampe']);
  await fireEvent.input(search, { target: { value: 'gibt-es-nicht' } });
  expect(within(dialog).getByText('Nichts gefunden.')).toBeTruthy();
});

// --- one entry per device, by room -----------------------------------------------------------

test('devices: one entry per device, listed by room (floor, name), without room last; the room part of the name is dropped', () => {
  const { dialog } = open();
  const groups = within(dialog).getAllByRole('group');
  expect(groups.map((g) => g.getAttribute('aria-label'))).toEqual(['Wohnzimmer, Erdgeschoss', 'Bad, Obergeschoss', 'Ohne Raum']);
  // The three capabilities of the climate sensor are one entry.
  expect(within(dialog).getAllByRole('option', { name: /^Klimasensor/ })).toHaveLength(1);
  const lampOption = option(dialog, /^Stehlampe/);
  expect(lampOption.textContent).toContain('Stehlampe');
  expect(lampOption.textContent).not.toContain('Wohnzimmer');
  expect(lampOption.getAttribute('title')).toBe('Stehlampe Wohnzimmer');
  expect(option(dialog, /^Klimasensor/).textContent).toContain('Temperatur, Luftfeuchte, Batterie');
  // Rooms are listed too (their own widget), groups with their devices.
  expect(within(dialog).getByRole('option', { name: 'Ganzer Raum: Wohnzimmer' })).toBeTruthy();
});

test('groups appear in their room with the group widget; the group has no further looks', async () => {
  const group = device('d-grp', 'Alle Lichter', [cap('c-grp', 'light', { type: 'light', members: ['c-lamp'] })], { is_group: true, area: wohnzimmer });
  const { dialog } = open({ devices: [lamp, group] });
  await fireEvent.click(option(dialog, /^Alle Lichter/));
  expect(looks(dialog)).toEqual(['Gruppe']);
});

// --- looks follow the binding rules ---------------------------------------------------------

test('looks: only the widget types whose binding fits; the suggestion is first and marked', async () => {
  const { dialog } = open();
  await fireEvent.click(option(dialog, /^Stehlampe/));
  const l = looks(dialog);
  expect(l[0]).toBe('Licht');
  expect(l).toContain('Kachel');
  for (const wrong of ['Timer', 'Nachrichten', 'Zahl (Regler)']) expect(l).not.toContain(wrong);
  expect(within(dialog).getByRole('radio', { name: /^Licht/ })).toHaveProperty('checked', true);
  expect(within(dialog).getByText('Vorschlag')).toBeTruthy();
});

test('looks: a generic sensor also offers timer and news, a number its slider; the climate sensor offers device values', async () => {
  const sensor = device('d-s', 'Zähler', [cap('c-s', 'sensor', { type: 'sensor', level: 'view', commands: [] })]);
  const number = device('d-n', 'Schwelle', [cap('c-n', 'number', { type: 'number' })]);
  const { dialog } = open({ devices: [sensor, number, climate] });
  await fireEvent.click(option(dialog, /^Zähler/));
  expect(looks(dialog)).toEqual(expect.arrayContaining(['Messwert', 'Timer', 'Nachrichten']));
  expect(looks(dialog)[0]).toBe('Messwert');
  await fireEvent.click(option(dialog, /^Schwelle/));
  expect(looks(dialog)).toEqual(expect.arrayContaining(['Zahl (Regler)', 'Kachel']));
  expect(looks(dialog)).not.toContain('Timer');
  await fireEvent.click(option(dialog, /^Klimasensor/));
  expect(looks(dialog)).toEqual(expect.arrayContaining(['Messwert', 'Gerätewerte']));
  expect(looks(dialog)).not.toContain('Timer');
});

test('looks come from the specifications: a type bound to a display type is offered exactly for it', () => {
  const kinds = (d: Device) => kindsFor(deviceGroups([d], [], []).flatMap((g) => g.items).find((i) => i.kind === 'device')!).map((k) => k.type);
  expect(kinds(lamp)).toContain('light');
  expect(kinds(lamp)).not.toContain('value');
  expect(kinds(climate)).toContain('value');
  expect(kinds(climate)).toContain('device_values');
});

// --- the preview -------------------------------------------------------------------------------

test('preview: the real widget with the current state; it sends nothing on a click', async () => {
  const { dialog } = open();
  expect(within(dialog).getByText('Wähle links ein Gerät oder eine Übersicht, um die Vorschau zu sehen.')).toBeTruthy();
  await fireEvent.click(option(dialog, /^Stehlampe/));
  const preview = within(dialog).getByRole('img', { name: /^Vorschau: Stehlampe Wohnzimmer als Licht/ });
  expect(preview.querySelector('[data-type="light"]')).not.toBeNull();
  expect(preview.querySelector('[inert]')).not.toBeNull();
  // Whatever is clicked in there: no request at all.
  for (const el of preview.querySelectorAll<HTMLElement>('button, [role="button"], [data-widget] *')) {
    await fireEvent.click(el);
    await fireEvent.pointerDown(el);
    await fireEvent.keyDown(el, { key: 'Enter' });
  }
  await fireEvent.click(preview);
  await tick();
  expect(fetchSpy).not.toHaveBeenCalled();
});

test('preview host: commands are refused, no details open (TileFrame preview)', async () => {
  const onDetails = vi.fn();
  const entry = getWidget('tile')!;
  const bound = [{ cap: lamp.capabilities[0], device: lamp }];
  const { container } = render(TileFrame, {
    widget: { id: 'p', type: 'tile', x: 0, y: 0, w: 2, h: 1, capability_id: 'c-lamp' },
    entry,
    bound,
    formFactor: 'desktop',
    onDetails,
    preview: true
  });
  for (const b of container.querySelectorAll<HTMLElement>('button')) await fireEvent.click(b);
  await tick();
  expect(fetchSpy).not.toHaveBeenCalled();
  expect(onDetails).not.toHaveBeenCalled();
});

test('preview: a widget from a plugin or package is not started; the dialog says so', async () => {
  const Stub = (await import('$lib/widgets/builtin/Spacer.svelte')).default;
  registry.registerForeign(
    { type: 'p-demo-chart', title: { de: 'Demo-Diagramm', en: 'Demo chart' }, icon: 'mdi:chart-line', binding: 'none', sizes: { min: { w: 1, h: 1 }, max: { w: 6, h: 4 }, default: { phone: { w: 4, h: 2 }, tablet: { w: 4, h: 2 }, desktop: { w: 4, h: 2 } } } },
    'p-demo-chart',
    Stub as never
  );
  const { dialog } = open();
  await fireEvent.click(within(dialog).getByRole('tab', { name: 'Übersichten' }));
  expect(within(dialog).getByRole('group', { name: 'Plugin-Widgets' })).toBeTruthy();
  await fireEvent.click(option(dialog, /^Demo-Diagramm/));
  expect(within(dialog).getByText(/Vorschau gibt es nach dem Hinzufügen/)).toBeTruthy();
  expect(within(dialog).queryByRole('img', { name: /^Vorschau/ })).toBeNull();
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Hinzufügen' }));
});

// --- shape and size ------------------------------------------------------------------------------

test('size and shape change the preview and the added entry', async () => {
  const { dialog, onadd } = open();
  await fireEvent.click(option(dialog, /^Stehlampe/));
  await fireEvent.click(within(dialog).getByRole('radio', { name: /^Kachel/ }));
  const frame = () => within(dialog).getByRole('img', { name: /^Vorschau/ }).querySelector<HTMLElement>('[data-widget]')!;
  expect(frame().style.gridArea).toBe('1 / 1 / span 1 / span 2');
  expect(frame().classList.contains('pill')).toBe(false);
  await fireEvent.click(within(dialog).getByRole('radio', { name: 'Pille' }));
  expect(frame().classList.contains('pill')).toBe(true);
  await fireEvent.click(within(dialog).getByRole('radio', { name: 'Groß' }));
  expect(frame().style.gridArea).toBe('1 / 1 / span 2 / span 4');
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Hinzufügen' }));
  expect(onadd).toHaveBeenCalledTimes(1);
  const [draft, label, sectionId, keepOpen] = onadd.mock.calls[0];
  expect(draft).toEqual({ type: 'tile', ref: { capability_id: 'c-lamp' }, config: { style: 'pill' }, w: 4, h: 2 });
  expect(label).toBe('Stehlampe Wohnzimmer');
  expect(sectionId).toBe('s1'); // the room section of the device's room
  expect(keepOpen).toBe(false);
});

test('shape is offered only where the widget has the style option; sizes come from the specification', async () => {
  const { dialog } = open();
  await fireEvent.click(option(dialog, /^Klimasensor/));
  expect(within(dialog).queryByRole('radio', { name: 'Pille' })).toBeNull(); // value has no style
  const spec = getWidget('light')!.spec;
  const steps = sizeSteps(spec, 'desktop', 12);
  expect(steps.M).toEqual({ w: 2, h: 1 });
  expect(steps.L).toEqual({ w: 4, h: 2 });
  expect(steps.S).toBeUndefined(); // a tile with a face is never narrower than two cells: small = medium
  const list = sizeSteps(getWidget('battery_list')!.spec, 'desktop', 12);
  expect(list.S!.w).toBeLessThan(list.M!.w);
  expect(list.L!.h).toBeGreaterThan(list.M!.h);
  const phone = sizeSteps(getWidget('battery_list')!.spec, 'phone', 4);
  expect(phone.L!.w).toBeLessThanOrEqual(4);
});

// --- add and continue ---------------------------------------------------------------------------

test('"Hinzufügen und weiter" adds, confirms in a live region and keeps the dialog, the search and the section', async () => {
  const { dialog, onadd, oncancel } = open();
  const search = within(dialog).getByRole('searchbox') as HTMLInputElement;
  await fireEvent.input(search, { target: { value: 'stehlampe' } });
  await fireEvent.click(option(dialog, /^Stehlampe/));
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Hinzufügen und weiter' }));
  expect(onadd).toHaveBeenCalledTimes(1);
  expect(onadd.mock.calls[0][3]).toBe(true);
  await waitFor(() => expect(within(dialog).getAllByRole('status').some((s) => s.textContent === 'Stehlampe Wohnzimmer hinzugefügt')).toBe(true));
  expect(screen.getByRole('dialog')).toBeTruthy();
  expect(oncancel).not.toHaveBeenCalled();
  expect(search.value).toBe('stehlampe');
  expect(option(dialog, /^Stehlampe/).getAttribute('aria-selected')).toBe('true');
  // A second one goes to the same section.
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Hinzufügen und weiter' }));
  expect(onadd.mock.calls[1][2]).toBe('s1');
});

test('a new section (none yet) is created once: the next "weiter" goes into it', async () => {
  const onadd = vi.fn((_d: Draft, _l: string, s: string, _k: boolean) => (s === '' ? 'new-1' : s));
  const { dialog } = open({ sections: [], sectionId: '', onadd });
  await fireEvent.click(option(dialog, /^Stehlampe/));
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Hinzufügen und weiter' }));
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Hinzufügen und weiter' }));
  expect(onadd.mock.calls.map((c) => c[2])).toEqual(['', 'new-1']);
});

// --- which values -----------------------------------------------------------------------------

test('several capabilities: a widget for one value takes a radio, a device widget several checkboxes', async () => {
  const { dialog, onadd } = open();
  await fireEvent.click(option(dialog, /^Klimasensor/));
  const values = within(dialog).getByRole('radiogroup', { name: 'Welche Werte' });
  expect(within(values).getAllByRole('radio').map((r) => r.closest('label')!.textContent!.trim())).toEqual(['Temperatur', 'Luftfeuchte']);
  expect((within(values).getByRole('radio', { name: 'Temperatur' }) as HTMLInputElement).checked).toBe(true); // the main one
  await fireEvent.click(within(values).getByRole('radio', { name: 'Luftfeuchte' }));
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Hinzufügen' }));
  expect(onadd.mock.calls[0][0]).toMatchObject({ type: 'value', ref: { capability_id: 'c-hum' } });
  expect(onadd.mock.calls[0][1]).toBe('Klimasensor');
});

test('device values: checkboxes per value; fewer than all are written as the widget setting', async () => {
  const { dialog, onadd } = open();
  await fireEvent.click(option(dialog, /^Klimasensor/));
  await fireEvent.click(within(dialog).getByRole('radio', { name: /^Gerätewerte/ }));
  const boxes = within(dialog).getAllByRole('checkbox');
  expect(boxes.map((b) => b.closest('label')!.textContent!.trim())).toEqual(['Temperatur', 'Luftfeuchte']);
  expect(boxes.every((b) => (b as HTMLInputElement).checked)).toBe(true);
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Hinzufügen' }));
  expect(onadd.mock.calls[0][0]).toEqual({ type: 'device_values', ref: { device_id: 'd-klima' }, w: 3, h: 1 });
  await fireEvent.click(boxes[1]);
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Hinzufügen und weiter' }));
  expect(onadd.mock.calls[1][0]).toMatchObject({ config: { display_types: ['temperature'] } });
  // The last value cannot be taken away.
  await fireEvent.click(boxes[0]);
  expect((boxes[0] as HTMLInputElement).checked).toBe(true);
});

test('the keys move through the list while the search keeps the focus', async () => {
  const { dialog } = open();
  const search = within(dialog).getByRole('searchbox');
  search.focus();
  await fireEvent.keyDown(search, { key: 'ArrowDown' });
  const first = within(dialog).getAllByRole('option').find((o) => o.getAttribute('aria-selected') === 'true');
  expect(first).toBeTruthy();
  expect(document.activeElement).toBe(search);
  await fireEvent.keyDown(search, { key: 'ArrowDown' });
  const second = within(dialog).getAllByRole('option').find((o) => o.getAttribute('aria-selected') === 'true');
  expect(second).not.toBe(first);
});

// --- nothing lost -----------------------------------------------------------------------------

test('everything the old palette offered can still be added (devices, groups, rooms, overviews, plugin widgets)', () => {
  const group = device('d-grp', 'Alle Lichter', [cap('c-grp', 'light', { type: 'light' })], { is_group: true, area: wohnzimmer });
  const motion = device('d-m', 'Melder', [cap('c-m', 'motion', { type: 'binary_sensor', level: 'view', commands: [] })]);
  const timer = device('d-t', 'Eieruhr', [cap('c-t', 'sensor', { type: 'sensor', level: 'view', commands: [], attributes: { finishes_at: 'x' } })]);
  const hidden = device('d-h', 'Versteckt', [cap('c-h', 'light', { type: 'light', level: 'none' })]);
  const all = [lamp, climate, loose, group, motion, timer, hidden];
  const old = paletteEntries(all, areas);
  const now = reachable(all, areas);
  const missing: string[] = [];
  for (const e of old) {
    // An old entry for a device without visible capability does not exist; groups and areas bind by device/area.
    for (const type of e.types) if (!now.has(pairOf(e.ref, type))) missing.push(`${e.key}:${type}`);
  }
  expect(missing).toEqual([]);
  expect(old.length).toBeGreaterThan(10);
  // ... and the overviews are the old "bound to nothing" entries, one to one.
  expect(overviewItems().map((o) => o.type).sort()).toEqual(old.filter((e) => e.kind === 'widget').map((e) => e.suggested).sort());
  // The new dialog adds what the old one could not: device widgets and room cards.
  expect(now.has(pairOf({ device_id: 'd-klima' }, 'device_values'))).toBe(true);
  expect(now.has(pairOf({ area_id: 'a-wz' }, 'room'))).toBe(true);
});

test('Plugin widgets bound to a display type are offered for devices with it; sandboxed or custom elements as well', async () => {
  const Stub = (await import('$lib/widgets/builtin/Spacer.svelte')).default;
  registry.registerForeign(
    {
      type: 'p-demo-temp',
      title: { de: 'Demo-Temperatur', en: 'Demo temperature' },
      icon: 'mdi:thermometer',
      binding: 'capability',
      displayTypes: ['temperature'],
      sizes: { min: { w: 1, h: 1 }, max: { w: 2, h: 2 }, default: { phone: { w: 2, h: 1 }, tablet: { w: 2, h: 1 }, desktop: { w: 2, h: 1 } } }
    },
    'p-demo-temp',
    Stub as never,
    { origin: 'plugin:demo', script: 'x.js', widgetType: 'p-demo-temp' }
  );
  const { dialog } = open();
  await fireEvent.click(option(dialog, /^Klimasensor/));
  expect(looks(dialog)).toContain('Demo-Temperatur');
  await fireEvent.click(within(dialog).getByRole('radio', { name: /^Demo-Temperatur/ }));
  expect(within(dialog).getByText(/Vorschau gibt es nach dem Hinzufügen/)).toBeTruthy();
});

test('the preview of a desk reaches the other values of its device: the height in cm, not only the cover', async () => {
  const st = (reported: Record<string, unknown>) => ({ availability: 'available', reported, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false });
  const desk = device(
    'd-desk',
    'Schreibtisch',
    [
      cap('c-cover', 'desk', { type: 'cover', name: 'Schreibtisch', commands: ['open', 'close', 'stop', 'set_position'], state: st({ operation: 'idle', position: 100 }) }),
      cap('c-height', 'sensor', { type: 'sensor', name: 'Tisch Position', commands: [], level: 'view', attributes: { unit: 'cm' }, state: st({ value: 72 }) }),
      cap('c-target', 'number', { type: 'number', name: 'Tisch Zielposition', commands: ['set_value'], attributes: { unit: 'cm', min: 72, max: 122, step: 0.5 }, state: st({ value: 72 }) })
    ],
    { area: wohnzimmer, category: 'desk' }
  );
  const { dialog } = open({ devices: [desk] });
  await fireEvent.click(option(dialog, /^Schreibtisch/));
  expect(looks(dialog)[0]).toBe('Schreibtisch');
  const preview = dialog.querySelector('[role="img"]') as HTMLElement;
  await waitFor(() => expect(preview.textContent).toContain('72'));
  expect(preview.textContent).toContain('cm');
});
