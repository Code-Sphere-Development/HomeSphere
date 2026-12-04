// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { render } from '@testing-library/svelte';
import type { LayoutTab, Widget } from '$lib/dashboards';
import type { Capability, Device } from '$lib/devices';
import { locale } from '$lib/i18n';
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

const dev = (c: Capability): Device => ({ id: c.device_id, name: `Gerät ${c.id}`, area: null, manufacturer: '', model: '', category: '', is_group: false, capabilities: [c] });
const tabOf = (widgets: Widget[]): LayoutTab => ({ id: 'main', subheader: [], sections: [{ id: 's1', title: 'Raum', area_id: 'a1', collapsible: true, widgets }] });
const area = (el: Element | null) => (el as HTMLElement | null)?.style.gridArea.replace(/\s+/g, ' ');
const presence = (v: string) => cap('presence', { type: 'sensor', display_type: 'presence', reported: { value: v }, commands: [] });
const cond = { capability_id: 'presence', op: 'eq' as const, value: 'home' };

beforeEach(() => {
  locale.set('de');
  localStorage.clear();
  vi.stubGlobal('fetch', vi.fn(async () => new Response('{}', { status: 200, headers: { 'Content-Type': 'application/json' } })));
});
afterEach(() => vi.unstubAllGlobals());

test('Grid: visible_if hides a widget while its condition fails and leaves its cells empty', async () => {
  const tab = tabOf([
    { id: 'w1', type: 'tile', x: 0, y: 0, w: 2, h: 1, capability_id: 'a', visible_if: cond },
    { id: 'w2', type: 'tile', x: 2, y: 0, w: 2, h: 1, capability_id: 'b' }
  ]);
  const { container, rerender } = render(Grid, { tab, formFactor: 'phone', devices: [dev(cap('a')), dev(cap('b')), dev(presence('away'))], dashboardId: 'dash' });
  expect(container.querySelector('[data-widget="w1"]')).toBeNull();
  // the neighbour keeps its place: the hidden widget's cells stay empty
  expect(area(container.querySelector('[data-widget="w2"]'))).toBe('1 / 3 / span 1 / span 2');
  await rerender({ tab, formFactor: 'phone', devices: [dev(cap('a')), dev(cap('b')), dev(presence('home'))], dashboardId: 'dash' });
  expect(container.querySelector('[data-widget="w1"]')).not.toBeNull();
});

test('Grid: a condition on a capability the viewer does not have hides the widget', () => {
  const { container } = render(Grid, {
    tab: tabOf([{ id: 'w1', type: 'tile', x: 0, y: 0, w: 2, h: 1, capability_id: 'a', visible_if: { ...cond, op: 'ne' } }]),
    formFactor: 'phone',
    devices: [dev(cap('a'))],
    dashboardId: 'dash'
  });
  expect(container.querySelector('[data-widget="w1"]')).toBeNull();
});

test('Grid: in edit mode conditional widgets stay in the layout', () => {
  const { container } = render(Grid, {
    tab: tabOf([{ id: 'w1', type: 'tile', x: 0, y: 0, w: 2, h: 1, capability_id: 'a', visible_if: cond }]),
    formFactor: 'phone',
    devices: [dev(cap('a')), dev(presence('away'))],
    dashboardId: 'dash',
    editing: true
  });
  expect(container.querySelector('[data-widget="w1"]')).not.toBeNull();
});
