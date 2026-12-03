// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';
import { tick } from 'svelte';
import { writable } from 'svelte/store';
import type { Capability, Device } from '$lib/devices';
import { locale } from '$lib/i18n';
import type { CapState as WsCapState } from '$lib/ws';
import { registerBuiltins } from './builtin';
import Camera from './builtin/Camera.svelte';
import Media from './builtin/Media.svelte';
import MediaRemote from './builtin/MediaRemote.svelte';
import Printer from './builtin/Printer.svelte';
import type { BoundCapability, WidgetProps } from './contract';
import { createHost, type HostDeps } from './host';
import { createRegistry } from './registry';

const PNG = 'data:image/png;base64,iVBORw0KGgo=';

function mkCap(key: string, type: string, reported: unknown, over: Partial<Capability> = {}): Capability {
  return {
    id: `c-${key}`,
    device_id: 'd1',
    key,
    name: key,
    type,
    display_type: type,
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

function setup(caps: Capability[], p: Partial<WidgetProps> = {}, model = '') {
  const device: Device = { id: 'd1', name: 'Gerät', area: null, manufacturer: '', model, category: '', is_group: false, capabilities: caps };
  const bound: BoundCapability[] = caps.map((cap) => ({ cap, device }));
  const run = vi.fn(async () => 'sent' as const);
  const deps = {
    states: writable(new Map<string, WsCapState>()),
    state: (id: string) => caps.find((c) => c.id === id)?.state,
    run,
    openDetails: vi.fn(),
    openStream: () => null,
    ...({} as Partial<HostDeps>)
  } as HostDeps;
  const props: WidgetProps = { config: {}, bound, size: { w: 4, h: 3 }, formFactor: 'phone', readOnly: false, host: createHost(bound, deps), ...p };
  return { props, run };
}

beforeEach(() => locale.set('de'));
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

// ---- Media (Spotify) ----

const spotify = (reported: Record<string, unknown> = {}, over: Partial<Capability> = {}) =>
  mkCap('player', 'media_player', { on: true, playing: true, volume: 40, shuffle: false, repeat: 'off', source: 'Küche', media_title: 'Titel', media_artist: 'Band', media_album: 'Album', media_image_url: PNG, position: 30, duration: 200, ...reported }, {
    commands: ['turn_on', 'turn_off', 'play', 'pause', 'next', 'previous', 'set_volume', 'shuffle', 'repeat', 'select_source', 'play_media', 'mute'],
    attributes: { source_list: ['Küche', 'Bad'], media_list: [{ id: 'pl1', name: 'Mix', kind: 'playlist' }] },
    ...over
  });

test('Media large: cover, texts, progress, buttons and pickers; compact size keeps the tile', () => {
  const { props } = setup([spotify()]);
  render(Media, props);
  expect(screen.getByTestId('media-card')).toBeTruthy();
  expect(screen.getByAltText('Titelbild').getAttribute('src')).toBe(PNG);
  for (const t of ['Titel', 'Band', 'Album']) expect(screen.getByText(t)).toBeTruthy();
  expect(screen.getByRole('progressbar', { hidden: true }) ?? screen.getByLabelText('Wiedergabeposition')).toBeTruthy();
  expect(screen.getByText('0:30')).toBeTruthy();
  expect(screen.getByText('3:20')).toBeTruthy();
  expect(screen.getByLabelText('Pause')).toBeTruthy();
  expect(screen.getByLabelText('Gerät')).toBeTruthy();
  expect(screen.getByLabelText('Playlist')).toBeTruthy();
});

test('Media compact (two rows) is still the tile with transport buttons', () => {
  const { props } = setup([spotify()], { size: { w: 4, h: 2 } });
  render(Media, props);
  expect(screen.queryByTestId('media-card')).toBeNull();
  expect(screen.getByLabelText('Weiter')).toBeTruthy();
});

test('Media large sends commands with their arguments', async () => {
  const { props, run } = setup([spotify()]);
  render(Media, props);
  await fireEvent.click(screen.getByLabelText('Pause'));
  await fireEvent.click(screen.getByLabelText('Weiter'));
  await fireEvent.click(screen.getByLabelText('Zufall'));
  await fireEvent.click(screen.getByLabelText('Wiederholen: Aus'));
  await fireEvent.click(screen.getByLabelText('Stummschalten'));
  const vol = screen.getByLabelText('Lautstärke') as HTMLInputElement;
  await fireEvent.change(vol, { target: { value: '70' } });
  const [dev, pl] = [screen.getByLabelText('Gerät') as HTMLSelectElement, screen.getByLabelText('Playlist') as HTMLSelectElement];
  await fireEvent.change(dev, { target: { value: 'Bad' } });
  await fireEvent.change(pl, { target: { value: 'pl1' } });
  const calls = run.mock.calls.map((c) => c.slice(0, 3));
  expect(calls).toContainEqual(['c-player', 'pause', {}]);
  expect(calls).toContainEqual(['c-player', 'next', {}]);
  expect(calls).toContainEqual(['c-player', 'shuffle', { shuffle: true }]);
  expect(calls).toContainEqual(['c-player', 'repeat', { mode: 'all' }]);
  expect(calls).toContainEqual(['c-player', 'mute', { muted: true }]);
  expect(calls).toContainEqual(['c-player', 'set_volume', { value: 70 }]);
  expect(calls).toContainEqual(['c-player', 'select_source', { source: 'Bad' }]);
  expect(calls).toContainEqual(['c-player', 'play_media', { id: 'pl1', kind: 'playlist' }]);
});

test('Media large offers only what the player supports and shows no foreign cover', () => {
  const c = spotify({ media_image_url: 'http://evil/x.png', media_album: undefined }, { commands: ['play', 'pause'], attributes: {} });
  const { props } = setup([c]);
  render(Media, props);
  expect(screen.queryByLabelText('Zufall')).toBeNull();
  expect(screen.queryByLabelText('Lautstärke')).toBeNull();
  expect(screen.queryByLabelText('Gerät')).toBeNull();
  expect(screen.queryByLabelText('Playlist')).toBeNull();
  expect(screen.queryByAltText('Titelbild')).toBeNull();
});

test('Media large: the progress ticks locally while playing and stands still when paused', async () => {
  vi.useFakeTimers();
  const { props } = setup([spotify()]);
  render(Media, props);
  expect(screen.getByTestId('position').textContent).toBe('0:30');
  await vi.advanceTimersByTimeAsync(5000);
  expect(screen.getByTestId('position').textContent).toBe('0:35');

  vi.useRealTimers();
  const paused = setup([spotify({ playing: false })]);
  const { container } = render(Media, paused.props);
  expect(container.querySelectorAll('[data-testid="position"]')[0].textContent).toBe('0:30');
});

test('Media large: empty, off, offline and read-only states, English', async () => {
  const empty = setup([spotify({ media_title: undefined, media_artist: undefined, media_album: undefined, media_image_url: undefined, position: undefined, duration: undefined })]);
  const r1 = render(Media, empty.props);
  expect(screen.getByText('Keine Wiedergabe')).toBeTruthy();
  r1.unmount();

  const off = spotify({ on: false });
  const r2 = render(Media, setup([off]).props);
  expect(screen.getByText('aus')).toBeTruthy();
  r2.unmount();

  const dead = spotify();
  dead.state = { ...dead.state, availability: 'unavailable' };
  const r3 = render(Media, setup([dead]).props);
  expect((screen.getByLabelText('Pause') as HTMLButtonElement).disabled).toBe(true);
  r3.unmount();

  const ro = setup([spotify()], { readOnly: true });
  const r4 = render(Media, ro.props);
  expect((screen.getByLabelText('Pause') as HTMLButtonElement).disabled).toBe(true);
  r4.unmount();

  locale.set('en');
  render(Media, setup([spotify()]).props);
  expect(screen.getByLabelText('Shuffle')).toBeTruthy();
  expect(screen.getByLabelText('Device')).toBeTruthy();
});

// ---- Apple TV remote ----

const KEYS = ['up', 'down', 'left', 'right', 'select', 'menu', 'home', 'play_pause', 'volume_up', 'volume_down'];
const appleTV = (over: Partial<Capability> = {}) =>
  mkCap('player', 'media_player', { on: true, source: 'com.netflix' }, {
    commands: ['turn_on', 'turn_off', 'play', 'pause', 'send_key', 'play_media'],
    attributes: { supported_commands: ['send_key', 'play_media'], keys: KEYS, media_list: [{ id: 'com.netflix', name: 'Netflix', kind: 'app' }, { id: 'com.apple.TV', name: 'TV', kind: 'app' }] },
    ...over
  });

test('MediaRemote shows the d-pad and sends send_key', async () => {
  const { props, run } = setup([appleTV()]);
  const { container } = render(MediaRemote, props);
  for (const k of KEYS) expect(container.querySelector(`[data-key="${k}"]`), k).not.toBeNull();
  expect(container.querySelector('[data-key="back"]')).toBeNull(); // not declared by the device
  await fireEvent.click(container.querySelector('[data-key="up"]')!);
  await fireEvent.click(container.querySelector('[data-key="select"]')!);
  await fireEvent.click(container.querySelector('[data-key="volume_up"]')!);
  const calls = run.mock.calls.map((c) => c.slice(0, 3));
  expect(calls).toEqual([
    ['c-player', 'send_key', { key: 'up' }],
    ['c-player', 'send_key', { key: 'select' }],
    ['c-player', 'send_key', { key: 'volume_up' }]
  ]);
});

test('MediaRemote starts an app from media_list with play_media', async () => {
  const { props, run } = setup([appleTV()]);
  render(MediaRemote, props);
  const sel = screen.getByLabelText('App starten') as HTMLSelectElement;
  expect([...sel.options].map((o) => o.value)).toEqual(['', 'com.netflix', 'com.apple.TV']);
  await fireEvent.change(sel, { target: { value: 'com.apple.TV' } });
  expect(run.mock.calls[0].slice(0, 3)).toEqual(['c-player', 'play_media', { id: 'com.apple.TV', kind: 'app' }]);
});

test('MediaRemote without send_key, offline and read-only', () => {
  const none = setup([appleTV({ commands: ['turn_on'], attributes: {} })]);
  const r1 = render(MediaRemote, none.props);
  expect(screen.getByText('Dieses Gerät bietet keine Tasten.')).toBeTruthy();
  r1.unmount();

  const dead = appleTV();
  dead.state = { ...dead.state, availability: 'unavailable' };
  const r2 = render(MediaRemote, setup([dead]).props);
  expect(screen.getByRole('status').textContent).toContain('Nicht verfügbar');
  expect((r2.container.querySelector('[data-key="up"]') as HTMLButtonElement).disabled).toBe(true);
  r2.unmount();

  const r3 = render(MediaRemote, setup([appleTV()], { readOnly: true }).props);
  expect((r3.container.querySelector('[data-key="up"]') as HTMLButtonElement).disabled).toBe(true);
  r3.unmount();

  locale.set('en');
  render(MediaRemote, setup([appleTV()]).props);
  expect(screen.getByLabelText('Start app')).toBeTruthy();
  expect(screen.getByLabelText('Up')).toBeTruthy();
});

// ---- Printer (Bambu Lab capability keys) ----

const sensor = (key: string, value: unknown, over: Partial<Capability> = {}) => mkCap(key, 'sensor', { value }, { level: 'view', ...over });

function printerCaps(over: { state?: string; skip?: string[] } = {}): Capability[] {
  const labels = { idle: 'Bereit', running: 'Druckt', pause: 'Pausiert', finish: 'Fertig', failed: 'Fehlgeschlagen' };
  const all = [
    mkCap('online', 'binary_sensor', { on: true }, { level: 'view' }),
    sensor('state', over.state ?? 'running', { attributes: { value_labels: labels } }),
    sensor('progress', 42),
    sensor('remaining', 80),
    sensor('layer', 12),
    sensor('total_layers', 120),
    sensor('file', 'benchy.3mf'),
    sensor('nozzle', 215),
    sensor('nozzle_target', 220),
    sensor('bed', 60),
    sensor('bed_target', 60),
    mkCap('light', 'switch', { on: false }, { commands: ['turn_on', 'turn_off', 'toggle'] }),
    mkCap('pause', 'button', {}, { commands: ['press'] }),
    mkCap('resume', 'button', {}, { commands: ['press'] }),
    mkCap('stop', 'button', {}, { commands: ['press'] }),
    mkCap('speed', 'select', { option: '2' }, { commands: ['select_option'], attributes: { options: ['1', '2', '3', '4'], value_labels: { '1': 'Leise', '2': 'Standard', '3': 'Sport', '4': 'Ludicrous' } } })
  ];
  return all.filter((c) => !over.skip?.includes(c.key));
}

test('Printer shows model, status, progress, remaining time, layer, temperatures and file', () => {
  const { props } = setup(printerCaps(), {}, 'X1 Carbon');
  render(Printer, props);
  expect(screen.getByText('X1 Carbon')).toBeTruthy();
  expect(screen.getByTestId('status').textContent).toBe('Druckt');
  expect(screen.getByLabelText('Fortschritt: 42 %')).toBeTruthy();
  expect(screen.getByTestId('remaining').textContent).toBe('noch 1 Std. 20 Min.');
  expect(screen.getByTestId('layer').textContent?.trim()).toBe('Schicht 12 von 120');
  expect(screen.getByText('215 °C / 220 °C')).toBeTruthy();
  expect(screen.getByText('60 °C / 60 °C')).toBeTruthy();
  expect(screen.getByText('benchy.3mf')).toBeTruthy();
});

test('Printer controls: light, pause (resume hidden while printing), speed; stop asks first', async () => {
  const { props, run } = setup(printerCaps());
  const { container } = render(Printer, props);
  expect(container.querySelector('[data-action="resume"]')).toBeNull();
  await fireEvent.click(screen.getByRole('button', { name: 'Licht' }));
  await fireEvent.click(container.querySelector('[data-action="pause"]')!);
  await fireEvent.change(screen.getByLabelText('Geschwindigkeit'), { target: { value: '3' } });
  expect(run.mock.calls.map((c) => c.slice(0, 3))).toEqual([
    ['c-light', 'turn_on', {}],
    ['c-pause', 'press', {}],
    ['c-speed', 'select_option', { option: '3' }]
  ]);

  run.mockClear();
  await fireEvent.click(container.querySelector('[data-action="stop"]')!);
  expect(run).not.toHaveBeenCalled();
  expect(screen.getByText('Druck stoppen?')).toBeTruthy();
  await fireEvent.click(screen.getByRole('button', { name: 'Abbrechen' }));
  expect(run).not.toHaveBeenCalled();
  expect(screen.queryByText('Druck stoppen?')).toBeNull();
  await fireEvent.click(container.querySelector('[data-action="stop"]')!);
  await fireEvent.click(screen.getByTestId('confirm-stop'));
  expect(run.mock.calls.map((c) => c.slice(0, 3))).toEqual([['c-stop', 'press', {}]]);
});

test('Printer paused offers resume instead of pause', () => {
  const { props } = setup(printerCaps({ state: 'pause' }));
  const { container } = render(Printer, props);
  expect(screen.getByTestId('status').textContent).toBe('Pausiert');
  expect(container.querySelector('[data-action="pause"]')).toBeNull();
  expect(container.querySelector('[data-action="resume"]')).not.toBeNull();
});

test('Printer idle shows no remaining time and no stop/pause; degrades with missing capabilities', () => {
  const idle = setup(printerCaps({ state: 'idle' }));
  const r1 = render(Printer, idle.props);
  expect(screen.queryByTestId('remaining')).toBeNull();
  expect(r1.container.querySelector('[data-action="stop"]')).toBeNull();
  expect(r1.container.querySelector('[data-action="pause"]')).toBeNull();
  r1.unmount();

  const lean = setup(printerCaps({ skip: ['online', 'progress', 'remaining', 'layer', 'total_layers', 'file', 'bed', 'bed_target', 'light', 'speed', 'pause', 'resume', 'stop'] }));
  const r2 = render(Printer, lean.props);
  expect(screen.getByText('215 °C / 220 °C')).toBeTruthy();
  expect(screen.queryByLabelText(/Fortschritt/)).toBeNull();
  expect(screen.queryByRole('button')).toBeNull();
  r2.unmount();
});

test('Printer offline: says so and offers no controls; read-only too', () => {
  const caps = printerCaps();
  caps[0].state = { ...caps[0].state, reported: { on: false } };
  const off = setup(caps);
  const r1 = render(Printer, off.props);
  expect(screen.getByTestId('status').textContent).toBe('Offline');
  expect(screen.getByText('Der Drucker ist nicht erreichbar.')).toBeTruthy();
  expect(r1.container.querySelectorAll('button').length).toBe(0);
  r1.unmount();

  const ro = setup(printerCaps(), { readOnly: true });
  const r2 = render(Printer, ro.props);
  expect(r2.container.querySelectorAll('button').length).toBe(0);
  r2.unmount();

  locale.set('en');
  render(Printer, setup(printerCaps()).props);
  expect(screen.getByText('1 h 20 min left')).toBeTruthy();
  expect(screen.getByRole('button', { name: 'Light' })).toBeTruthy();
});

test('Printer failed print shows the error', () => {
  const caps = printerCaps({ state: 'failed' });
  caps.push(sensor('error', 'HMS_0300', { attributes: { value_labels: { HMS_0300: 'Filament leer' } } }));
  render(Printer, setup(caps).props);
  expect(screen.getByRole('alert').textContent).toBe('Filament leer');
});

// ---- Camera live view ----

class FakeIO {
  static last: FakeIO;
  constructor(public cb: (e: { isIntersecting: boolean }[]) => void) {
    FakeIO.last = this;
  }
  observe() {}
  disconnect() {}
  show(v: boolean) {
    this.cb([{ isIntersecting: v }]);
  }
}

function liveStream() {
  let status: 'connecting' | 'video' = 'connecting';
  const cbs: ((s: 'connecting' | 'video') => void)[] = [];
  return {
    url: 'ws://x',
    get status() {
      return status;
    },
    attach: vi.fn(),
    onStatus: (cb: (s: 'connecting' | 'video') => void) => (cbs.push(cb), () => {}),
    close: vi.fn(),
    set(s: 'video') {
      status = s;
      cbs.forEach((cb) => cb(s));
    }
  };
}

test('Camera live: mute toggle appears with video, starts muted; fullscreen button requests fullscreen', async () => {
  vi.stubGlobal('IntersectionObserver', FakeIO);
  Object.defineProperty(document, 'fullscreenEnabled', { configurable: true, value: true });
  const stream = liveStream();
  const cam = mkCap('cam', 'camera', {}, { level: 'view' });
  const { props } = setup([cam]);
  const host = { ...props.host, stream: () => stream as never };
  const { container } = render(Camera, { ...props, host });
  FakeIO.last.show(true);
  await tick();
  expect(screen.queryByLabelText('Ton an')).toBeNull(); // no video yet
  stream.set('video');
  await tick();
  const video = container.querySelector('video')!;
  expect(video.muted).toBe(true);
  await fireEvent.click(screen.getByLabelText('Ton an'));
  expect(video.muted).toBe(false);
  expect(screen.getByLabelText('Stummschalten')).toBeTruthy();

  const root = container.querySelector('.camera') as HTMLElement;
  const req = vi.fn(async () => {});
  root.requestFullscreen = req;
  await fireEvent.click(screen.getByLabelText('Vollbild'));
  expect(req).toHaveBeenCalled();
});

test('Camera offline: no tools, no stream, says unavailable', async () => {
  vi.stubGlobal('IntersectionObserver', FakeIO);
  const cam = mkCap('cam', 'camera', {}, { level: 'view' });
  cam.state = { ...cam.state, availability: 'unavailable' };
  const openStream = vi.fn();
  const { props } = setup([cam]);
  render(Camera, { ...props, host: { ...props.host, stream: openStream as never } });
  FakeIO.last.show(true);
  await tick();
  expect(screen.getByRole('status').textContent).toContain('Nicht verfügbar');
  expect(screen.queryByLabelText('Vollbild')).toBeNull();
  expect(openStream).not.toHaveBeenCalled();
});

// ---- Registration ----

test('media_remote and printer are registered with sizes and bindings from the shared spec', () => {
  const r = createRegistry();
  registerBuiltins(r);
  expect(r.getWidget('media_remote')?.spec.binding).toBe('capability');
  expect(r.getWidget('media_remote')?.spec.displayTypes).toEqual(['media_player']);
  expect(r.getWidget('printer')?.spec.binding).toBe('device');
  expect(r.listWidgets({ displayType: 'media_player' }).map((w) => w.spec.type)).toContain('media_remote');
  expect(r.listWidgets({ displayType: 'media_player' }).map((w) => w.spec.type)).not.toContain('printer');
});
