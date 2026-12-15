// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { render, screen } from '@testing-library/svelte';
import type { LayoutTab, Widget } from '$lib/dashboards';
import type { Capability, Device } from '$lib/devices';
import { locale } from '$lib/i18n';
import Grid from './Grid.svelte';

function cap(id: string, device: string, over: Partial<Capability> = {}): Capability {
  return {
    id,
    device_id: device,
    key: 'main',
    name: '',
    type: 'switch',
    display_type: 'switch',
    security_relevant: false,
    require_pin: false,
    confirms_state: true,
    attributes: {},
    level: 'control',
    state: { availability: 'available', reported: { on: false }, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false },
    commands: ['turn_on', 'turn_off', 'toggle'],
    ...over
  };
}

const wohnzimmer = { id: 'a1', name: 'Wohnzimmer', floor_id: null, position: 0 };
function dev(c: Capability, name: string, area: Device['area'] = wohnzimmer): Device {
  return { id: c.device_id, name, area, manufacturer: '', model: '', category: '', is_group: false, capabilities: [c] };
}
function tab(widgets: Widget[], section: Partial<LayoutTab['sections'][number]> = {}): LayoutTab {
  return { id: 'main', subheader: [], sections: [{ id: 's1', title: 'Wohnzimmer', area_id: 'a1', collapsible: false, widgets, ...section }] };
}
const w = (id: string, capability_id: string, x = 0, y = 0, ww = 2): Widget => ({ id, type: 'tile', x, y, w: ww, h: 1, capability_id });

beforeEach(() => {
  locale.set('de');
  localStorage.clear();
  vi.stubGlobal('fetch', vi.fn(async () => new Response('{}', { status: 200, headers: { 'Content-Type': 'application/json' } })));
});
afterEach(() => vi.unstubAllGlobals());

test('under the heading of its room the tile leaves the room out of its name, the full name stays for title and assistive technology', () => {
  const c = cap('c1', 'd1');
  const { container } = render(Grid, { tab: tab([w('w1', 'c1')]), formFactor: 'desktop', devices: [dev(c, 'Klimasensor Wohnzimmer')], dashboardId: 'x' });
  const name = container.querySelector('.name') as HTMLElement;
  expect(name.textContent).toBe('Klimasensor');
  expect(name.title).toBe('Klimasensor Wohnzimmer');
  expect(name.getAttribute('aria-hidden')).toBe('true');
  expect(container.querySelector('.head .sr')?.textContent).toBe('Klimasensor Wohnzimmer');
  expect(screen.getByRole('button', { name: /^Klimasensor Wohnzimmer/ })).toBeTruthy();
  expect(screen.getByRole('button', { name: /Details.*Klimasensor Wohnzimmer/ })).toBeTruthy();
});

test('a hand-made section with another heading keeps the whole name', () => {
  const c = cap('c1', 'd1');
  const { container } = render(Grid, {
    tab: tab([w('w1', 'c1')], { title: 'Meine Lieblinge' }),
    formFactor: 'desktop',
    devices: [dev(c, 'Klimasensor Wohnzimmer')],
    dashboardId: 'x'
  });
  expect((container.querySelector('.name') as HTMLElement).textContent).toBe('Klimasensor Wohnzimmer');
});

test('a section without an area keeps the whole name', () => {
  const c = cap('c1', 'd1');
  const { container } = render(Grid, {
    tab: tab([w('w1', 'c1')], { area_id: '' }),
    formFactor: 'desktop',
    devices: [dev(c, 'Klimasensor Wohnzimmer')],
    dashboardId: 'x'
  });
  expect((container.querySelector('.name') as HTMLElement).textContent).toBe('Klimasensor Wohnzimmer');
});

test('a device of another room in the section keeps its name; a name set by hand is not touched', () => {
  const a = cap('c1', 'd1');
  const b = cap('c2', 'd2');
  const { container } = render(Grid, {
    tab: tab([w('w1', 'c1'), { ...w('w2', 'c2', 2), config: { name: 'Lampe Wohnzimmer' } }]),
    formFactor: 'desktop',
    devices: [dev(a, 'Lampe Bad', { id: 'a2', name: 'Bad', floor_id: null, position: 0 }), dev(b, 'Stehlampe')],
    dashboardId: 'x'
  });
  const names = [...container.querySelectorAll('.name')].map((n) => n.textContent);
  expect(names).toEqual(['Lampe Bad', 'Lampe Wohnzimmer']);
});

test('single-cell tiles are shown two cells wide when the grid is narrow, the saved layout is untouched', () => {
  const widths = vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(366);
  try {
    const caps = ['c1', 'c2', 'c3'].map((id, i) => cap(id, `d${i}`));
    const layout = tab([w('w1', 'c1', 0, 0, 1), w('w2', 'c2', 1, 0, 1), w('w3', 'c3', 2, 0, 1)]);
    const before = JSON.stringify(layout);
    const { container } = render(Grid, { tab: layout, formFactor: 'phone', devices: caps.map((c, i) => dev(c, `Gerät ${i}`)), dashboardId: 'x' });
    const area = (id: string) => (container.querySelector(`[data-widget="${id}"]`) as HTMLElement).style.gridArea.replace(/\s+/g, ' ');
    expect(area('w1')).toBe('1 / 1 / span 1 / span 2');
    expect(area('w2')).toBe('1 / 3 / span 1 / span 2');
    expect(area('w3')).toBe('2 / 1 / span 1 / span 2');
    expect(JSON.stringify(layout)).toBe(before);
  } finally {
    widths.mockRestore();
  }
});
