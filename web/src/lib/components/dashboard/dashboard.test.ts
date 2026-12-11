// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import type { LayoutTab, Widget } from '$lib/dashboards';
import type { Capability, Device } from '$lib/devices';
import { locale } from '$lib/i18n';
import DetailsOverlay from './DetailsOverlay.svelte';
import Grid from './Grid.svelte';

function cap(id: string, over: Partial<Capability> & { reported?: unknown } = {}): Capability {
  const { reported = { on: false }, ...rest } = over;
  return {
    id,
    device_id: `d-${id}`,
    key: 'main',
    name: '',
    type: 'switch',
    display_type: 'switch',
    security_relevant: false,
    require_pin: false,
    confirms_state: true,
    attributes: {},
    level: 'control',
    state: { availability: 'available', reported, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false },
    commands: ['turn_on', 'turn_off', 'toggle'],
    ...rest
  };
}

function dev(c: Capability, name = `Gerät ${c.id}`): Device {
  return { id: c.device_id, name, area: null, manufacturer: '', model: '', category: '', is_group: false, capabilities: [c] };
}

function layoutOf(widgets: Widget[], over: Partial<LayoutTab['sections'][number]> = {}): LayoutTab {
  return { id: 'main', subheader: [], sections: [{ id: 's1', title: 'Wohnzimmer', area_id: 'a1', collapsible: true, widgets, ...over }] };
}

const area = (el: Element | null) => (el as HTMLElement | null)?.style.gridArea.replace(/\s+/g, ' ');

let fetchMock: ReturnType<typeof vi.fn>;

beforeEach(() => {
  locale.set('de');
  localStorage.clear();
  fetchMock = vi.fn(
    async () => new Response(JSON.stringify({ pending: true, skipped: [] }), { status: 200, headers: { 'Content-Type': 'application/json' } })
  );
  vi.stubGlobal('fetch', fetchMock);
});

afterEach(() => vi.unstubAllGlobals());

test('Grid places tiles at x/y/w/h via CSS grid-area', () => {
  const a = cap('a');
  const b = cap('b');
  const { container } = render(Grid, {
    tab: layoutOf([
      { id: 'w1', type: 'tile', x: 0, y: 0, w: 2, h: 1, capability_id: 'a' },
      { id: 'w2', type: 'tile', x: 2, y: 0, w: 2, h: 2, capability_id: 'b' }
    ]),
    formFactor: 'phone',
    devices: [dev(a), dev(b)],
    dashboardId: 'dash'
  });
  expect(area(container.querySelector('[data-widget="w1"]'))).toBe('1 / 1 / span 1 / span 2');
  expect(area(container.querySelector('[data-widget="w2"]'))).toBe('1 / 3 / span 2 / span 2');
  expect((container.querySelector('.grid') as HTMLElement).style.getPropertyValue('--cols')).toBe('4');
});

test('Grid: tiles the viewer may not see leave no hole (view mode compacts)', () => {
  const b = cap('b');
  const { container } = render(Grid, {
    tab: layoutOf([
      { id: 'w1', type: 'tile', x: 0, y: 0, w: 4, h: 1, capability_id: 'hidden' },
      { id: 'w2', type: 'tile', x: 0, y: 1, w: 2, h: 1, capability_id: 'b' }
    ]),
    formFactor: 'phone',
    devices: [dev(b)],
    dashboardId: 'dash'
  });
  expect(container.querySelector('[data-widget="w1"]')).toBeNull();
  expect(area(container.querySelector('[data-widget="w2"]'))).toBe('1 / 1 / span 1 / span 2');
});

test('Grid: an inherited desktop layout is reflowed onto the phone grid', () => {
  const caps = ['a', 'b', 'c'].map((id) => cap(id));
  const { container } = render(Grid, {
    tab: layoutOf([
      { id: 'w1', type: 'tile', x: 0, y: 0, w: 6, h: 1, capability_id: 'a' },
      { id: 'w2', type: 'tile', x: 6, y: 0, w: 6, h: 1, capability_id: 'b' },
      { id: 'w3', type: 'tile', x: 0, y: 1, w: 12, h: 1, capability_id: 'c' }
    ]),
    formFactor: 'phone',
    inheritedFrom: 'desktop',
    devices: caps.map((c) => dev(c)),
    dashboardId: 'dash'
  });
  expect(area(container.querySelector('[data-widget="w1"]'))).toBe('1 / 1 / span 1 / span 2');
  expect(area(container.querySelector('[data-widget="w2"]'))).toBe('1 / 3 / span 1 / span 2');
  expect(area(container.querySelector('[data-widget="w3"]'))).toBe('2 / 1 / span 1 / span 4');
});

test('Grid folds a section and remembers it on this device', async () => {
  const a = cap('a');
  const props = {
    tab: layoutOf([{ id: 'w1', type: 'tile', x: 0, y: 0, w: 2, h: 1, capability_id: 'a' }]),
    formFactor: 'phone' as const,
    devices: [dev(a)],
    dashboardId: 'dash'
  };
  const { container, unmount } = render(Grid, props);
  const toggle = screen.getByRole('button', { name: 'Abschnitt „Wohnzimmer“ einklappen' });
  expect(toggle.getAttribute('aria-expanded')).toBe('true');
  await fireEvent.click(toggle);
  expect(container.querySelector('[data-widget="w1"]')).toBeNull();
  expect(screen.getByRole('button', { name: 'Abschnitt „Wohnzimmer“ ausklappen' }).getAttribute('aria-expanded')).toBe('false');
  unmount();

  const again = render(Grid, props);
  expect(again.container.querySelector('[data-widget="w1"]')).toBeNull();
  await fireEvent.click(screen.getByRole('button', { name: 'Abschnitt „Wohnzimmer“ ausklappen' }));
  expect(again.container.querySelector('[data-widget="w1"]')).not.toBeNull();
});

test('Lock widget asks for confirmation before anything is sent', async () => {
  const l = cap('l', { type: 'lock', display_type: 'lock', reported: { locked: true }, commands: ['lock', 'unlock'] });
  render(Grid, {
    tab: layoutOf([{ id: 'w1', type: 'lock', x: 0, y: 0, w: 2, h: 1, capability_id: 'l' }]),
    formFactor: 'phone',
    devices: [dev(l, 'Haustür')],
    dashboardId: 'dash'
  });
  const face = screen.getByRole('button', { name: /^Haustür/ });
  expect(face.textContent).toContain('Verriegelt');
  await fireEvent.click(face);
  expect(fetchMock).not.toHaveBeenCalled();
  expect(screen.getByRole('dialog', { name: 'Bitte bestätigen' })).toBeTruthy();

  await fireEvent.click(screen.getByRole('button', { name: 'Abbrechen' }));
  expect(fetchMock).not.toHaveBeenCalled();

  await fireEvent.click(face);
  await fireEvent.click(screen.getByRole('button', { name: 'Ausführen' }));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  const [url, init] = fetchMock.mock.calls[0];
  expect(String(url)).toContain('/capabilities/l/command');
  expect(JSON.parse((init as RequestInit).body as string)).toMatchObject({ name: 'unlock', confirm: true });
});

test('"…" opens the details overlay above the dashboard', async () => {
  const a = cap('a');
  render(Grid, {
    tab: layoutOf([{ id: 'w1', type: 'tile', x: 0, y: 0, w: 2, h: 1, capability_id: 'a' }]),
    formFactor: 'phone',
    devices: [dev(a, 'Stehlampe')],
    dashboardId: 'dash'
  });
  await fireEvent.click(screen.getByRole('button', { name: 'Details zu Stehlampe' }));
  const dialog = screen.getByRole('dialog', { name: 'Stehlampe' });
  expect(dialog.querySelector('[role="switch"]')).not.toBeNull();
  await fireEvent.keyDown(dialog, { key: 'Escape' });
  expect(screen.queryByRole('dialog')).toBeNull();
});

test('DetailsOverlay: focus moves in, Tab stays inside, Escape closes', async () => {
  const a = cap('a', { attributes: {} });
  const onclose = vi.fn();
  render(DetailsOverlay, { cap: a, device: dev(a, 'Stehlampe'), onclose });
  const dialog = screen.getByRole('dialog', { name: 'Stehlampe' });
  const close = screen.getByRole('button', { name: 'Schließen' });
  const sw = screen.getByRole('switch');
  expect(document.activeElement).toBe(close);
  sw.focus();
  await fireEvent.keyDown(sw, { key: 'Tab' });
  expect(document.activeElement).toBe(close);
  await fireEvent.keyDown(close, { key: 'Tab', shiftKey: true });
  expect(document.activeElement).toBe(sw);
  await fireEvent.keyDown(dialog, { key: 'Escape' });
  expect(onclose).toHaveBeenCalledTimes(1);
});

test('reloaded devices (new objects, same capabilities) neither reopen the camera stream nor refetch the history', async () => {
  const sockets: { url: string; closed: boolean }[] = [];
  class FakeWS {
    static CONNECTING = 0;
    static OPEN = 1;
    readyState = 0;
    binaryType = '';
    onopen = null;
    onmessage = null;
    onerror = null;
    onclose = null;
    rec: { url: string; closed: boolean };
    constructor(url: string) {
      this.rec = { url, closed: false };
      sockets.push(this.rec);
    }
    send() {}
    close() {
      this.rec.closed = true;
    }
  }
  vi.stubGlobal('WebSocket', FakeWS);
  vi.stubGlobal('IntersectionObserver', undefined); // the tile counts as on screen
  fetchMock.mockImplementation(
    async () => new Response(JSON.stringify({ points: [] }), { status: 200, headers: { 'Content-Type': 'application/json' } })
  );
  const devicesNow = () => [
    dev(cap('cam', { type: 'camera', display_type: 'camera', level: 'view', commands: [], reported: {} })),
    dev(cap('temp', { type: 'sensor', display_type: 'temperature', level: 'view', commands: [], reported: { value: 21 } }))
  ];
  const props = {
    tab: layoutOf([
      { id: 'c', type: 'camera', x: 0, y: 0, w: 4, h: 2, capability_id: 'cam' },
      { id: 'g', type: 'graph', x: 0, y: 2, w: 4, h: 2, capability_id: 'temp' }
    ]),
    formFactor: 'phone' as const,
    devices: devicesNow(),
    dashboardId: 'dash'
  };
  const { rerender } = render(Grid, props);
  const historyCalls = () => fetchMock.mock.calls.filter(([url]) => String(url).includes('/history')).length;
  await waitFor(() => expect(sockets.filter((s) => s.url.endsWith('/capabilities/cam/stream')).length).toBe(1));
  await waitFor(() => expect(historyCalls()).toBe(1));

  await rerender({ ...props, devices: devicesNow() });
  await new Promise((r) => setTimeout(r, 20));
  expect(sockets.length).toBe(1);
  expect(sockets[0].closed).toBe(false);
  expect(historyCalls()).toBe(1);

  // Losing the right to the camera ends its stream (the host goes, and with it what it opened).
  await rerender({ ...props, devices: devicesNow().slice(1) });
  await waitFor(() => expect(sockets[0].closed).toBe(true));
});

test('Grid: sections stand side by side by their width on the desktop, one per row on the phone', () => {
  const caps = ['a', 'b', 'c'].map((id) => cap(id));
  const tab: LayoutTab = {
    id: 'main',
    subheader: [],
    sections: [
      { id: 's1', title: 'Links', area_id: '', collapsible: false, w: 6, widgets: [{ id: 'w1', type: 'tile', x: 0, y: 0, w: 6, h: 1, capability_id: 'a' }] },
      { id: 's2', title: 'Rechts', area_id: '', collapsible: false, w: 6, widgets: [{ id: 'w2', type: 'tile', x: 0, y: 0, w: 2, h: 1, capability_id: 'b' }] },
      { id: 's3', title: 'Unten', area_id: '', collapsible: false, widgets: [{ id: 'w3', type: 'tile', x: 0, y: 0, w: 12, h: 1, capability_id: 'c' }] }
    ]
  };
  const spans = (c: HTMLElement) =>
    [...c.querySelectorAll<HTMLElement>('section.section')].map((s) => [s.style.gridColumn.replace(/\s+/g, ' '), (s.querySelector('.grid') as HTMLElement).style.getPropertyValue('--cols')]);
  const desk = render(Grid, { tab, formFactor: 'desktop', devices: caps.map((c) => dev(c)), dashboardId: 'dash' });
  expect((desk.container.querySelector('.sections') as HTMLElement).style.getPropertyValue('--dash-cols')).toBe('12');
  expect(spans(desk.container)).toEqual([['span 6', '6'], ['span 6', '6'], ['span 12', '12']]);
  desk.unmount();
  // The same layout inherited by the phone: every section full width, widgets narrowed to its grid.
  const phone = render(Grid, { tab, formFactor: 'phone', inheritedFrom: 'desktop', devices: caps.map((c) => dev(c)), dashboardId: 'dash' });
  expect(spans(phone.container)).toEqual([['span 4', '4'], ['span 4', '4'], ['span 4', '4']]);
  expect(area(phone.container.querySelector('[data-widget="w1"]'))).toBe('1 / 1 / span 1 / span 4');
});

test('Grid in fit mode takes the measured chrome above it (title, tab bar, subheader) and the padding below off the row height', async () => {
  const a = cap('a');
  let top = 150;
  const rect = vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
    return { top: this.classList.contains('sections') ? top : 0, left: 0, right: 0, bottom: 0, width: 0, height: 0, x: 0, y: 0, toJSON: () => ({}) } as DOMRect;
  });
  const target = document.createElement('main');
  target.style.paddingBottom = '12px';
  document.body.appendChild(target);
  try {
    const { container } = render(Grid, {
      target,
      props: {
        tab: layoutOf([{ id: 'w1', type: 'tile', x: 0, y: 0, w: 2, h: 2, capability_id: 'a' }]),
        formFactor: 'phone',
        devices: [dev(a)],
        dashboardId: 'dash',
        fit: true
      }
    });
    const row = () => (container.querySelector('.sections') as HTMLElement).style.getPropertyValue('--tile-row');
    // 150 px above the grid plus 12 px below it; one row of sections, two tile rows.
    await waitFor(() => expect(row()).toBe('max(2.5rem, calc((100dvh - 162px - 1 * 3rem - 1 * var(--tile-gap)) / 2))'));
    // A taller header (say chips wrapping onto a second row) is measured again.
    top = 200;
    window.dispatchEvent(new Event('resize'));
    await waitFor(() => expect(row()).toContain('100dvh - 212px'));
  } finally {
    rect.mockRestore();
    target.remove();
  }
});

test('Grid without fit leaves the row height to the theme', () => {
  const a = cap('a');
  const { container } = render(Grid, {
    tab: layoutOf([{ id: 'w1', type: 'tile', x: 0, y: 0, w: 2, h: 1, capability_id: 'a' }]),
    formFactor: 'phone',
    devices: [dev(a)],
    dashboardId: 'dash'
  });
  expect((container.querySelector('.sections') as HTMLElement).style.getPropertyValue('--tile-row')).toBe('');
});

test('Grid: device_values shows a device with its values, leaves no card (and no hole) for a device without them', () => {
  const temp = cap('t1', { type: 'sensor', display_type: 'temperature', name: 'Temperatur', reported: { value: 21.5, unit: '°C' }, commands: [], level: 'view', device_id: 'dv' });
  const motion = cap('m1', { type: 'sensor', display_type: 'motion', reported: { on: true }, commands: [], level: 'view', device_id: 'dm' });
  const other = cap('o1');
  const devices: Device[] = [
    { id: 'dv', name: 'Sensor', area: null, manufacturer: '', model: '', category: '', is_group: false, capabilities: [temp] },
    { id: 'dm', name: 'Melder', area: null, manufacturer: '', model: '', category: '', is_group: false, capabilities: [motion] },
    dev(other)
  ];
  const { container } = render(Grid, {
    tab: layoutOf([
      { id: 'w1', type: 'device_values', x: 0, y: 0, w: 3, h: 1, device_id: 'dm' },
      { id: 'w2', type: 'device_values', x: 0, y: 1, w: 3, h: 1, device_id: 'dv' },
      { id: 'w3', type: 'tile', x: 3, y: 1, w: 2, h: 1, capability_id: 'o1' }
    ]),
    formFactor: 'desktop',
    devices,
    dashboardId: 'dash'
  });
  expect(container.querySelector('[data-widget="w1"]')).toBeNull();
  expect(container.querySelector('[data-widget="w2"] [data-testid="device-values"]')?.textContent).toContain('21,5 °C');
  // the hidden card leaves no hole: the others move up to the left
  expect(area(container.querySelector('[data-widget="w2"]'))).toBe('1 / 1 / span 1 / span 3');
  expect(area(container.querySelector('[data-widget="w3"]'))).toBe('1 / 4 / span 1 / span 2');
});

test('Grid: with fillGaps off a tile stays where it is saved, the hole above it remains', () => {
  const b = cap('b');
  const { container } = render(Grid, {
    tab: layoutOf([
      { id: 'w1', type: 'tile', x: 0, y: 0, w: 4, h: 1, capability_id: 'hidden' },
      { id: 'w2', type: 'tile', x: 0, y: 1, w: 2, h: 1, capability_id: 'b' }
    ]),
    formFactor: 'phone',
    devices: [dev(b)],
    dashboardId: 'dash',
    fillGaps: false
  });
  expect(container.querySelector('[data-widget="w1"]')).toBeNull();
  expect(area(container.querySelector('[data-widget="w2"]'))).toBe('2 / 1 / span 1 / span 2');
});

test('Grid: with fillGaps on (the default) the tile moves up', () => {
  const b = cap('b');
  const { container } = render(Grid, {
    tab: layoutOf([
      { id: 'w1', type: 'tile', x: 0, y: 0, w: 4, h: 1, capability_id: 'hidden' },
      { id: 'w2', type: 'tile', x: 0, y: 1, w: 2, h: 1, capability_id: 'b' }
    ]),
    formFactor: 'phone',
    devices: [dev(b)],
    dashboardId: 'dash',
    fillGaps: true
  });
  expect(area(container.querySelector('[data-widget="w2"]'))).toBe('1 / 1 / span 1 / span 2');
});
