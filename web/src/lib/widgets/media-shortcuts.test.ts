// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/svelte';
import { writable } from 'svelte/store';
import { analyze, build, draftOf, validate } from '$lib/admin/schema';
import type { Capability, Device } from '$lib/devices';
import { locale } from '$lib/i18n';
import type { CapState as WsCapState } from '$lib/ws';
import specs from './builtin-specs.json';
import Media from './builtin/Media.svelte';
import type { BoundCapability, WidgetProps } from './contract';
import { shortcutItems, shortcutsOf } from './ha-widgets';
import { createHost, type HostDeps } from './host';

const LIST = [
  { id: 'pl1', name: 'Morgens', kind: 'playlist' },
  { id: 'pl2', name: 'Abends', kind: 'playlist' },
  { id: 'ar1', name: 'Die Band', kind: 'artist' },
  { id: 'al1', name: 'Das Album', kind: 'album' }
];

function player(commands: string[], list: unknown = LIST): Capability {
  return {
    id: 'c-player', device_id: 'd1', key: 'player', name: 'Player', type: 'media_player', display_type: 'media_player',
    security_relevant: false, require_pin: false, confirms_state: true, attributes: { media_list: list }, level: 'control',
    state: { availability: 'available', reported: { on: true, playing: false }, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false },
    commands
  };
}
function setup(c: Capability, config: Record<string, unknown>, readOnly = false) {
  const device: Device = { id: 'd1', name: 'Gerät', area: null, manufacturer: '', model: '', category: '', is_group: false, capabilities: [c] };
  const bound: BoundCapability[] = [{ cap: c, device }];
  const run = vi.fn(async () => 'sent' as const);
  const deps = { states: writable(new Map<string, WsCapState>()), state: () => c.state, run, openDetails: vi.fn(), openStream: () => null } as unknown as HostDeps;
  const props: WidgetProps = { config, bound, size: { w: 4, h: 3 }, formFactor: 'phone', readOnly, host: createHost(bound, deps) };
  return { props, run };
}
const PLAY = ['play', 'pause', 'play_media'];

beforeEach(() => locale.set('de'));
afterEach(() => cleanup());

test('shortcutsOf keeps at most 8 valid entries and drops the rest', () => {
  const raw = [
    { name: 'Playlists', kind: 'playlists' },
    { name: 'Radio', id: 'radio-1' },
    { name: 'Radio 2', id: 'r2', kind: 'playlists' },
    { name: 'Ohne Ziel' },
    { kind: 'albums' },
    { name: 'Falsch', kind: 'genres' },
    'x',
    null,
    ...Array.from({ length: 12 }, (_, i) => ({ name: `K${i}`, kind: 'tracks' }))
  ];
  const out = shortcutsOf({ shortcuts: raw });
  expect(out).toHaveLength(8);
  expect(out.slice(0, 3)).toEqual([{ name: 'Playlists', kind: 'playlists' }, { name: 'Radio', id: 'radio-1' }, { name: 'Radio 2', id: 'r2', itemKind: 'playlist' }]);
  expect(shortcutsOf({})).toEqual([]);
  expect(shortcutItems(LIST.map((i) => ({ ...i })), 'playlists').map((i) => i.id)).toEqual(['pl1', 'pl2']);
  expect(shortcutItems(LIST, 'tracks')).toEqual([]);
  expect(shortcutItems([{ kind: 'albums', id: 'x' }], 'albums')).toHaveLength(1);
});

test('a kind shortcut opens the media list of that kind and plays the chosen item', async () => {
  const { props, run } = setup(player(PLAY), { shortcuts: [{ name: 'Playlists', kind: 'playlists' }, { name: 'Alben', kind: 'albums' }] });
  render(Media, props);
  expect(screen.queryByRole('list', { name: 'Playlists' })).toBeNull();
  await fireEvent.click(screen.getByRole('button', { name: 'Playlists' }));
  const list = screen.getByRole('list', { name: 'Playlists' });
  expect([...list.querySelectorAll('button')].map((b) => b.textContent)).toEqual(['Morgens', 'Abends']);
  await fireEvent.click(screen.getByRole('button', { name: 'Abends' }));
  expect(run).toHaveBeenCalledWith('c-player', 'play_media', { id: 'pl2', kind: 'playlist' });
  expect(screen.queryByRole('list', { name: 'Playlists' })).toBeNull();
  // switching between kinds shows the other list
  await fireEvent.click(screen.getByRole('button', { name: 'Alben' }));
  expect(screen.getByRole('list', { name: 'Alben' })).toBeTruthy();
});

test('an id shortcut plays at once', async () => {
  const { props, run } = setup(player(PLAY), { shortcuts: [{ name: 'Radio', id: 'radio-1' }, { name: 'Lieder', id: 'p9', kind: 'playlists' }] });
  render(Media, props);
  await fireEvent.click(screen.getByRole('button', { name: 'Radio' }));
  expect(run).toHaveBeenLastCalledWith('c-player', 'play_media', { id: 'radio-1' });
  await fireEvent.click(screen.getByRole('button', { name: 'Lieder' }));
  expect(run).toHaveBeenLastCalledWith('c-player', 'play_media', { id: 'p9', kind: 'playlist' });
});

test('no shortcuts without play_media; kinds without items are left out; read-only disables them', async () => {
  const cfg = { shortcuts: [{ name: 'Radio', id: 'r' }, { name: 'Titel', kind: 'tracks' }, { name: 'Playlists', kind: 'playlists' }] };
  render(Media, setup(player(['play', 'pause']), cfg).props);
  expect(screen.queryByRole('group', { name: 'Schnellzugriffe' })).toBeNull();
  cleanup();
  render(Media, setup(player(PLAY, []), cfg).props);
  expect(screen.getAllByRole('button').map((b) => b.textContent?.trim()).filter((x) => ['Radio', 'Titel', 'Playlists'].includes(x ?? ''))).toEqual(['Radio']);
  cleanup();
  render(Media, setup(player(PLAY), cfg, true).props);
  expect((screen.getByRole('button', { name: 'Playlists' }) as HTMLButtonElement).disabled).toBe(true);
  expect(screen.queryByRole('button', { name: 'Titel' })).toBeNull();
});

test('the settings form edits the shortcuts as rows, up to 8, with the kind as a choice', () => {
  const schema = (specs as unknown as { type: string; config_schema: unknown }[]).find((s) => s.type === 'media')!.config_schema;
  const fields = analyze(schema, {}, {})!;
  const f = fields.find((x) => x.name === 'shortcuts')!;
  expect(f.kind).toBe('rows');
  expect(f.maxItems).toBe(8);
  expect(f.columns!.map((c) => c.name)).toEqual(['name', 'kind', 'id']);
  expect(f.columns!.find((c) => c.name === 'kind')!.enumValues).toEqual(['playlists', 'artists', 'albums', 'tracks']);
  const stored = { shortcuts: [{ name: 'Playlists', kind: 'playlists' }] };
  const draft = draftOf(fields, stored);
  expect(JSON.parse(draft.shortcuts as string)).toEqual([{ name: 'Playlists', kind: 'playlists', id: '' }]);
  expect(build(fields, draft, stored).shortcuts).toEqual([{ name: 'Playlists', kind: 'playlists' }]);
  // an empty row is dropped; a row without a name is refused; an unknown kind too
  expect(build(fields, { ...draft, shortcuts: JSON.stringify([{}, { name: 'A', id: '1' }]) }, {}).shortcuts).toEqual([{ name: 'A', id: '1' }]);
  expect(validate(fields, { ...draft, shortcuts: JSON.stringify([{ kind: 'albums' }]) }).shortcuts).toBeTruthy();
  expect(validate(fields, { ...draft, shortcuts: JSON.stringify([{ name: 'A', kind: 'genres' }]) }).shortcuts).toBeTruthy();
  expect(validate(fields, { ...draft, shortcuts: JSON.stringify(Array.from({ length: 9 }, () => ({ name: 'A', id: '1' }))) }).shortcuts).toBeTruthy();
  expect(validate(fields, draft).shortcuts).toBeUndefined();
});
