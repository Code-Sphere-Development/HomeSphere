// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/svelte';
import type { Capability, CapabilityState, Device } from '$lib/devices';
import { locale, t } from '$lib/i18n';
import Climate from './builtin/Climate.svelte';
import Group from './builtin/Group.svelte';
import Light from './builtin/Light.svelte';
import Tile from './builtin/Tile.svelte';
import type { BoundCapability, WidgetHost, WidgetProps } from './contract';
import { climateHeating, tileStyle } from './ha-widgets';
import specs from './builtin-specs.json';

vi.mock('$lib/ws', () => ({
  states: { subscribe: (run: (m: Map<string, unknown>) => void) => (run(new Map()), () => {}) },
  subscribe: () => {},
  unsubscribe: () => {},
  onAccessChanged: () => () => {},
  onDeviceChanged: () => () => {},
  onReconnected: () => () => {}
}));

let n = 0;
function cap(type: string, display_type: string, reported: unknown, commands: string[], over: Partial<Capability> = {}): Capability {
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
    commands,
    ...over
  };
}
const lamp = (reported: unknown, commands = ['turn_on', 'turn_off', 'toggle', 'set_brightness']) => cap('light', 'light', reported, commands);
const thermostat = (reported: unknown) => cap('climate', 'climate', reported, ['set_mode', 'set_target_temperature']);

function setup(c: Capability, config: Record<string, unknown> = {}, over: Partial<WidgetProps> = {}) {
  const d: Device = { id: 'dev', name: 'Wohnzimmer', area: null, manufacturer: '', model: '', category: '', is_group: false, capabilities: [c] };
  const command = vi.fn(async () => {});
  const host = {
    t: (k: string, p?: Record<string, string | number>) => t(k, p),
    locale: 'de',
    state: (): CapabilityState => c.state,
    command,
    openDetails: vi.fn()
  } as unknown as WidgetHost;
  const bound: BoundCapability[] = [{ cap: c, device: d }];
  const props = { config, bound, size: { w: 2, h: 1 }, formFactor: 'desktop', readOnly: false, host, ...over } as WidgetProps;
  return { props, command, host };
}

beforeEach(() => locale.set('de'));
afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

/** A pill 200 px wide: pointer events of a drag from x0 to x1 (clientY constant). */
async function drag(face: HTMLElement, x0: number, x1: number, y1 = 0) {
  face.getBoundingClientRect = () => ({ width: 200, height: 48, left: 0, top: 0, right: 200, bottom: 48, x: 0, y: 0, toJSON() {} }) as DOMRect;
  await fireEvent.pointerDown(face, { pointerId: 1, clientX: x0, clientY: 0, button: 0 });
  await fireEvent.pointerMove(face, { pointerId: 1, clientX: x1, clientY: y1 });
  await fireEvent.pointerUp(face, { pointerId: 1, clientX: x1, clientY: y1 });
}

test('tileStyle reads style and layout', () => {
  expect(tileStyle({})).toEqual({ pill: false, vertical: false, accent: 'amber' });
  expect(tileStyle({ style: 'pill', layout: 'vertical' })).toEqual({ pill: true, vertical: true, accent: 'amber' });
  expect(tileStyle({ style: 'default', layout: 'horizontal' })).toEqual({ pill: false, vertical: false, accent: 'amber' });
});

test('active_color: known accents pass, unknown ones fall back to amber; amber sets no attribute', () => {
  expect(tileStyle({ active_color: 'blue' }).accent).toBe('blue');
  expect(tileStyle({ active_color: 'pink' }).accent).toBe('amber');
  const blue = render(Tile, setup(lamp({ on: true }), { active_color: 'blue' }).props);
  expect(blue.container.querySelector('.tile')?.getAttribute('data-accent')).toBe('blue');
  cleanup();
  const plain = render(Tile, setup(lamp({ on: true }), { active_color: 'amber' }).props);
  expect(plain.container.querySelector('.tile')?.hasAttribute('data-accent')).toBe(false);
});

test('a light is blue without an own active_color (amber was too glaring); the others stay amber; an own colour wins', () => {
  expect(tileStyle({}, 'blue').accent).toBe('blue');
  expect(tileStyle({ active_color: 'amber' }, 'blue').accent).toBe('amber');
  const light = render(Light, setup(lamp({ on: true, brightness: 40 })).props);
  expect(light.container.querySelector('.tile')?.getAttribute('data-accent')).toBe('blue');
  cleanup();
  const sw = render(Tile, setup(cap('switch', 'switch', { on: true }, ['turn_on', 'turn_off'])).props);
  expect(sw.container.querySelector('.tile')?.hasAttribute('data-accent')).toBe(false);
  cleanup();
  const own = render(Light, setup(lamp({ on: true }), { active_color: 'green' }).props);
  expect(own.container.querySelector('.tile')?.getAttribute('data-accent')).toBe('green');
});

test('a dimmable light in the default style shows the brightness as a fill in one row, not from two rows (slider)', () => {
  const one = render(Light, setup(lamp({ on: true, brightness: 30 })).props);
  expect((one.container.querySelector('.fill') as HTMLElement).style.width).toBe('30%');
  cleanup();
  const two = render(Light, setup(lamp({ on: true, brightness: 30 }), {}, { size: { w: 2, h: 2 } }).props);
  expect(two.container.querySelector('.fill')).toBeNull();
  expect(two.container.querySelector('input[type=range]')).toBeTruthy();
});

test('climate in one row (default style): row layout with − and +, the tight two-cell case stacks name over − target +', () => {
  const wide = render(Climate, setup(thermostat({ mode: 'heat', current_temperature: 20.5, target_temperature: 22 }), {}, { size: { w: 4, h: 1 } }).props);
  expect(wide.container.querySelector('.tile.pill:not(.nosym)')).toBeTruthy();
  expect(wide.container.querySelectorAll('.adjust button')).toHaveLength(2);
  expect(wide.container.textContent).toContain('20,5');
  cleanup();
  const tight = render(Climate, setup(thermostat({ mode: 'heat', current_temperature: 20.5, target_temperature: 22 }), {}, { size: { w: 2, h: 1 } }).props);
  expect(tight.container.querySelector('.tile.nosym.stack')).toBeTruthy();
  expect(tight.container.querySelector('.adjust.tight .target')?.textContent).toContain('22');
  cleanup();
  const tall = render(Climate, setup(thermostat({ mode: 'heat', target_temperature: 22 }), {}, { size: { w: 4, h: 2 } }).props);
  expect(tall.container.querySelector('.tile.pill')).toBeNull();
});

test('climateHeating: hvac_action wins; else mode heat below the target', () => {
  expect(climateHeating({ hvac_action: 'heating', mode: 'off' })).toBe(true);
  expect(climateHeating({ hvac_action: 'idle', mode: 'heat', current_temperature: 18, target_temperature: 22 })).toBe(false);
  expect(climateHeating({ mode: 'heat', current_temperature: 18, target_temperature: 22 })).toBe(true);
  expect(climateHeating({ mode: 'heat', current_temperature: 23, target_temperature: 22 })).toBe(false);
  expect(climateHeating({ mode: 'heat' })).toBe(true);
  expect(climateHeating({ mode: 'cool', current_temperature: 18, target_temperature: 22 })).toBe(false);
  expect(climateHeating(null)).toBe(false);
});

test('pill and vertical are classes of the tile body; the default has neither', () => {
  const { container } = render(Tile, setup(lamp({ on: true, brightness: 50 }), { style: 'pill', layout: 'vertical' }).props);
  expect(container.querySelector('.tile.pill.vertical')).toBeTruthy();
  cleanup();
  const plain = render(Tile, setup(lamp({ on: true })).props);
  expect(plain.container.querySelector('.tile.pill')).toBeNull();
  expect(plain.container.querySelector('.fill')).toBeNull();
});

test('dimmable pill: fill shows the brightness, a drag sets it once on release, the tap after it does not toggle', async () => {
  const { props, command } = setup(lamp({ on: true, brightness: 40 }), { style: 'pill' });
  const { container } = render(Light, props);
  const face = container.querySelector('.face') as HTMLElement;
  expect((container.querySelector('.fill') as HTMLElement).style.width).toBe('40%');
  await drag(face, 10, 60); // +50 px of 200 = +25 %
  expect(command).toHaveBeenCalledTimes(1);
  expect(command).toHaveBeenCalledWith(props.bound[0].cap.id, 'set_brightness', { value: 65 });
  expect((container.querySelector('.fill') as HTMLElement).style.width).toBe('65%');
  await fireEvent.click(face);
  expect(command).toHaveBeenCalledTimes(1); // the click that ends a drag is swallowed
  await fireEvent.click(face);
  expect(command).toHaveBeenLastCalledWith(props.bound[0].cap.id, 'turn_off');
});

test('dimmable pill: a long press while dragging does not lose the level; it yields to the reported one afterwards', async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
  const { props, command } = setup(lamp({ on: true, brightness: 40 }), { style: 'pill' });
  const { container } = render(Light, props);
  const face = container.querySelector('.face') as HTMLElement;
  face.getBoundingClientRect = () => ({ width: 200, height: 48, left: 0, top: 0, right: 200, bottom: 48, x: 0, y: 0, toJSON() {} }) as DOMRect;
  await fireEvent.pointerDown(face, { pointerId: 1, clientX: 10, clientY: 0, button: 0 });
  await fireEvent.pointerMove(face, { pointerId: 1, clientX: 60, clientY: 0 });
  await vi.advanceTimersByTimeAsync(6000); // finger rests on the pill
  expect((container.querySelector('.fill') as HTMLElement).style.width).toBe('65%');
  await fireEvent.pointerUp(face, { pointerId: 1, clientX: 60, clientY: 0 });
  expect(command).toHaveBeenCalledWith(props.bound[0].cap.id, 'set_brightness', { value: 65 });
  // the device never answers: the fill goes back to the reported level
  await vi.advanceTimersByTimeAsync(2600);
  expect((container.querySelector('.fill') as HTMLElement).style.width).toBe('40%');
});

test('dimmable pill: a small movement is a tap, a vertical swipe changes nothing', async () => {
  const { props, command } = setup(lamp({ on: true, brightness: 40 }), { style: 'pill' });
  const { container } = render(Light, props);
  const face = container.querySelector('.face') as HTMLElement;
  await drag(face, 10, 15); // under the threshold
  await drag(face, 10, 18, 60); // mostly vertical
  expect(command).not.toHaveBeenCalled();
  await fireEvent.click(face);
  expect(command).toHaveBeenCalledWith(props.bound[0].cap.id, 'turn_off');
});

test('dimmable pill: the level clamps to 0..100; an off light starts at 0', async () => {
  const on = setup(lamp({ on: true, brightness: 90 }), { style: 'pill' });
  const a = render(Light, on.props);
  await drag(a.container.querySelector('.face') as HTMLElement, 0, 150);
  expect(on.command).toHaveBeenCalledWith(on.props.bound[0].cap.id, 'set_brightness', { value: 100 });
  cleanup();
  const off = setup(lamp({ on: false, brightness: 70 }), { style: 'pill' });
  const b = render(Light, off.props);
  expect((b.container.querySelector('.fill') as HTMLElement).style.width).toBe('0%');
});

test('dimmable pill: arrow keys change the level, committed after a short pause', async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
  const { props, command } = setup(lamp({ on: true, brightness: 40 }), { style: 'pill' });
  const { container } = render(Light, props);
  const face = container.querySelector('.face') as HTMLElement;
  await fireEvent.keyDown(face, { key: 'ArrowRight' });
  await fireEvent.keyDown(face, { key: 'ArrowRight' });
  await fireEvent.keyDown(face, { key: 'ArrowLeft', shiftKey: true });
  expect(command).not.toHaveBeenCalled();
  expect(screen.getByRole('status').textContent).toContain('49 %');
  await vi.advanceTimersByTimeAsync(450);
  expect(command).toHaveBeenCalledTimes(1);
  expect(command).toHaveBeenCalledWith(props.bound[0].cap.id, 'set_brightness', { value: 49 });
});

test('no level control without set_brightness, read-only or without control level', () => {
  for (const [c, ro] of [
    [lamp({ on: true, brightness: 40 }, ['turn_on', 'turn_off', 'toggle']), false],
    [lamp({ on: true, brightness: 40 }), true],
    [{ ...lamp({ on: true, brightness: 40 }), level: 'view' } as Capability, false]
  ] as [Capability, boolean][]) {
    cleanup();
    const { container } = render(Light, setup(c, { style: 'pill' }, { readOnly: ro }).props);
    expect(container.querySelector('.fill')).toBeNull();
    expect(container.querySelector('.face.leveled')).toBeNull();
  }
});

test('default style keeps the range slider of a two-row light and has no fill', () => {
  const { container } = render(Light, setup(lamp({ on: true, brightness: 40 }), {}, { size: { w: 2, h: 2 } }).props);
  expect(container.querySelector('input[type="range"]')).toBeTruthy();
  expect(container.querySelector('.fill')).toBeNull();
});

test('a dimmable light is draggable over the whole tile in the default style, one row (drag and arrow keys)', async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
  const { props, command } = setup(lamp({ on: true, brightness: 40 }));
  const { container } = render(Light, props);
  const face = container.querySelector('.face') as HTMLElement;
  expect(face.classList.contains('leveled')).toBe(true);
  await drag(face, 10, 60);
  expect(command).toHaveBeenCalledWith(props.bound[0].cap.id, 'set_brightness', { value: 65 });
  await vi.advanceTimersByTimeAsync(100);
  await fireEvent.keyDown(face, { key: 'ArrowRight' });
  await vi.advanceTimersByTimeAsync(450);
  expect(command).toHaveBeenLastCalledWith(props.bound[0].cap.id, 'set_brightness', { value: 70 });
});

test('a dimmable light is draggable in the vertical layout, one row', async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
  const { props, command } = setup(lamp({ on: true, brightness: 40 }), { layout: 'vertical' });
  const { container } = render(Light, props);
  const face = container.querySelector('.face') as HTMLElement;
  expect(container.querySelector('.tile.vertical')).toBeTruthy();
  expect((container.querySelector('.fill') as HTMLElement).style.width).toBe('40%');
  await drag(face, 10, 60);
  expect(command).toHaveBeenCalledWith(props.bound[0].cap.id, 'set_brightness', { value: 65 });
  await vi.advanceTimersByTimeAsync(100);
  await fireEvent.keyDown(face, { key: 'ArrowLeft' });
  await vi.advanceTimersByTimeAsync(450);
  expect(command).toHaveBeenLastCalledWith(props.bound[0].cap.id, 'set_brightness', { value: 60 });
});

test('two rows: the range slider sets the brightness, the tile itself is not draggable', async () => {
  for (const layout of ['horizontal', 'vertical']) {
    cleanup();
    const { props, command } = setup(lamp({ on: true, brightness: 40 }), { layout }, { size: { w: 2, h: 2 } });
    const { container } = render(Light, props);
    expect(container.querySelector('input[type="range"]')).toBeTruthy();
    const face = container.querySelector('.face') as HTMLElement;
    expect(face.classList.contains('leveled')).toBe(false);
    await drag(face, 10, 60);
    await fireEvent.keyDown(face, { key: 'ArrowRight' });
    expect(command).not.toHaveBeenCalled();
  }
});

test('not dimmable or read-only: no drag over the tile in the default and vertical layouts', () => {
  for (const layout of ['horizontal', 'vertical']) {
    for (const [c, ro] of [
      [lamp({ on: true, brightness: 40 }, ['turn_on', 'turn_off', 'toggle']), false],
      [lamp({ on: true, brightness: 40 }), true]
    ] as [Capability, boolean][]) {
      cleanup();
      const { container } = render(Light, setup(c, { layout }, { readOnly: ro }).props);
      expect(container.querySelector('.fill')).toBeNull();
      expect(container.querySelector('.face.leveled')).toBeNull();
    }
  }
});

test('climate: tinted only with active_color AND while heating, in every size alike', () => {
  const cfg = { active_color: 'orange' };
  for (const size of [{ w: 4, h: 2 }, { w: 4, h: 1 }, { w: 2, h: 1 }]) {
    const heating = render(Climate, setup(thermostat({ mode: 'heat', current_temperature: 19, target_temperature: 22 }), cfg, { size }).props);
    expect(heating.container.querySelector('.tile.warm')).toBeTruthy();
    cleanup();
    const idle = render(Climate, setup(thermostat({ mode: 'heat', hvac_action: 'idle', current_temperature: 19, target_temperature: 22 }), cfg, { size }).props);
    expect(idle.container.querySelector('.tile.warm')).toBeNull();
    cleanup();
    const plain = render(Climate, setup(thermostat({ mode: 'heat', hvac_action: 'heating', current_temperature: 19, target_temperature: 22 }), {}, { size }).props);
    expect(plain.container.querySelector('.tile.warm')).toBeNull();
    cleanup();
  }
});

test('climate in one row: normal card look (one small state line, spoken "Soll" label), the frame decides the corners', () => {
  const { container } = render(Climate, setup(thermostat({ mode: 'heat', current_temperature: 19, target_temperature: 22 }), {}, { size: { w: 4, h: 1 } }).props);
  expect(container.querySelector('.tile')?.getAttribute('data-scale')).toBe('m');
  expect(container.querySelector('.tile.row')).toBeTruthy();
  expect(container.querySelector('.target .label.sr')?.textContent).toBe('Soll');
  expect(container.querySelector('[data-testid=tile-state]')?.textContent).toContain('19');
  // the "…" is not needed (a tap on the tile opens the details) but stays reachable and named
  expect(container.querySelector('.tile.nomore button.more')?.getAttribute('aria-label')).toBe('Details zu Wohnzimmer');
});

test('climate pill: one row with − and + inline, target changes by a step', async () => {
  const { props, command } = setup(thermostat({ mode: 'heat', current_temperature: 19, target_temperature: 22 }), { style: 'pill' });
  props.bound[0].cap.attributes = { temperature_step: 0.5, min_temperature: 5, max_temperature: 30 };
  const { container } = render(Climate, props);
  expect(container.querySelector('.tile.pill')).toBeTruthy();
  await fireEvent.click(screen.getByRole('button', { name: t('controls.warmer') }));
  expect(command).toHaveBeenCalledWith(props.bound[0].cap.id, 'set_target_temperature', { value: 22.5 });
  await fireEvent.click(screen.getByRole('button', { name: t('controls.colder') }));
  expect(command).toHaveBeenLastCalledWith(props.bound[0].cap.id, 'set_target_temperature', { value: 21.5 });
});

test('climate vertical in one row stays the plain tile (as before)', () => {
  const { container } = render(Climate, setup(thermostat({ mode: 'heat', target_temperature: 22 }), { layout: 'vertical' }, { size: { w: 2, h: 1 } }).props);
  expect(container.querySelector('.tile.vertical')).toBeTruthy();
  expect(container.querySelector('.adjust')).toBeNull();
});

test('climate one row: + raises the target; the "..." gives way (nomore) in every one-row size', async () => {
  const { props, command } = setup(thermostat({ mode: 'heat', current_temperature: 20, target_temperature: 22 }), {}, { size: { w: 2, h: 1 } });
  const { container } = render(Climate, props);
  expect(container.querySelector('.tile.nomore')).toBeTruthy();
  await fireEvent.click(container.querySelectorAll('.adjust button')[1]);
  expect(command).toHaveBeenCalledWith(props.bound[0].cap.id, 'set_target_temperature', { value: 22.5 });
  cleanup();
  const wide = render(Climate, setup(thermostat({ mode: 'heat', target_temperature: 22 }), {}, { size: { w: 4, h: 1 } }).props);
  expect(wide.container.querySelector('.tile.nomore:not(.stack)')).toBeTruthy();
  cleanup();
  const three = render(Climate, setup(thermostat({ mode: 'heat', target_temperature: 22 }), {}, { size: { w: 3, h: 1 } }).props);
  expect(three.container.querySelector('.tile.nomore:not(.stack)')).toBeTruthy();
  cleanup();
  const tall = render(Climate, setup(thermostat({ mode: 'heat', target_temperature: 22 }), {}, { size: { w: 4, h: 2 } }).props);
  expect(tall.container.querySelector('.tile.nomore')).toBeNull();
});

test('climate one row: the target number stays in the DOM (with show_state off too)', () => {
  const { container } = render(Climate, setup(thermostat({ mode: 'heat', current_temperature: 20, target_temperature: 22 }), { show_state: false }, { size: { w: 3, h: 1 } }).props);
  expect(container.querySelector('.adjust .target')?.textContent).toContain('22');
  expect(container.querySelector('button.more')).toBeTruthy();
});

/** A pill of the given width whose symbol sits at the left (rects are all happy-dom lacks). */
function layout(container: HTMLElement, width: number) {
  const rect = (l: number, w: number) => ({ left: l, right: l + w, width: w, height: 48, top: 0, bottom: 48, x: l, y: 0, toJSON() {} }) as DOMRect;
  (container.querySelector('.tile') as HTMLElement).getBoundingClientRect = () => rect(0, width);
  (container.querySelector('.sym') as HTMLElement).getBoundingClientRect = () => rect(8, 32);
}

test('a narrow pill: a tap on the text opens the details, a tap on the symbol still switches, keys act', async () => {
  const { props, command, host } = setup(lamp({ on: true, brightness: 60 }), { style: 'pill' });
  const { container } = render(Light, props);
  layout(container, 170);
  const face = container.querySelector('.face') as HTMLElement;
  await fireEvent.click(face, { detail: 1, clientX: 100 });
  expect(host.openDetails).toHaveBeenCalledWith(props.bound[0].cap.id);
  expect(command).not.toHaveBeenCalled();
  await fireEvent.click(face, { detail: 1, clientX: 20 });
  expect(command).toHaveBeenCalledTimes(1);
  // keyboard / assistive technology (a click without pointer detail) keeps the primary action
  await fireEvent.click(face, { detail: 0, clientX: 100 });
  expect(command).toHaveBeenCalledTimes(2);
  // the details stay reachable: a named button in the tab order (CSS hides it visually on a narrow pill)
  expect(screen.getByRole('button', { name: 'Details zu Wohnzimmer' })).toBeTruthy();
});

test('a wide pill keeps the whole face as the switch', async () => {
  const { props, command, host } = setup(lamp({ on: true, brightness: 60 }), { style: 'pill' });
  const { container } = render(Light, props);
  layout(container, 400);
  await fireEvent.click(container.querySelector('.face') as HTMLElement, { detail: 1, clientX: 200 });
  expect(command).toHaveBeenCalledTimes(1);
  expect(host.openDetails).not.toHaveBeenCalled();
});

test('a narrow pill still dims by dragging over the text', async () => {
  const { props, command } = setup(lamp({ on: true, brightness: 60 }), { style: 'pill' });
  const { container } = render(Light, props);
  layout(container, 170);
  await drag(container.querySelector('.face') as HTMLElement, 100, 140);
  expect(command).toHaveBeenCalledWith(props.bound[0].cap.id, 'set_brightness', { value: 80 });
});

test('group: the style option makes it a pill like the tiles next to it', () => {
  const g = cap('light', 'light', { on: true }, ['turn_on', 'turn_off', 'toggle']);
  const { props } = setup(g, { style: 'pill' });
  props.bound[0].device.is_group = true;
  const { container } = render(Group, props);
  expect(container.querySelector('.tile.pill')).toBeTruthy();
  cleanup();
  const plain = setup(g, {});
  plain.props.bound[0].device.is_group = true;
  expect(render(Group, plain.props).container.querySelector('.tile.pill')).toBeNull();
});

test('default-style light: the shown level is clamped; the tile is adjustable (drag, arrow keys)', () => {
  const { props } = setup(lamp({ on: true, brightness: 140 }));
  const { container } = render(Light, props);
  const face = container.querySelector('.face') as HTMLElement;
  expect((container.querySelector('.fill') as HTMLElement).style.width).toBe('100%');
  expect(face.getAttribute('aria-keyshortcuts')).toBe('ArrowLeft ArrowRight');
  expect(face.classList.contains('leveled')).toBe(true);
});

test('a heating climate with active_color uses the accent instead of orange', () => {
  const { container } = render(Climate, setup(thermostat({ mode: 'heat', current_temperature: 18, target_temperature: 22 }), { active_color: 'blue' }, { size: { w: 4, h: 2 } }).props);
  const tile = container.querySelector('.tile') as HTMLElement;
  expect(tile.classList.contains('warm')).toBe(true);
  expect(tile.getAttribute('data-accent')).toBe('blue');
});

test('the group spec offers the pill style like tile and light', () => {
  const props = (type: string) => (specs as unknown as { type: string; config_schema: { properties: Record<string, { enum?: string[] }> } }[]).find((x) => x.type === type)!.config_schema.properties;
  expect(props('group').style.enum).toEqual(props('tile').style.enum);
});
