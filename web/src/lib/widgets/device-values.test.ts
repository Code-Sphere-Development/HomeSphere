// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/svelte';
import type { Capability, CapabilityState, Device } from '$lib/devices';
import { locale, t } from '$lib/i18n';
import { boundCapabilities } from './host';
import DeviceValues from './builtin/DeviceValues.svelte';
import EditTile from '$lib/components/editor/EditTile.svelte';
import type { BoundCapability, WidgetHost, WidgetProps } from './contract';
import { configuredTypes, ofTypes } from './display-types';
import { getWidget } from './registry';
import './builtin';

vi.mock('$lib/ws', () => ({
  states: { subscribe: (run: (m: Map<string, unknown>) => void) => (run(new Map()), () => {}) },
  subscribe: () => {},
  unsubscribe: () => {},
  onAccessChanged: () => () => {},
  onDeviceChanged: () => () => {},
  onReconnected: () => () => {}
}));

let n = 0;
function cap(display_type: string, value: unknown, over: Partial<Capability> = {}, availability = 'available'): Capability {
  const unit = display_type === 'temperature' ? '°C' : display_type === 'humidity' ? '%' : '';
  return {
    id: `c${++n}`,
    device_id: 'dev',
    key: display_type,
    name: '',
    type: 'sensor',
    display_type,
    security_relevant: false,
    require_pin: false,
    confirms_state: true,
    attributes: {},
    level: 'view',
    state: { availability, reported: { value, unit }, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false } as CapabilityState,
    commands: [],
    ...over
  };
}

function device(caps: Capability[], name = 'AnwesenheitsSensor Badezimmer'): Device {
  return { id: 'dev', name, area: null, manufacturer: '', model: '', category: '', is_group: false, capabilities: caps };
}

function setup(d: Device, config: Record<string, unknown> = {}, bound?: BoundCapability[]) {
  const byId = new Map(d.capabilities.map((c) => [c.id, c.state]));
  const host = {
    t: (k: string, p?: Record<string, string | number>) => t(k, p),
    locale: 'de',
    state: (id: string) => byId.get(id),
    command: vi.fn(async () => {}),
    openDetails: vi.fn()
  } as unknown as WidgetHost;
  const props = {
    config,
    bound: bound ?? d.capabilities.map((c) => ({ cap: c, device: d })),
    size: { w: 3, h: 1 },
    formFactor: 'desktop',
    readOnly: false,
    host
  } as WidgetProps;
  return { props, host };
}

beforeEach(() => locale.set('de'));
afterEach(cleanup);

test('device_values is registered from the shared spec: bound to a device, for the three measured types', () => {
  const e = getWidget('device_values');
  expect(e?.spec.binding).toBe('device');
  expect(e?.spec.displayTypes).toEqual(['temperature', 'humidity', 'air_quality']);
  expect(e?.spec.sizes.min).toEqual({ w: 2, h: 1 });
  expect(e?.spec.title.de).toBeTruthy();
  expect(e?.spec.title.en).toBeTruthy();
});

test('shows the device name and one value per capability with its label, readable as text', () => {
  const temp = cap('temperature', 23.6, { name: 'Temperatur' });
  const hum = cap('humidity', 69.1, { name: 'Luftfeuchte' });
  const { props } = setup(device([temp, hum]));
  const { container } = render(DeviceValues, props);
  expect(container.querySelector('.name')?.textContent).toBe('AnwesenheitsSensor Badezimmer');
  const vals = [...container.querySelectorAll('button.val')];
  expect(vals.map((v) => v.textContent?.replace(/\s+/g, ' ').trim())).toEqual(['Temperatur 23,6 °C', 'Luftfeuchte 69,1 %']);
  expect(screen.getByRole('button', { name: /Temperatur 23,6 °C/ })).toBeTruthy();
  // symbols are decorative
  for (const v of vals) expect(v.querySelector('.vi')?.getAttribute('aria-hidden')).toBe('true');
  expect(container.querySelector('.card')?.classList.contains('many')).toBe(false);
});

test('a label-less capability is named by its display type', () => {
  const { props } = setup(device([cap('air_quality', 42)]));
  const { container } = render(DeviceValues, props);
  expect(container.querySelector('.label')?.textContent).toBe(t('display_types.air_quality'));
});

test('three values or more switch to the spread-out row', () => {
  const caps = [cap('temperature', 6.3, { name: 'Temperatur' }), cap('humidity', 80, { name: 'Luftfeuchte' }), cap('temperature', 1.8, { name: 'Gefühlt', key: 'f' })];
  const { container } = render(DeviceValues, setup(device(caps), {}).props);
  expect(container.querySelector('.card')?.classList.contains('many')).toBe(true);
  expect(container.querySelectorAll('button.val')).toHaveLength(3);
});

test('label_position: above by default (also without the option), below on request; the label stays first in the source', () => {
  const caps = () => [cap('temperature', 21, { name: 'Temperatur' })];
  for (const config of [{}, { label_position: 'above' }]) {
    const { container } = render(DeviceValues, setup(device(caps()), config).props);
    expect(container.querySelector('button.val')?.classList.contains('below')).toBe(false);
    cleanup();
  }
  const { container } = render(DeviceValues, setup(device(caps()), { label_position: 'below' }).props);
  const val = container.querySelector('button.val')!;
  expect(val.classList.contains('below')).toBe(true);
  expect([...val.children].map((e) => e.classList[0])).toEqual(['vi', 'label', 'value']);
});

test('a tap on a value opens the details of that capability, the "…" those of the device (its first value)', async () => {
  const temp = cap('temperature', 23.6, { name: 'Temperatur' });
  const hum = cap('humidity', 69.1, { name: 'Luftfeuchte' });
  const { props, host } = setup(device([temp, hum]));
  render(DeviceValues, props);
  await fireEvent.click(screen.getByRole('button', { name: /Luftfeuchte/ }));
  expect(host.openDetails).toHaveBeenLastCalledWith(hum.id);
  await fireEvent.click(screen.getByRole('button', { name: t('tile.details', { name: 'AnwesenheitsSensor Badezimmer' }) }));
  expect(host.openDetails).toHaveBeenLastCalledWith(temp.id);
});

test('only the wanted display types are shown; display_types in the config replaces the default', () => {
  const temp = cap('temperature', 20, { name: 'Temperatur' });
  const batt = cap('battery', 80, { name: 'Batterie' });
  const motion = cap('motion', true, { name: 'Bewegung' });
  const d = device([temp, batt, motion]);
  const a = render(DeviceValues, setup(d).props);
  expect([...a.container.querySelectorAll('.label')].map((l) => l.textContent)).toEqual(['Temperatur']);
  cleanup();
  const b = render(DeviceValues, setup(d, { display_types: ['battery', 'temperature'] }).props);
  expect([...b.container.querySelectorAll('.label')].map((l) => l.textContent)).toEqual(['Temperatur', 'Batterie']);
});

test('without a wanted capability nothing is rendered', () => {
  const { container } = render(DeviceValues, setup(device([cap('motion', true)])).props);
  expect(container.querySelector('[data-testid="device-values"]')).toBeNull();
  cleanup();
  const none = render(DeviceValues, setup(device([cap('temperature', 20)]), {}, []).props);
  expect(none.container.querySelector('[data-testid="device-values"]')).toBeNull();
});

test('visibility: capabilities the viewer may not see (level none) are not shown, and a device with only those shows nothing', () => {
  const temp = cap('temperature', 20, { name: 'Temperatur' });
  const hum = cap('humidity', 50, { name: 'Luftfeuchte', level: 'none' });
  const d = device([temp, hum]);
  // the widget itself ignores level "none" even if handed such a capability
  const { container } = render(DeviceValues, setup(d).props);
  expect([...container.querySelectorAll('.label')].map((l) => l.textContent)).toEqual(['Temperatur']);
  cleanup();
  // the host side: boundCapabilities already drops level "none"
  const bound = boundCapabilities({ device_id: 'dev' }, [d]);
  expect(bound.map((b) => b.cap.id)).toEqual([temp.id]);
  const onlyHidden = device([cap('humidity', 50, { level: 'none' })]);
  expect(boundCapabilities({ device_id: 'dev' }, [onlyHidden])).toEqual([]);
});

test('an unavailable value shows a dash and says so for screen readers', () => {
  const temp = cap('temperature', 20, { name: 'Temperatur' }, 'unavailable');
  const { container } = render(DeviceValues, setup(device([temp])).props);
  const v = container.querySelector('button.val')!;
  expect(v.textContent?.replace(/\s+/g, ' ').trim()).toBe(`Temperatur –${t('tile.unavailable')}`);
  expect(v.querySelector('.value')?.classList.contains('off')).toBe(true);
});

test('config.name replaces the device name', () => {
  const { container } = render(DeviceValues, setup(device([cap('temperature', 20)]), { name: 'Bad' }).props);
  expect(container.querySelector('.name')?.textContent).toBe('Bad');
});

test('english texts', () => {
  locale.set('en');
  const { props } = setup(device([cap('humidity', 50)]));
  render(DeviceValues, props);
  expect(screen.getByRole('button', { name: new RegExp(t('tile.details', { name: 'AnwesenheitsSensor Badezimmer' })) })).toBeTruthy();
  expect(document.querySelector('.label')?.textContent).toBe(t('display_types.humidity'));
});

test('configuredTypes: the config list, else the fallback; ofTypes narrows the bound capabilities', () => {
  expect(configuredTypes({})).toEqual(['temperature', 'humidity', 'air_quality']);
  expect(configuredTypes({ display_types: [] })).toEqual(['temperature', 'humidity', 'air_quality']);
  expect(configuredTypes({ display_types: [' battery ', 3, ''] })).toEqual(['battery']);
  expect(configuredTypes(undefined, ['motion'])).toEqual(['motion']);
  const d = device([cap('temperature', 1), cap('motion', true)]);
  const bound = d.capabilities.map((c) => ({ cap: c, device: d }));
  expect(ofTypes(bound, ['temperature']).map((b) => b.cap.display_type)).toEqual(['temperature']);
});

test('real labels: every value stays in the DOM with its full text in the title (nothing is dropped)', () => {
  const labels = ['Temperatur', 'Gefühlte Temperatur', 'Luftfeuchte', 'Höchsttemperatur heute', 'Tiefsttemperatur heute'];
  const caps = labels.map((l, i) => cap('temperature', 10 + i, { name: l, key: `k${i}` }));
  const { container } = render(DeviceValues, setup(device(caps, 'Zuhause')).props);
  expect(container.querySelectorAll('button.val')).toHaveLength(5);
  expect([...container.querySelectorAll('.label')].map((l) => l.getAttribute('title'))).toEqual(labels);
  expect([...container.querySelectorAll('.value')].map((v) => v.getAttribute('title'))).toEqual(['10 °C', '11 °C', '12 °C', '13 °C', '14 °C']);
});

test('three values and one value with a very long name: all values and the full name are there', () => {
  const three = [cap('temperature', 1, { name: 'A' }), cap('humidity', 2, { name: 'B' }), cap('air_quality', 3, { name: 'C' })];
  const a = render(DeviceValues, setup(device(three)).props);
  expect(a.container.querySelectorAll('button.val')).toHaveLength(3);
  cleanup();
  const long = 'Ein sehr langer Gerätename eines Sensors im Badezimmer im Obergeschoss';
  const b = render(DeviceValues, setup(device([cap('temperature', 20, { name: 'Temperatur' })], long)).props);
  expect(b.container.querySelector('.name')?.textContent).toBe(long);
  expect(b.container.querySelector('.name')?.getAttribute('title')).toBe(long);
});

test('editor: a device_values card without a matching visible capability says so instead of staying empty', () => {
  const entry = getWidget('device_values')!;
  const d = device([cap('motion', true)]);
  const base = {
    widget: { id: 'w1', type: 'device_values', x: 0, y: 0, w: 3, h: 1, device_id: 'dev' },
    sectionId: 's1', cols: 12, title: 'Gerätewerte', broken: null, entry, formFactor: 'desktop', editable: false, selected: false,
    limits: { minW: 1, minH: 1, maxW: 12, maxH: 2 }, helpId: 'h', onselect: () => {}, onkey: () => {}, onmove: () => {}, onmovesection: () => {}, onresize: () => {}, onconfig: () => {}, onremove: () => {}
  };
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  const empty = render(EditTile, { ...base, bound: d.capabilities.map((c) => ({ cap: c, device: d })) } as any);
  expect(empty.container.textContent).toContain(t('editor.no_values'));
  cleanup();
  const d2 = device([cap('temperature', 1)]);
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  const ok = render(EditTile, { ...base, bound: d2.capabilities.map((c) => ({ cap: c, device: d2 })) } as any);
  expect(ok.container.textContent).not.toContain(t('editor.no_values'));
});
