// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, render } from '@testing-library/svelte';
import type { Capability, CapabilityState, Device } from '$lib/devices';
import { locale, t } from '$lib/i18n';
import specs from './builtin-specs.json';
import Climate from './builtin/Climate.svelte';
import InfoAverage from './builtin/InfoAverage.svelte';
import InfoCount from './builtin/InfoCount.svelte';
import InfoValue from './builtin/InfoValue.svelte';
import type { BoundCapability, WidgetHost, WidgetProps } from './contract';
import { labelPosition } from './display';

vi.mock('$lib/ws', () => ({
  states: { subscribe: (run: (m: Map<string, unknown>) => void) => (run(new Map()), () => {}) },
  subscribe: () => {},
  unsubscribe: () => {},
  onAccessChanged: () => () => {},
  onDeviceChanged: () => () => {},
  onReconnected: () => () => {}
}));

let n = 0;
function cap(type: string, display_type: string, reported: unknown, over: Partial<Capability> = {}): Capability {
  return {
    id: `c${++n}`,
    device_id: 'd',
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

function setup(caps: Capability[], config: Record<string, unknown> = {}, over: Partial<WidgetProps> = {}) {
  const d: Device = { id: 'dev', name: 'Wohnzimmer', area: null, manufacturer: '', model: '', category: '', is_group: false, capabilities: caps };
  const byId = new Map(caps.map((c) => [c.id, c.state as CapabilityState]));
  const host = {
    t: (k: string, p?: Record<string, string | number>) => t(k, p),
    locale: 'de',
    state: (id: string) => byId.get(id),
    command: vi.fn(async () => {}),
    openDetails: vi.fn()
  } as unknown as WidgetHost;
  const bound: BoundCapability[] = caps.map((c) => ({ cap: c, device: d }));
  return { props: { config, bound, size: { w: 1, h: 1 }, formFactor: 'desktop', readOnly: false, host, ...over } as WidgetProps, host };
}

beforeEach(() => locale.set('de'));
afterEach(cleanup);

const temp = (v: number) => cap('sensor', 'temperature', { value: v, unit: '°C' });
const pairOf = (c: HTMLElement) => c.querySelector('.pair') as HTMLElement;
const order = (pair: HTMLElement) => [...pair.children].map((e) => e.classList[0]);

test('labelPosition: "below" only when asked, else above (also for a stored layout without the option)', () => {
  expect(labelPosition({})).toBe('above');
  expect(labelPosition({ label_position: 'above' })).toBe('above');
  expect(labelPosition({ label_position: 'below' })).toBe('below');
  expect(labelPosition({ label_position: 'sideways' })).toBe('above');
});

test('info chip: the label stands above the value by default (first in the source, so it is read first)', () => {
  const { props } = setup([temp(17.7), temp(17.7)], { display_type: 'temperature' });
  const { container } = render(InfoAverage, props);
  const pair = pairOf(container);
  expect(order(pair)).toEqual(['label', 'value']);
  expect(pair.classList.contains('below')).toBe(false);
  expect(pair.textContent?.replace(/\s+/g, ' ').trim()).toBe(`${t('widgets.info.average.temperature')} 17,7 °C`);
});

test('info chip: label_position below puts the label under the value', () => {
  const { props } = setup([temp(17.7)], { display_type: 'temperature', label_position: 'below' });
  const { container } = render(InfoAverage, props);
  expect(pairOf(container).classList.contains('below')).toBe(true);
});

test('info chips with a button (info_value) and counts take the option too', () => {
  const c = cap('sensor', 'sensor', { value: 5, unit: 'W' }, { name: 'Leistung' });
  const v = render(InfoValue, setup([c], { label_position: 'below' }).props);
  expect(pairOf(v.container).classList.contains('below')).toBe(true);
  expect(v.container.querySelector('button.body')).toBeTruthy();
  cleanup();
  const l = cap('light', 'light', { on: true });
  const k = render(InfoCount, setup([l], { display_type: 'light' }).props);
  expect(pairOf(k.container).classList.contains('below')).toBe(false);
  cleanup();
  const k2 = render(InfoCount, setup([l], { display_type: 'light', label_position: 'below' }).props);
  expect(pairOf(k2.container).classList.contains('below')).toBe(true);
});

test('climate: "Soll" above the target by default, below with label_position, from two rows (not in the pill, not in one row)', () => {
  const th = () => cap('climate', 'climate', { mode: 'heat', current_temperature: 19, target_temperature: 22 }, { commands: ['set_target_temperature'] });
  // one row: the big target between − and +; "Soll" is only the spoken label
  const row = render(Climate, setup([th()], {}, { size: { w: 4, h: 1 } }).props);
  const rowTarget = row.container.querySelector('.target') as HTMLElement;
  expect(rowTarget.classList.contains('stacked')).toBe(false);
  expect(rowTarget.querySelector('.label')?.classList.contains('sr')).toBe(true);
  expect(rowTarget.textContent?.replace(/\s+/g, ' ').trim()).toBe('Soll 22 °C');
  cleanup();
  for (const size of [{ w: 4, h: 2 }]) {
    const above = render(Climate, setup([th()], {}, { size }).props);
    let target = above.container.querySelector('.target') as HTMLElement;
    expect(target.classList.contains('stacked')).toBe(true);
    expect(target.classList.contains('below')).toBe(false);
    expect([...target.children].map((e) => e.classList[0])).toEqual(['label']);
    expect(target.textContent?.replace(/\s+/g, ' ').trim()).toBe('Soll 22 °C');
    cleanup();
    const below = render(Climate, setup([th()], { label_position: 'below' }, { size }).props);
    target = below.container.querySelector('.target') as HTMLElement;
    expect(target.classList.contains('below')).toBe(true);
    expect(target.textContent?.replace(/\s+/g, ' ').trim()).toBe('Soll 22 °C');
    cleanup();
  }
  const pill = render(Climate, setup([th()], { style: 'pill', label_position: 'below' }, { size: { w: 4, h: 1 } }).props);
  expect(pill.container.querySelector('.target .label')).toBeNull();
});

test('the spec offers label_position (enum above|below, group display) where a label stands, not on the calendar selection', () => {
  const by = new Map((specs as { type: string; config_schema?: { properties?: Record<string, unknown> } }[]).map((s) => [s.type, s]));
  for (const type of ['climate', 'device_values', 'info_value', 'info_count', 'info_average', 'info_tasks', 'info_health', 'info_calendar', 'info_weather', 'info_timer', 'info_power', 'info_energy']) {
    expect(by.get(type)?.config_schema?.properties?.label_position, type).toMatchObject({ type: 'string', enum: ['above', 'below'], 'x-group': 'display' });
  }
  expect(by.get('info_calendar_select')?.config_schema?.properties?.label_position).toBeUndefined();
});
