// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/svelte';
import { writable } from 'svelte/store';
import type { Capability, Device } from '$lib/devices';
import { locale } from '$lib/i18n';
import type { CapState as WsCapState } from '$lib/ws';
import specs from './builtin-specs.json';
import Media from './builtin/Media.svelte';
import type { BoundCapability, WidgetProps } from './contract';
import { createHost, type HostDeps } from './host';

const KEYS = ['up', 'down', 'left', 'right', 'select', 'back', 'home', 'menu', 'play_pause', 'volume_up', 'volume_down'];

function player(over: Partial<Capability> = {}, reported: Record<string, unknown> = {}): Capability {
  return {
    id: 'c-player',
    device_id: 'd1',
    key: 'player',
    name: 'Apple TV',
    type: 'media_player',
    display_type: 'media_player',
    security_relevant: false,
    require_pin: false,
    confirms_state: true,
    attributes: { supported_commands: ['send_key', 'play_media'], keys: KEYS, media_list: [{ id: 'nf', name: 'Netflix', kind: 'app' }] },
    level: 'control',
    state: { availability: 'available', reported: { on: true, playing: true, volume: 30, media_title: 'Titel', ...reported }, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false },
    commands: ['turn_on', 'turn_off', 'play', 'pause', 'next', 'previous', 'set_volume', 'send_key', 'play_media'],
    ...over
  } as Capability;
}

function setup(cap: Capability, p: Partial<WidgetProps> = {}) {
  const device: Device = { id: 'd1', name: 'Wohnzimmer', area: null, manufacturer: '', model: '', category: '', is_group: false, capabilities: [cap] };
  const bound: BoundCapability[] = [{ cap, device }];
  const run = vi.fn(async () => 'sent' as const);
  const deps = { states: writable(new Map<string, WsCapState>()), state: () => cap.state, run, openDetails: vi.fn(), openStream: () => null } as unknown as HostDeps;
  const props: WidgetProps = { config: {}, bound, size: { w: 4, h: 9 }, formFactor: 'phone', readOnly: false, host: createHost(bound, deps), ...p };
  return { props, run };
}

beforeEach(() => locale.set('de'));
afterEach(cleanup);

test('large media card: header with on/off switch, playback, then the remote control below', async () => {
  const { props, run } = setup(player());
  render(Media, props);
  const card = screen.getByTestId('media-card');
  const sw = screen.getByRole('switch', { name: /An\/Aus/ });
  expect(sw.getAttribute('aria-checked')).toBe('true');
  expect(card.querySelector('header')!.contains(sw)).toBe(true);
  const remote = screen.getByTestId('media-card-remote');
  // The remote is the last block, after the transport row and the pickers.
  expect(card.lastElementChild).toBe(remote);
  expect(card.querySelector('.buttons')!.compareDocumentPosition(remote) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  await fireEvent.click(screen.getByRole('button', { name: 'Hoch' }));
  await fireEvent.click(sw);
  expect(run.mock.calls.map((c) => c.slice(0, 3))).toEqual([
    ['c-player', 'send_key', { key: 'up' }],
    ['c-player', 'turn_off', {}]
  ]);
});

test('option show_remote off hides the remote control; default is on', () => {
  render(Media, setup(player(), { config: { show_remote: false } }).props);
  expect(screen.queryByTestId('media-card-remote')).toBeNull();
  expect(screen.getByTestId('media-card')).toBeTruthy();
  cleanup();
  render(Media, setup(player()).props);
  expect(screen.getByTestId('media-card-remote')).toBeTruthy();
  const media = (specs as unknown as { type: string; config_schema: { properties: Record<string, { default?: boolean }> } }[]).find((s) => s.type === 'media')!;
  expect(media.config_schema.properties.show_remote.default).toBe(true);
});

test('a device without keys gets the card without a remote; read-only has no switch and disabled keys', () => {
  render(Media, setup(player({ commands: ['turn_on', 'turn_off', 'play'], attributes: {} })).props);
  expect(screen.queryByTestId('media-card-remote')).toBeNull();
  expect(screen.getByRole('switch')).toBeTruthy();
  cleanup();
  render(Media, setup(player(), { readOnly: true }).props);
  expect(screen.queryByRole('switch')).toBeNull();
  expect((screen.getByRole('button', { name: 'Hoch' }) as HTMLButtonElement).disabled).toBe(true);
});

test('small sizes stay as before: tile without remote or switch', () => {
  render(Media, setup(player(), { size: { w: 4, h: 2 } }).props);
  expect(screen.queryByTestId('media-card')).toBeNull();
  expect(screen.queryByTestId('media-card-remote')).toBeNull();
});

test('saved media_remote widgets keep working: same keys through the shared pad', async () => {
  const { default: MediaRemote } = await import('./builtin/MediaRemote.svelte');
  const { props, run } = setup(player());
  const { container } = render(MediaRemote, props);
  expect(container.querySelector('.dpad')).not.toBeNull();
  await fireEvent.click(container.querySelector('[data-key="home"]')!);
  expect(run.mock.calls[0].slice(0, 3)).toEqual(['c-player', 'send_key', { key: 'home' }]);
});
