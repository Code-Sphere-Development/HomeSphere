// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import type { AdminCapability } from '$lib/admin/types';
import type { Capability } from '$lib/devices';
import CapabilityParts from './CapabilityParts.svelte';
import MediaPlayerControl from '../controls/MediaPlayerControl.svelte';

const admin: AdminCapability = {
  id: 'm1',
  device_id: 'd1',
  key: 'player',
  name: 'Wiedergabe',
  type: 'media_player',
  display_override: '',
  display_type: 'media_player',
  security_relevant: false,
  confirms_state: true,
  require_pin: false,
  expected_offline: false,
  offline_windows: [],
  stale_after_seconds: null,
  position: 0,
  availability: 'available'
};

const LONG = 'Sehr lange Playlist '.repeat(8).trim();
const ATTRS = {
  source_list: ['Überall', 'Küche'],
  media_list: [
    { id: 'p1', name: 'Mix', kind: 'playlist' },
    { id: 'p2', name: LONG, kind: '' }
  ],
  keys: ['up', 'down', 'left', 'right', 'select', 'netflix']
};
const ALL = ['turn_on', 'turn_off', 'previous', 'play', 'pause', 'next', 'shuffle', 'repeat', 'mute', 'set_volume', 'select_source', 'play_media', 'send_key'];
const FULL = {
  on: true,
  playing: true,
  volume: 64,
  muted: false,
  shuffle: false,
  repeat: 'all',
  source: 'Überall',
  media_title: 'I Like',
  media_artist: 'LUNAX',
  position: 52,
  duration: 151
};

function view(commands: string[], reported: unknown, attributes: Record<string, unknown> = ATTRS, availability = 'available'): Capability {
  return {
    id: 'm1',
    device_id: 'd1',
    key: 'player',
    name: 'Wiedergabe',
    type: 'media_player',
    display_type: 'media_player',
    security_relevant: false,
    require_pin: false,
    confirms_state: true,
    attributes,
    level: 'control',
    state: { availability, reported, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false },
    commands
  } as Capability;
}

let fetchMock: ReturnType<typeof vi.fn>;
const sent = () => fetchMock.mock.calls.map((c) => JSON.parse((c[1] as RequestInit).body as string));
const partsOf = (container: HTMLElement) => [...container.querySelectorAll('.cap-row')].map((r) => r.getAttribute('data-part'));

beforeEach(() => {
  locale.set('de');
  fetchMock = vi.fn(
    async () => new Response(JSON.stringify({ pending: true, skipped: [] }), { status: 200, headers: { 'Content-Type': 'application/json' } })
  );
  vi.stubGlobal('fetch', fetchMock);
});
afterEach(() => vi.unstubAllGlobals());

function mount(v: Capability | undefined, extra: Record<string, unknown> = {}) {
  const onsettings = vi.fn();
  const onstats = vi.fn();
  const r = render(CapabilityParts, { props: { cap: admin, view: v, onsettings, onstats, ...extra } });
  return { ...r, onsettings, onstats };
}

test('one row per part in the sketch order, named in german', () => {
  const { container } = mount(view(ALL, FULL));
  expect(partsOf(container)).toEqual(['power', 'now', 'transport', 'shuffle', 'repeat', 'mute', 'volume', 'source', 'media', 'remote']);
  expect([...container.querySelectorAll('.cap-row')].map((r) => r.getAttribute('aria-label'))).toEqual([
    'An/Aus',
    'Läuft gerade',
    'Steuerung',
    'Zufall',
    'Wiederholen',
    'Stummschalten',
    'Lautstärke',
    'Quelle',
    'Playlist',
    'Fernbedienung'
  ]);
});

test('english names for the new rows', () => {
  locale.set('en');
  const { container } = mount(view(ALL, FULL));
  const names = [...container.querySelectorAll('.cap-row')].map((r) => r.getAttribute('aria-label'));
  expect(names).toContain('Now playing');
  expect(names).toContain('Controls');
  expect(names).toContain('Remote control');
});

test('now playing shows title and artist in one line, progress and time', () => {
  const { container } = mount(view(ALL, FULL));
  const row = container.querySelector('[data-part="now"]') as HTMLElement;
  expect(within(row).getByText('I Like · LUNAX')).toBeTruthy();
  expect(within(row).getByText('0:52 / 2:31')).toBeTruthy();
  expect(row.querySelector('progress')).not.toBeNull();
});

test('now playing without media info shows a dash', () => {
  const { container } = mount(view(['play'], { on: true }));
  expect(within(container.querySelector('[data-part="now"]') as HTMLElement).getByText('–')).toBeTruthy();
});

test('the power row says playing or paused', () => {
  const { container } = mount(view(ALL, FULL));
  expect(within(container.querySelector('[data-part="power"]') as HTMLElement).getByText('spielt')).toBeTruthy();
});

test('every control is named "<capability>: <part>"', () => {
  mount(view(ALL, FULL));
  for (const n of ['An/Aus', 'Zufall', 'Stummschalten']) expect(screen.getByRole('switch', { name: `Wiedergabe: ${n}` })).toBeTruthy();
  expect(screen.getByRole('slider', { name: 'Wiedergabe: Lautstärke' })).toBeTruthy();
  for (const n of ['Wiederholen', 'Quelle', 'Playlist']) expect(screen.getByRole('combobox', { name: `Wiedergabe: ${n}` })).toBeTruthy();
  expect(screen.getByRole('group', { name: 'Wiedergabe: Fernbedienung' })).toBeTruthy();
  expect(screen.getByRole('group', { name: 'Wiedergabe: Steuerung' })).toBeTruthy();
  expect(screen.getByRole('button', { name: 'Wiedergabe: Pause' }).getAttribute('title')).toBe('Pause');
});

test('each row sends its own command with its own arguments', async () => {
  mount(view(ALL, FULL));
  // The buttons of one row share a command flow: the next click waits until the row is free again.
  let n = 0;
  const done = async () => {
    n += 1;
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(n));
    await waitFor(() => expect((document.querySelector('[data-key="up"]') as HTMLButtonElement).disabled).toBe(false));
    await waitFor(() => expect((screen.getByRole('button', { name: 'Wiedergabe: Weiter' }) as HTMLButtonElement).disabled).toBe(false));
  };
  await fireEvent.click(screen.getByRole('switch', { name: 'Wiedergabe: An/Aus' }));
  await done();
  await fireEvent.click(screen.getByRole('button', { name: 'Wiedergabe: Zurück' }));
  await done();
  await fireEvent.click(screen.getByRole('button', { name: 'Wiedergabe: Pause' }));
  await done();
  await fireEvent.click(screen.getByRole('button', { name: 'Wiedergabe: Weiter' }));
  await done();
  await fireEvent.click(screen.getByRole('switch', { name: 'Wiedergabe: Zufall' }));
  await done();
  await fireEvent.change(screen.getByRole('combobox', { name: 'Wiedergabe: Wiederholen' }), { target: { value: 'one' } });
  await done();
  await fireEvent.click(screen.getByRole('switch', { name: 'Wiedergabe: Stummschalten' }));
  await done();
  await fireEvent.change(screen.getByRole('slider', { name: 'Wiedergabe: Lautstärke' }), { target: { value: '30' } });
  await done();
  await fireEvent.change(screen.getByRole('combobox', { name: 'Wiedergabe: Quelle' }), { target: { value: 'Küche' } });
  await done();
  await fireEvent.change(screen.getByRole('combobox', { name: 'Wiedergabe: Playlist' }), { target: { value: 'p1' } });
  await done();
  await fireEvent.click(document.querySelector('[data-key="up"]') as HTMLElement);
  await done();
  await fireEvent.change(screen.getByRole('combobox', { name: 'Wiedergabe: Weitere Tasten' }), { target: { value: 'netflix' } });
  await done();
  expect(sent()).toMatchObject([
    { name: 'turn_off' },
    { name: 'previous' },
    { name: 'pause' },
    { name: 'next' },
    { name: 'shuffle', args: { shuffle: true } },
    { name: 'repeat', args: { mode: 'one' } },
    { name: 'mute', args: { muted: true } },
    { name: 'set_volume', args: { value: 30 } },
    { name: 'select_source', args: { source: 'Küche' } },
    { name: 'play_media', args: { id: 'p1', kind: 'playlist' } },
    { name: 'send_key', args: { key: 'up' } },
    { name: 'send_key', args: { key: 'netflix' } }
  ]);
});

test('a paused player offers play, a stopped power sends turn_on', async () => {
  mount(view(ALL, { ...FULL, playing: false, on: false }));
  await fireEvent.click(screen.getByRole('button', { name: 'Wiedergabe: Abspielen' }));
  await fireEvent.click(screen.getByRole('switch', { name: 'Wiedergabe: An/Aus' }));
  await waitFor(() => expect(sent()).toMatchObject([{ name: 'play' }, { name: 'turn_on' }]));
});

test('statistics, settings and status stand once, in the first row', () => {
  const { container } = mount(view(ALL, FULL, ATTRS, 'unavailable'));
  expect(screen.getAllByRole('button', { name: /Einstellungen/ })).toHaveLength(1);
  expect(screen.getAllByRole('button', { name: /Statistik/ })).toHaveLength(1);
  expect(container.querySelectorAll('[data-status="unavailable"]')).toHaveLength(1);
  expect(container.querySelector('[data-part="power"] [data-status="unavailable"]')).not.toBeNull();
});

test('the local "wird geschaltet" stays in the row that sent it', async () => {
  const { container } = mount(view(ALL, FULL));
  await fireEvent.change(screen.getByRole('slider', { name: 'Wiedergabe: Lautstärke' }), { target: { value: '70' } });
  const row = container.querySelector('[data-part="volume"]') as HTMLElement;
  await waitFor(() => expect(row.querySelector('[data-status="pending"]')).not.toBeNull());
  expect(container.querySelectorAll('[data-status="pending"]')).toHaveLength(1);
});

test('a TV with only send_key gets now playing and remote', () => {
  const { container } = mount(view(['send_key'], { on: true }, { keys: ['up', 'down'] }));
  expect(partsOf(container)).toEqual(['now', 'remote']);
  expect([...container.querySelectorAll('.cap-row')].map((r) => r.getAttribute('aria-label'))).toEqual(['Läuft gerade', 'Fernbedienung']);
  expect(container.querySelector('[data-part="remote"]')?.classList.contains('full')).toBe(true);
});

test('a long playlist name sits in a cut-off select inside the shrinkable control column', () => {
  const { container } = mount(view(ALL, FULL));
  const sel = screen.getByRole('combobox', { name: 'Wiedergabe: Playlist' });
  expect(sel.classList.contains('part-select')).toBe(true);
  expect(within(sel).getByText(LONG)).toBeTruthy();
  expect((container.querySelector('[data-part="media"] .ctl') as HTMLElement).contains(sel)).toBe(true);
});

test('without the viewer form it is the plain row', () => {
  const { container } = mount(undefined);
  expect(partsOf(container)).toEqual([null]);
});

test('MediaPlayerControl without part looks as ever', () => {
  const props = {
    cap: view(ALL, FULL),
    current: { availability: 'available', reported: FULL, pending: false, unconfirmed: false },
    disabled: false,
    isGroup: false,
    commands: ALL,
    run: vi.fn()
  };
  const { container } = render(MediaPlayerControl, { props } as never);
  expect(container.querySelector('[data-testid="now-playing"] .title')?.textContent).toBe('I Like');
  expect(container.querySelector('.remote')).not.toBeNull();
  expect(container.querySelector('.part')).toBeNull();
  expect(screen.getByRole('button', { name: 'Zurück' })).toBeTruthy();
});
