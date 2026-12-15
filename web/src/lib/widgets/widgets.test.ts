// @vitest-environment happy-dom
import { beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { writable } from 'svelte/store';
import { locale } from '$lib/i18n';
import type { Capability, Device } from '$lib/devices';
import type { CapState as WsCapState } from '$lib/ws';
import specs from './builtin-specs.json';
import { registerBuiltins } from './builtin';
import { describe as describeState, primaryAction } from './builtin/describe';
import Clock from './builtin/Clock.svelte';
import Light from './builtin/Light.svelte';
import Tile from './builtin/Tile.svelte';
import type { BoundCapability, WidgetProps } from './contract';
import { boundCapabilities, createHost, type HostDeps } from './host';
import { createRegistry, specFromJSON } from './registry';

function cap(over: Partial<Capability> & { reported?: unknown; availability?: string; reason?: string } = {}): Capability {
  const { reported = { on: false }, availability = 'available', reason, ...rest } = over;
  return {
    id: 'c1',
    device_id: 'd1',
    key: 'main',
    name: 'Haupt',
    type: 'switch',
    display_type: 'switch',
    security_relevant: false,
    require_pin: false,
    confirms_state: true,
    attributes: {},
    level: 'control',
    state: {
      availability,
      availability_reason: reason,
      reported,
      reported_at: null,
      desired: null,
      desired_at: null,
      pending: false,
      unconfirmed: false
    },
    commands: ['turn_on', 'turn_off', 'toggle'],
    ...rest
  };
}

function device(id: string, caps: Capability[], area: Device['area'] = null): Device {
  return { id, name: `Gerät ${id}`, area, manufacturer: '', model: '', category: '', is_group: false, capabilities: caps };
}

function deps(over: Partial<HostDeps> = {}): HostDeps & { run: ReturnType<typeof vi.fn>; openDetails: ReturnType<typeof vi.fn> } {
  return {
    states: writable(new Map<string, WsCapState>()),
    state: () => undefined,
    run: vi.fn(async () => 'sent' as const),
    openDetails: vi.fn(),
    history: vi.fn(async () => []),
    ...over
  } as never;
}

beforeEach(() => locale.set('de'));

test('hostRejectsUnboundCapability', async () => {
  const mine = cap({ id: 'mine' });
  const d = deps({ state: (id) => (id === 'mine' ? mine.state : { ...mine.state, reported: { secret: true } }) });
  const host = createHost([{ cap: mine, device: device('d1', [mine]) }], d);

  expect(() => host.state('foreign')).toThrow('not_allowed');
  expect(() => host.subscribe(['mine', 'foreign'], () => {})).toThrow('not_allowed');
  expect(() => host.snapshotUrl('foreign')).toThrow('not_allowed');
  expect(() => host.stream('foreign')).toThrow('not_allowed');
  expect(() => host.openDetails('foreign')).toThrow('not_allowed');
  await expect(host.command('foreign', 'turn_on')).rejects.toThrow('not_allowed');
  await expect(host.history('foreign', '24h')).rejects.toThrow('not_allowed');
  // Nothing was executed or looked up for the foreign id.
  expect(d.run).not.toHaveBeenCalled();
  expect(d.openDetails).not.toHaveBeenCalled();
  expect(d.history).not.toHaveBeenCalled();

  // The bound capability works.
  expect(host.state('mine')).toBe(mine.state);
  await host.command('mine', 'turn_on', { x: 1 });
  expect(d.run).toHaveBeenCalledWith('mine', 'turn_on', { x: 1 });
  host.openDetails('mine');
  expect(d.openDetails).toHaveBeenCalledWith('mine');
});

test('host.stream opens the stream of a bound camera only', () => {
  const camCap = cap({ id: 'cam 1', type: 'camera', display_type: 'camera' });
  const lamp = cap({ id: 'lamp' });
  const opened: string[] = [];
  const handle = { url: 'u', status: 'connecting' as const, attach: () => {}, onStatus: () => () => {}, close: () => {} };
  const host = createHost(
    [
      { cap: camCap, device: device('d1', [camCap]) },
      { cap: lamp, device: device('d2', [lamp]) }
    ],
    deps({ openStream: (url: string) => (opened.push(url), handle) })
  );
  const got = host.stream('cam 1')!;
  expect(got.url).toBe(handle.url);
  expect(got.status).toBe('connecting');
  expect(opened).toEqual([`ws://${location.host}/api/v1/capabilities/cam%201/stream`]);
  expect(host.stream('lamp')).toBeNull(); // no camera
  expect(() => host.stream('foreign')).toThrow('not_allowed');
  expect(opened).toHaveLength(1);
});

test('host.command rejects when the command was not sent (cancelled, refused, failed)', async () => {
  const c = cap();
  const host = createHost([{ cap: c, device: device('d1', [c]) }], deps({ run: vi.fn(async () => 'cancelled' as const) }));
  await expect(host.command('c1', 'turn_on')).rejects.toThrow('cancelled');
});

test('host.subscribe reports new states of its capabilities only, and stops', () => {
  const c = cap();
  const states = writable(new Map<string, WsCapState>());
  const host = createHost([{ cap: c, device: device('d1', [c]) }], deps({ states, state: () => c.state }));
  const cb = vi.fn();
  const off = host.subscribe(['c1'], cb);
  expect(cb).not.toHaveBeenCalled(); // the current value is no new state
  const ws = (id: string): WsCapState => ({ capability_id: id, device_id: 'd1', availability: 'available', reported: {}, desired: null, pending: false });
  states.set(new Map([['other', ws('other')]]));
  expect(cb).not.toHaveBeenCalled();
  states.set(new Map([['c1', ws('c1')]]));
  expect(cb).toHaveBeenCalledWith('c1', c.state);
  off();
  states.set(new Map([['c1', ws('c1')]]));
  expect(cb).toHaveBeenCalledTimes(1);
});

test('host.dispose ends the subscriptions and streams opened through it', () => {
  const c = cap();
  const camCap = cap({ id: 'cam', type: 'camera', display_type: 'camera' });
  const states = writable(new Map<string, WsCapState>());
  const close = vi.fn();
  const handle = { url: 'u', status: 'connecting' as const, attach: () => {}, onStatus: () => () => {}, close };
  const host = createHost(
    [
      { cap: c, device: device('d1', [c]) },
      { cap: camCap, device: device('d2', [camCap]) }
    ],
    deps({ states, state: () => c.state, openStream: () => handle })
  );
  const cb = vi.fn();
  host.subscribe(['c1'], cb);
  host.stream('cam');
  host.dispose();
  expect(close).toHaveBeenCalledTimes(1);
  states.set(new Map([['c1', { capability_id: 'c1', device_id: 'd1', availability: 'available', reported: {}, desired: null, pending: false }]]));
  expect(cb).not.toHaveBeenCalled();
});

test('host: closed stream handles are released, dispose closes only the open ones, once', () => {
  const camCap = cap({ id: 'cam', type: 'camera', display_type: 'camera' });
  const handles: { close: ReturnType<typeof vi.fn> }[] = [];
  const host = createHost(
    [{ cap: camCap, device: device('d1', [camCap]) }],
    deps({
      openStream: () => {
        const h = { url: 'u', status: 'connecting' as const, attach: () => {}, onStatus: () => () => {}, close: vi.fn() };
        handles.push(h);
        return h;
      }
    })
  );
  const opened = Array.from({ length: 50 }, () => host.stream('cam')!);
  opened.slice(0, 49).forEach((h) => h.close());
  opened[0].close(); // twice: still one real close
  host.dispose();
  host.dispose();
  expect(handles.map((h) => h.close.mock.calls.length)).toEqual(Array(50).fill(1));
});

test('Light: the brightness slider snaps back when the command is cancelled, refused or failed', async () => {
  for (const outcome of ['cancelled', 'refused', 'failed'] as const) {
    const c = cap({ type: 'light', display_type: 'light', reported: { on: true, brightness: 40 }, commands: ['turn_on', 'turn_off', 'set_brightness'] });
    const bound: BoundCapability[] = [{ cap: c, device: device('d1', [c]) }];
    const run = vi.fn(async () => outcome);
    const host = createHost(bound, deps({ state: () => c.state, run }));
    const { unmount } = render(Light, { config: {}, bound, size: { w: 2, h: 2 }, formFactor: 'phone', readOnly: false, host });
    const slider = screen.getByRole('slider') as HTMLInputElement;
    expect(slider.value).toBe('40');
    slider.value = '90';
    await fireEvent.change(slider);
    expect(run).toHaveBeenCalledWith('c1', 'set_brightness', { value: 90 });
    await waitFor(() => expect(slider.value).toBe('40'));
    unmount();
  }
});

test('bound capabilities come only from what the viewer may see', () => {
  const a = cap({ id: 'a' });
  const b = cap({ id: 'b' });
  const hidden = cap({ id: 'h', level: 'none' });
  const kitchen = { id: 'k', name: 'Küche', position: 0 };
  const devs = [device('d1', [a, hidden], kitchen), device('d2', [b])];
  expect(boundCapabilities({ capability_id: 'b' }, devs).map((x) => x.cap.id)).toEqual(['b']);
  expect(boundCapabilities({ capability_id: 'not-visible' }, devs)).toEqual([]);
  expect(boundCapabilities({ device_id: 'd1' }, devs).map((x) => x.cap.id)).toEqual(['a']);
  expect(boundCapabilities({ area_id: 'k' }, devs).map((x) => x.cap.id)).toEqual(['a']);
  expect(boundCapabilities({}, devs)).toEqual([]);
});

test('registry lists widgets sorted by title and filters by display type', () => {
  const r = createRegistry();
  const C = Tile as never;
  const s = (type: string, de: string, en: string, displayTypes?: string[]) =>
    specFromJSON(
      {
        type,
        binding: 'capability',
        ...(displayTypes ? { display_types: displayTypes } : {}),
        sizes: { min: { w: 1, h: 1 }, max: { w: 2, h: 2 }, default: { phone: { w: 1, h: 1 }, tablet: { w: 1, h: 1 }, desktop: { w: 1, h: 1 } } }
      },
      { de, en },
      'mdi:shape'
    );
  r.registerBuiltin(s('z', 'Zähler', 'Counter'), C);
  r.registerBuiltin(s('a', 'Uhr', 'Clock'), C);
  r.registerBuiltin(s('l', 'Licht', 'Light', ['light']), C);
  r.registerBuiltin(s('o', 'Ärger', 'Annoyance', ['lock']), C);

  expect(r.listWidgets().map((w) => w.spec.type)).toEqual(['o', 'l', 'a', 'z']); // Ärger, Licht, Uhr, Zähler
  locale.set('en');
  expect(r.listWidgets().map((w) => w.spec.type)).toEqual(['o', 'a', 'z', 'l']); // Annoyance, Clock, Counter, Light
  expect(r.listWidgets({ displayType: 'light' }).map((w) => w.spec.type)).toEqual(['a', 'z', 'l']);
  expect(r.getWidget('l')?.spec.displayTypes).toEqual(['light']);
  expect(r.getWidget('nope')).toBeUndefined();
});

test('built-ins take sizes and bindings from builtin-specs.json', () => {
  const r = createRegistry();
  registerBuiltins(r);
  for (const type of ['tile', 'light', 'climate', 'cover', 'lock', 'media', 'value', 'group', 'text', 'clock', 'spacer', 'task_list', 'chore_week']) {
    const j = specs.find((x) => x.type === type)!;
    const w = r.getWidget(type);
    expect(w, type).toBeDefined();
    expect(w!.spec.binding).toBe(j.binding);
    expect(w!.spec.sizes.min).toEqual(j.sizes.min);
    expect(w!.spec.sizes.max).toEqual(j.sizes.max);
    expect(w!.spec.sizes.default).toEqual(j.sizes.default);
    expect(w!.spec.title.de && w!.spec.title.en).toBeTruthy();
  }
});

test('text values are translated where known, else shown as they are', () => {
  const tr = (k: string) => ({ 'state_values.moderate': 'mäßig', 'state_values.low': 'leise' })[k] ?? k;
  const aq = cap({ type: 'sensor', display_type: 'generic', reported: { value: 'moderate' } });
  expect(describeState(aq, aq.state, tr).text).toBe('mäßig');
  const raw = cap({ type: 'sensor', display_type: 'generic', reported: { value: 'eco' } });
  expect(describeState(raw, raw.state, tr).text).toBe('eco');
  const vol = cap({ type: 'select', display_type: 'generic', reported: { option: 'low' } });
  expect(describeState(vol, vol.state, tr).text).toBe('leise');
});

test('the value_labels of a plugin win for text values and select options; the raw value stays', () => {
  const tr = (k: string) => ({ 'state_values.medium': 'mittel' })[k] ?? k;
  const bowl = cap({ type: 'sensor', display_type: 'generic', attributes: { value_labels: { DOUBLE_BOWL: 'Doppelnapf' } }, reported: { value: 'DOUBLE_BOWL' } });
  expect(describeState(bowl, bowl.state, tr).text).toBe('Doppelnapf');
  expect(bowl.state.reported).toEqual({ value: 'DOUBLE_BOWL' });
  // Without a label for the value: the known translation, then the raw value.
  const sens = cap({ type: 'sensor', display_type: 'generic', attributes: { value_labels: { HIGH: 'hoch' } }, reported: { value: 'medium' } });
  expect(describeState(sens, sens.state, tr).text).toBe('mittel');
  const mode = cap({ type: 'select', display_type: 'generic', attributes: { value_labels: { last: 'Wie zuvor', bad: 3 } }, reported: { option: 'last' } });
  expect(describeState(mode, mode.state, tr).text).toBe('Wie zuvor');
  const odd = cap({ type: 'select', display_type: 'generic', attributes: { value_labels: ['x'] }, reported: { option: 'bad' } });
  expect(describeState(odd, odd.state, tr).text).toBe('bad');
});

test('a timestamp sensor shows date and time in the viewer zone and language, not the raw RFC 3339 text', () => {
  locale.set('de');
  const tr = (k: string) => k;
  const at = cap({ type: 'sensor', display_type: 'timestamp', reported: { value: '2026-12-01T23:00:00Z' } });
  const want = new Intl.DateTimeFormat('de', { dateStyle: 'medium', timeStyle: 'short' }).format(new Date('2026-12-01T23:00:00Z'));
  expect(describeState(at, at.state, tr).text).toBe(want);
  expect(describeState(at, at.state, tr).text).not.toContain('T23');
  const ms = cap({ type: 'sensor', display_type: 'timestamp', reported: { value: Date.UTC(2026, 11, 1, 23) } });
  expect(describeState(ms, ms.state, tr).text).toBe(want);
  const bad = cap({ type: 'sensor', display_type: 'timestamp', reported: { value: 'bald' } });
  expect(describeState(bad, bad.state, tr).text).toBe('bald');
});

test('battery text: level, voltage and the replace hint', () => {
  const tr = (k: string) => ({ 'health.replace_battery': 'tauschen' })[k] ?? k;
  const bat = cap({ type: 'sensor', display_type: 'battery', attributes: { unit: '%' }, reported: { value: 80, voltage: 2.95, replace: true } });
  expect(describeState(bat, bat.state, tr).text).toBe('80 % · 2,95 V · tauschen');
  const plain = cap({ type: 'sensor', display_type: 'battery', attributes: { unit: '%' }, reported: { value: 80 } });
  expect(describeState(plain, plain.state, tr).text).toBe('80 %');
});

test('state text: "An · 60 %", cover position, unavailable reason, groups', () => {
  const tr = (k: string, p?: Record<string, string | number>) =>
    ({ 'state.on': 'an', 'state.off': 'aus', 'tile.open_percent': `${p?.percent} % offen`, 'controls.group_count': `${p?.on} von ${p?.total} an` })[k] ?? k;
  const light = cap({ type: 'light', reported: { on: true, brightness: 60 } });
  expect(describeState(light, light.state, tr)).toEqual({ text: 'An · 60 %', active: true });
  const off = cap({ type: 'light', reported: { on: false, brightness: 60 } });
  expect(describeState(off, off.state, tr)).toEqual({ text: 'Aus', active: false });
  const cover = cap({ type: 'cover', reported: { position: 40 } });
  expect(describeState(cover, cover.state, tr)).toEqual({ text: '40 % offen', active: true });
  const group = cap({ reported: { on: true, on_count: 3, member_count: 5 } });
  expect(describeState(group, group.state, tr, true)).toEqual({ text: '3 von 5 an', active: true });
  expect(primaryAction(group, group.state, true)).toEqual({ name: 'turn_off' });
  expect(primaryAction(cap({ type: 'lock', reported: { locked: true }, commands: ['lock', 'unlock'] }), cap({ reported: { locked: true } }).state)).toEqual({ name: 'unlock' });
  // Only commands the server offers.
  const noCmd = cap({ commands: [] });
  expect(primaryAction(noCmd, noCmd.state)).toBeNull();
});

function tileProps(c: Capability, over: Partial<WidgetProps> = {}): WidgetProps {
  const bound: BoundCapability[] = [{ cap: c, device: device('d1', [c]) }];
  return {
    config: {},
    bound,
    size: { w: 2, h: 1 },
    formFactor: 'phone',
    readOnly: false,
    host: createHost(bound, deps({ state: () => c.state })),
    ...over
  };
}

test('Tile shows the state as text and marks "on" independent of colour', () => {
  const on = cap({ type: 'light', display_type: 'light', reported: { on: true, brightness: 60 } });
  const { unmount } = render(Tile, tileProps(on));
  const face = screen.getByRole('button', { pressed: true });
  // number and unit are glued with a no-break space so the line never wraps between them
  expect(face.textContent?.replace(/\u00a0/g, ' ')).toContain('An · 60 %');
  expect(face.closest('[data-active]')?.getAttribute('data-active')).toBe('true');
  unmount();

  const off = cap({ type: 'light', display_type: 'light', reported: { on: false } });
  render(Tile, tileProps(off));
  const f2 = screen.getByRole('button', { pressed: false });
  expect(f2.textContent).toContain('Aus');
  expect(f2.closest('[data-active]')?.getAttribute('data-active')).toBe('false');
});

test('Tile: unavailable shows symbol, text and the reason; a tap opens the details instead of switching', () => {
  const c = cap({ availability: 'unavailable', reason: 'left_network' });
  const d = deps({ state: () => c.state });
  const bound: BoundCapability[] = [{ cap: c, device: device('d1', [c]) }];
  render(Tile, tileProps(c, { host: createHost(bound, d) }));
  expect(screen.getByTestId('tile-state').textContent).toContain('Nicht verfügbar · Gerät hat das Netz verlassen');
  const face = screen.getByRole('button', { name: /^Gerät d1/ });
  expect(face.getAttribute('aria-pressed')).toBeNull();
  face.click();
  expect(d.run).not.toHaveBeenCalled();
  expect(d.openDetails).toHaveBeenCalledWith('c1');
});

test('Tile: a tap runs the primary action through the host', () => {
  const c = cap({ reported: { on: false } });
  const d = deps({ state: () => c.state });
  const bound: BoundCapability[] = [{ cap: c, device: device('d1', [c]) }];
  render(Tile, tileProps(c, { host: createHost(bound, d) }));
  screen.getByRole('button', { pressed: false }).click();
  expect(d.run).toHaveBeenCalledWith('c1', 'turn_on', {});
});

test('Tile: pending shows a labelled spinner, the state text stays', () => {
  const c = cap({ reported: { on: true } });
  render(Tile, tileProps(c, { host: createHost([{ cap: c, device: device('d1', [c]) }], deps({ state: () => ({ ...c.state, pending: true }) })) }));
  expect(screen.getByRole('img', { name: 'Wird geschaltet …' })).toBeTruthy();
  expect(screen.getByTestId('tile-state').textContent).toContain('An');
});

test('Clock renders the time and moves on at the full minute without an update loop', async () => {
  vi.useFakeTimers();
  try {
    vi.setSystemTime(new Date(2026, 10, 24, 9, 41, 30));
    const host = createHost([], deps());
    const { container, unmount } = render(Clock, { config: {}, bound: [], size: { w: 2, h: 1 }, formFactor: 'phone', readOnly: false, host });
    const time = container.querySelector('time');
    expect(time).toBeTruthy();
    const first = time!.getAttribute('datetime');
    expect(first).toBe(new Date(2026, 10, 24, 9, 41, 30).toISOString());
    await vi.advanceTimersByTimeAsync(31_000);
    expect(new Date(time!.getAttribute('datetime')!).getMinutes()).toBe(42);
    unmount();
  } finally {
    vi.useRealTimers();
  }
});

test('tileName: the widget name wins, else device (plus capability when it has a twin)', async () => {
  const { tileName } = await import('./builtin/describe');
  const zone1 = { id: 'o1', name: 'Occupancy 1', display_type: 'motion' } as never;
  const sensor = { name: 'Küchen AW Sensor', capabilities: [zone1, { id: 'o2', display_type: 'motion' }, { id: 'l', display_type: 'illuminance' }] };
  expect(tileName({ cap: zone1, device: sensor })).toBe('Küchen AW Sensor · Occupancy 1');
  expect(tileName({ cap: zone1, device: sensor }, { name: '  Bewegung Tür  ' })).toBe('Bewegung Tür');
  expect(tileName({ cap: zone1, device: sensor }, { name: '   ' })).toBe('Küchen AW Sensor · Occupancy 1');
  const contact = { id: 'c', name: 'Contact', display_type: 'door' } as never;
  expect(tileName({ cap: contact, device: { name: 'Kühlschrank', capabilities: [contact, { id: 'b', display_type: 'battery' }] } })).toBe('Kühlschrank');
});
