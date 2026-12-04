// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import type { Capability, CapabilityState, Device } from '$lib/devices';
import { locale, t } from '$lib/i18n';
import { registerBuiltins } from './builtin';
import { createRegistry } from './registry';
import InfoTimer from './builtin/InfoTimer.svelte';
import NumberSlider from './builtin/NumberSlider.svelte';
import Room from './builtin/Room.svelte';
import Timer from './builtin/Timer.svelte';
import { describe as describeCap } from './builtin/describe';
import type { BoundCapability, WidgetHost, WidgetProps } from './contract';
import { deviceChoices } from './choices';
import { presenceRows } from './home-data';
import {
  formatCountdown,
  formatHumidity,
  formatTemperature,
  isTimerCap,
  parseSeconds,
  roomIcon,
  roomView,
  sliderBounds,
  timerText,
  timerView
} from './ha-widgets';

const api = vi.hoisted(() => ({ devices: [] as unknown[], request: vi.fn() }));
vi.mock('$lib/api', async (orig) => ({ ...(await orig<typeof import('$lib/api')>()), request: api.request }));
const live = vi.hoisted(() => ({ map: new Map<string, unknown>() }));
vi.mock('$lib/ws', () => ({
  states: { subscribe: (run: (m: Map<string, unknown>) => void) => (run(live.map), () => {}) },
  subscribe: () => {},
  unsubscribe: () => {},
  onAccessChanged: () => () => {},
  onDeviceChanged: () => () => {},
  onReconnected: () => () => {}
}));

let n = 0;
function cap(key: string, display_type: string, type: string, reported: unknown, over: Partial<Capability> = {}): Capability {
  const id = `c${++n}`;
  return {
    id,
    device_id: 'd',
    key,
    name: '',
    type,
    display_type,
    security_relevant: false,
    require_pin: false,
    confirms_state: false,
    attributes: {},
    level: 'control',
    state: { availability: 'available', reported, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false },
    commands: [],
    ...over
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
const bind = (d: Device): BoundCapability[] => d.capabilities.map((c) => ({ cap: c, device: d }));

/** A host over a fixed set of states; command calls are recorded. */
function makeHost(caps: Capability[], command = vi.fn(async () => {})) {
  const byId = new Map(caps.map((c) => [c.id, c]));
  const host = {
    t: (k: string, p?: Record<string, string | number>) => t(k, p),
    locale: 'de',
    state: (id: string): CapabilityState | undefined => byId.get(id)?.state,
    command,
    openDetails: vi.fn()
  } as unknown as WidgetHost;
  return { host, command };
}
function props(d: Device, config: Record<string, unknown> = {}, over: Partial<WidgetProps> = {}, command?: ReturnType<typeof vi.fn>) {
  const { host, command: cmd } = makeHost(d.capabilities, command as never);
  return { p: { config, bound: bind(d), size: { w: 2, h: 1 }, formFactor: 'desktop', readOnly: false, host, ...over } as WidgetProps, command: cmd, host };
}

beforeEach(() => {
  locale.set('de');
  live.map = new Map();
  api.devices = [];
  api.request.mockImplementation(async (_m: string, path: string) => {
    if (path === '/devices') return { devices: api.devices };
    throw new Error(`unexpected ${path}`);
  });
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

// ------------------------------------------------------------------- Timer

const NOW = Date.parse('2026-12-04T10:00:00Z');
const timerCap = (reported: Record<string, unknown>, over: Partial<Capability> = {}) => cap('timer', 'sensor', 'sensor', reported, { name: 'Waschmaschine', ...over });

test('timer sensors are detected by their state keys, not by plugin', () => {
  expect(isTimerCap({ type: 'sensor', attributes: {} }, { value: 'active', finishes_at: 'x' })).toBe(true);
  expect(isTimerCap({ type: 'sensor', attributes: {} }, { value: 'idle', remaining: 0 })).toBe(true);
  expect(isTimerCap({ type: 'sensor', attributes: { remaining: 0 } }, { value: 'idle' })).toBe(true);
  expect(isTimerCap({ type: 'sensor', attributes: { duration: 300 } }, { value: 'idle' })).toBe(false);
  expect(isTimerCap({ type: 'sensor', attributes: {} }, { value: 21.5 })).toBe(false);
  expect(isTimerCap({ type: 'switch', attributes: {} }, { finishes_at: 'x' })).toBe(false);
});

test('parseSeconds and formatCountdown: mm:ss below an hour, h:mm:ss above, rounding up', () => {
  expect(parseSeconds(90)).toBe(90);
  expect(parseSeconds('90')).toBe(90);
  expect(parseSeconds('0:05:00')).toBe(300);
  expect(parseSeconds('1:02:03')).toBe(3723);
  expect(parseSeconds('abc')).toBeUndefined();
  expect(parseSeconds(-1)).toBeUndefined();
  expect(formatCountdown(65)).toBe('01:05');
  expect(formatCountdown(0)).toBe('00:00');
  expect(formatCountdown(0.2)).toBe('00:01');
  expect(formatCountdown(3600)).toBe('1:00:00');
  expect(formatCountdown(3725)).toBe('1:02:05');
  expect(formatCountdown(-5)).toBe('00:00');
});

test('timerView: active counts from finishes_at, stops at 0; paused keeps remaining; idle', () => {
  const finishes = new Date(NOW + 65_000).toISOString();
  expect(timerView({ value: 'active', finishes_at: finishes }, NOW)).toMatchObject({ status: 'active', remaining: 65, finishesAt: NOW + 65_000 });
  expect(timerView({ value: 'active', finishes_at: finishes }, NOW + 90_000).remaining).toBe(0);
  expect(timerView({ value: 'paused', remaining: '0:02:30' }, NOW)).toEqual({ status: 'paused', remaining: 150 });
  expect(timerView({ value: 'idle' }, NOW)).toEqual({ status: 'idle' });
  expect(timerView({ value: 'active', remaining: 40 }, NOW)).toEqual({ status: 'active', remaining: 40 });
  const tr = (k: string) => t(k);
  expect(timerText({ status: 'idle' }, tr)).toBe('Aus');
  expect(timerText({ status: 'idle' }, tr, 'Bereit')).toBe('Bereit');
  expect(timerText({ status: 'paused', remaining: 150 }, tr)).toBe('02:30 · Pausiert');
});

test('describe shows a timer sensor generically (no widget needed)', () => {
  const c = timerCap({ value: 'paused', remaining: 90 });
  expect(describeCap(c, c.state, (k) => t(k)).text).toBe('01:30 · Pausiert');
  const idle = timerCap({ value: 'idle', remaining: 0 });
  expect(describeCap(idle, idle.state, (k) => t(k))).toEqual({ text: 'Aus', active: false });
});

test('Timer tile ticks every second and stops at 0', async () => {
  vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval', 'setTimeout', 'clearTimeout'] });
  vi.setSystemTime(NOW);
  const d = dev('Waschmaschine', [timerCap({ value: 'active', duration: 3, remaining: 3, finishes_at: new Date(NOW + 3000).toISOString() })]);
  const { p } = props(d);
  render(Timer, p);
  expect(screen.getByTestId('tile-state').textContent).toContain('00:03');
  await vi.advanceTimersByTimeAsync(1000);
  expect(screen.getByTestId('tile-state').textContent).toContain('00:02');
  await vi.advanceTimersByTimeAsync(2000);
  expect(screen.getByTestId('tile-state').textContent).toContain('00:00');
  expect(vi.getTimerCount()).toBe(0);
  await vi.advanceTimersByTimeAsync(5000);
  expect(screen.getByTestId('tile-state').textContent).toContain('00:00');
});

test('Timer tile: paused shows remaining, idle shows Aus or the configured text', () => {
  const paused = dev('A', [timerCap({ value: 'paused', remaining: 125 })]);
  render(Timer, props(paused).p);
  expect(screen.getByTestId('tile-state').textContent).toContain('02:05 · Pausiert');
  cleanup();
  const idle = dev('B', [timerCap({ value: 'idle' })]);
  render(Timer, props(idle).p);
  expect(screen.getByTestId('tile-state').textContent).toContain('Aus');
  cleanup();
  render(Timer, props(idle, { idle_text: 'Frei' }).p);
  expect(screen.getByTestId('tile-state').textContent).toContain('Frei');
});

test('InfoTimer chip: countdown with the name, idle text', async () => {
  vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval', 'setTimeout', 'clearTimeout'] });
  vi.setSystemTime(NOW);
  const d = dev('Spülmaschine', [timerCap({ value: 'active', finishes_at: new Date(NOW + 3725_000).toISOString() }, { name: '' })]);
  const { container } = render(InfoTimer, props(d).p);
  expect(container.textContent).toContain('1:02:05');
  expect(container.textContent).toContain('Spülmaschine');
  await vi.advanceTimersByTimeAsync(1000);
  expect(container.textContent).toContain('1:02:04');
  cleanup();
  const idle = dev('Spülmaschine', [timerCap({ value: 'idle' }, { name: '' })]);
  const r = render(InfoTimer, props(idle).p);
  expect(r.container.textContent).toContain('Aus');
});

// ------------------------------------------------------------ Zahl (Regler)

const numberCap = (value: number, over: Partial<Capability> = {}) =>
  cap('n', 'generic', 'number', { value }, { name: 'Komfort', attributes: { min: 16, max: 24, step: 0.5, unit: '°C' }, commands: ['set_value'], ...over });

test('sliderBounds: attributes with defaults and a safe fallback', () => {
  expect(sliderBounds({ min: 16, max: 24, step: 0.5 })).toEqual({ min: 16, max: 24, step: 0.5, decimals: 1 });
  expect(sliderBounds({})).toEqual({ min: 0, max: 100, step: 1, decimals: 0 });
  expect(sliderBounds({ min: 5, max: 5, step: 0 })).toEqual({ min: 0, max: 100, step: 1, decimals: 0 });
  expect(sliderBounds(undefined).max).toBe(100);
});

test('NumberSlider shows value with unit, fill and bounds; debounces set_value to the last position', async () => {
  vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval', 'setTimeout', 'clearTimeout'] });
  const d = dev('Heizung', [numberCap(20)]);
  const { p, command } = props(d);
  const { container } = render(NumberSlider, p);
  expect(screen.getByTestId('number-value').textContent).toBe('20,0 °C');
  const input = container.querySelector('input[type="range"]') as HTMLInputElement;
  expect([input.min, input.max, input.step]).toEqual(['16', '24', '0.5']);
  expect((container.querySelector('.fill') as HTMLElement).style.width).toBe('50%');
  await fireEvent.input(input, { target: { value: '21' } });
  await fireEvent.input(input, { target: { value: '22.5' } });
  expect(screen.getByTestId('number-value').textContent).toBe('22,5 °C');
  expect(command).not.toHaveBeenCalled();
  await vi.advanceTimersByTimeAsync(450);
  expect(command).toHaveBeenCalledTimes(1);
  expect(command).toHaveBeenCalledWith(d.capabilities[0].id, 'set_value', { value: 22.5 });
});

test('NumberSlider goes back to the reported value when the command fails', async () => {
  vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval', 'setTimeout', 'clearTimeout'] });
  const d = dev('Heizung', [numberCap(20)]);
  const { p } = props(d, {}, {}, vi.fn(async () => Promise.reject(new Error('refused'))));
  const { container } = render(NumberSlider, p);
  await fireEvent.input(container.querySelector('input')!, { target: { value: '23' } });
  await vi.advanceTimersByTimeAsync(450);
  expect(screen.getByTestId('number-value').textContent).toBe('20,0 °C');
});

test('NumberSlider is disabled without control level, on a read-only dashboard or without set_value', () => {
  for (const [over, ro] of [
    [{ level: 'view' }, false],
    [{}, true],
    [{ commands: [] }, false]
  ] as [Partial<Capability>, boolean][]) {
    cleanup();
    const d = dev('Heizung', [numberCap(20, over)]);
    const { container } = render(NumberSlider, props(d, {}, { readOnly: ro }).p);
    expect((container.querySelector('input') as HTMLInputElement).disabled).toBe(true);
    expect(container.querySelector('.locked')).toBeTruthy();
  }
});

// -------------------------------------------------------------------- Raum

const bool = (on: boolean) => ({ on });
const unavailable = (c: Capability): Capability => ({ ...c, state: { ...c.state, availability: 'unavailable' } });

function room(caps: Capability[]) {
  return dev('Sensoren', caps, 'Wohnzimmer');
}

test('roomView: occupancy from the room sensors, offline, bed wins, overrides', () => {
  const st = (c: Capability) => c.state;
  const free = room([cap('p', 'presence', 'binary_sensor', bool(false)), cap('t', 'temperature', 'sensor', { value: 21.46 }), cap('h', 'humidity', 'sensor', { value: 45.4 })]);
  const none = () => undefined;
  expect(roomView(bind(free), {}, none, st)).toEqual({ occupancy: 'free', temperature: 21.46, humidity: 45.4 });
  const busy = room([cap('p', 'presence', 'binary_sensor', bool(false)), cap('m', 'motion', 'binary_sensor', bool(true))]);
  expect(roomView(bind(busy), {}, none, st).occupancy).toBe('occupied');
  const off = room([unavailable(cap('p', 'presence', 'binary_sensor', bool(true)))]);
  expect(roomView(bind(off), {}, none, st).occupancy).toBe('offline');
  expect(roomView(bind(room([cap('t', 'temperature', 'sensor', { value: 1 })])), {}, none, st).occupancy).toBe('offline');

  // a bed sensor (from anywhere) that is on wins over occupied, but not over offline
  const bed = cap('b', 'presence', 'binary_sensor', bool(true));
  const lookup = (id: string) => (id === bed.id ? { cap: bed, state: bed.state } : undefined);
  expect(roomView(bind(busy), { bed_capability_id: bed.id }, lookup, st).occupancy).toBe('bed');
  expect(roomView(bind(off), { bed_capability_id: bed.id }, lookup, st).occupancy).toBe('offline');
  const bedOff = cap('b', 'presence', 'binary_sensor', bool(false));
  expect(roomView(bind(busy), { bed_capability_id: bedOff.id }, (id) => (id === bedOff.id ? { cap: bedOff, state: bedOff.state } : undefined), st).occupancy).toBe('occupied');

  // override: only that sensor counts, readings from the override
  const other = cap('p', 'presence', 'binary_sensor', bool(false));
  const t2 = cap('t', 'temperature', 'sensor', { value: 18 });
  const look = (id: string) => [other, t2].filter((c) => c.id === id).map((c) => ({ cap: c, state: c.state }))[0];
  expect(roomView(bind(busy), { occupancy_capability_id: other.id, temperature_capability_id: t2.id }, look, st)).toEqual({ occupancy: 'free', temperature: 18, humidity: undefined });
});

test('formatting: temperature one decimal with comma, humidity whole percent; icon variants', () => {
  expect(formatTemperature(21)).toBe('21,0 °C');
  expect(formatTemperature(21.46)).toBe('21,5 °C');
  expect(formatHumidity(45.6)).toBe('46 %');
  expect(roomIcon('mdi:sofa', true)).not.toBe(roomIcon('mdi:sofa', false));
  expect(roomIcon('mdi:door', false)).toBe(roomIcon('mdi:door', true)); // no outline variant known
  expect(roomIcon(undefined, true)).toBe(roomIcon('mdi:sofa', true));
  expect(roomIcon('mdi:unknown-thing', true)).toBe(roomIcon('mdi:sofa', true));
});

test('Room card: name, Belegt, readings; Frei muted; Im Bett with badge; offline', () => {
  const occupied = room([cap('p', 'presence', 'binary_sensor', bool(true)), cap('t', 'temperature', 'sensor', { value: 21.5 }), cap('h', 'humidity', 'sensor', { value: 45.4 })]);
  const { container } = render(Room, props(occupied).p);
  expect(container.textContent).toContain('Wohnzimmer');
  expect(screen.getByTestId('room-status').textContent).toContain('Belegt');
  expect(screen.getByTestId('room-readings').textContent).toBe('21,5 °C45 %');
  expect(container.querySelector('.room.occupied')).toBeTruthy();
  cleanup();

  const free = room([cap('p', 'presence', 'binary_sensor', bool(false))]);
  const r2 = render(Room, props(free, { name: 'Wohnen' }).p);
  expect(screen.getByTestId('room-status').textContent).toContain('Frei');
  expect(r2.container.textContent).toContain('Wohnen');
  expect(r2.container.querySelector('.occupied')).toBeNull();
  expect(screen.queryByTestId('room-readings')).toBeNull();
  cleanup();

  const bedCap = cap('bed', 'presence', 'binary_sensor', bool(true));
  const sleeping = room([cap('p', 'presence', 'binary_sensor', bool(true)), bedCap]);
  render(Room, props(sleeping, { occupancy_capability_id: sleeping.capabilities[0].id, bed_capability_id: sleeping.capabilities[1].id }).p);
  expect(screen.getByTestId('room-status').textContent).toContain('Im Bett');
  expect(screen.getByTestId('room-bed-badge')).toBeTruthy();
  cleanup();

  const off = room([unavailable(cap('p', 'presence', 'binary_sensor', bool(true)))]);
  render(Room, props(off).p);
  expect(screen.getByTestId('room-status').textContent).toContain('Offline');
});

test('Room card: show_* options hide parts; tap opens the area details', async () => {
  const d = room([cap('p', 'presence', 'binary_sensor', bool(true)), cap('t', 'temperature', 'sensor', { value: 20 }), cap('h', 'humidity', 'sensor', { value: 50 })]);
  render(Room, props(d, { show_humidity: false, show_state: false }).p);
  expect(screen.getByTestId('room-readings').textContent).toBe('20,0 °C');
  expect(screen.queryByTestId('room-status')).toBeNull();
  await fireEvent.click(screen.getByRole('button', { name: /Wohnzimmer/ }));
  await waitFor(() => expect(screen.getByRole('dialog')).toBeTruthy());
  expect(screen.getByRole('dialog').textContent).toContain('Raum Wohnzimmer');
});

test('Room card takes override sensors from another room', async () => {
  const away = dev('Bettsensor', [cap('p', 'presence', 'binary_sensor', bool(true))], 'Schlafzimmer');
  const here = room([cap('p', 'presence', 'binary_sensor', bool(false))]);
  api.devices = [here, away];
  render(Room, props(here, { occupancy_capability_id: away.capabilities[0].id }).p);
  await waitFor(() => expect(screen.getByTestId('room-status').textContent).toContain('Belegt'));
});

// ----------------------------------------------------- Praesenz: eigene Zone

test('presence shows the zone from the capability\'s own `zone` state key when not home', () => {
  const away = dev('Collin', [cap('person:c', 'presence', 'binary_sensor', { on: false, zone: 'Arbeit' }, { name: 'Collin' })]);
  const home = dev('Anna', [cap('person:a', 'presence', 'binary_sensor', { on: true, zone: 'home' }, { name: 'Anna' })]);
  const notHome = dev('Ben', [cap('person:b', 'presence', 'binary_sensor', { on: false, zone: 'not_home' }, { name: 'Ben' })]);
  const labelled = dev('Cem', [cap('person:z', 'presence', 'binary_sensor', { on: false, zone: 'gym' }, { name: 'Cem', attributes: { value_labels: { gym: 'Fitnessstudio' } } })]);
  const rows = presenceRows([away, home, notHome, labelled], () => undefined);
  const zoneOf = (name: string) => rows.find((r) => r.name === name)!.zone;
  expect(zoneOf('Collin')).toBe('Arbeit');
  expect(zoneOf('Anna')).toBe('');
  expect(zoneOf('Ben')).toBe('');
  expect(zoneOf('Cem')).toBe('Fitnessstudio');
});

// ---------------------------------------------------- Registrierung & Editor

test('the new widgets are registered with their bindings and the pickers offer matching capabilities', () => {
  const r = createRegistry();
  registerBuiltins(r);
  expect(r.getWidget('room')!.spec.binding).toBe('area');
  expect(r.getWidget('number')!.spec.binding).toBe('capability');
  expect(r.getWidget('timer')!.spec.binding).toBe('capability');
  expect(r.getWidget('info_timer')!.spec.zone).toBe('subheader');
  expect(r.getWidget('room')!.spec.configSchema).toMatchObject({ properties: { bed_capability_id: { format: 'presence-capability' }, humidity_capability_id: { format: 'humidity-capability' } } });
  const d = dev('Sensor', [cap('p', 'presence', 'binary_sensor', bool(true)), cap('h', 'humidity', 'sensor', { value: 1 })], 'Bad');
  const c = deviceChoices([d]);
  expect(c['presence-capability'].map((x) => x.label)).toEqual(['Bad: Sensor']);
  expect(c['humidity-capability'].map((x) => x.label)).toEqual(['Bad: Sensor']);
});
