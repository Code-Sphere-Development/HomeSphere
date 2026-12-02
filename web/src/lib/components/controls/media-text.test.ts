// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import type { Capability } from '$lib/devices';
import { describe } from '$lib/widgets/builtin/describe';
import { paramsFor } from '$lib/automations';
import { clock, safeImageUrl } from '$lib/media';
import { textBounds, textProblem } from '$lib/text';
import CapabilityControl from './CapabilityControl.svelte';

const BASIC = ['turn_on', 'turn_off', 'play', 'pause', 'next', 'previous', 'set_volume'];

function cap(over: Partial<Capability> & { reported?: unknown } = {}): Capability {
  const { reported = { on: true }, ...rest } = over;
  return {
    id: 'c1',
    device_id: 'd1',
    key: 'main',
    name: 'Player',
    type: 'media_player',
    display_type: 'media_player',
    security_relevant: false,
    require_pin: false,
    confirms_state: true,
    attributes: {},
    level: 'control',
    state: { availability: 'available', reported, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false },
    commands: BASIC,
    ...rest
  };
}

const text = (over: Partial<Capability> & { reported?: unknown } = {}) =>
  cap({ type: 'text', display_type: 'text', commands: ['set_value'], reported: { value: 'alt' }, ...over });

let fetchMock: ReturnType<typeof vi.fn>;
const sent = () => fetchMock.mock.calls.map(([, init]) => JSON.parse((init as RequestInit).body as string));

beforeEach(() => {
  locale.set('de');
  fetchMock = vi.fn(async () => new Response(JSON.stringify({ pending: true, skipped: [] }), { status: 200, headers: { 'Content-Type': 'application/json' } }));
  vi.stubGlobal('fetch', fetchMock);
});
afterEach(() => vi.unstubAllGlobals());

test('media player shows only the controls of the commands the server offers', () => {
  const { container } = render(CapabilityControl, { cap: cap({ attributes: { source_list: ['TV'], keys: ['up'], media_list: [{ id: 'x', name: 'X' }] } }) });
  expect(screen.queryByRole('button', { name: 'Stummschalten' })).toBeNull();
  expect(screen.queryByRole('button', { name: 'Zufall' })).toBeNull();
  expect(screen.queryByLabelText('Quelle')).toBeNull();
  expect(screen.queryByLabelText('Wiedergabe wählen')).toBeNull();
  expect(container.querySelector('.remote')).toBeNull();
  expect(screen.getByLabelText(/Lautstärke/)).toBeTruthy();
});

test('shuffle, repeat and mute send their commands', async () => {
  render(CapabilityControl, {
    cap: cap({ commands: [...BASIC, 'mute', 'shuffle', 'repeat'], reported: { on: true, muted: false, shuffle: false, repeat: 'off' } })
  });
  // One command at a time: the controls are disabled until the answer is in.
  await fireEvent.click(screen.getByRole('button', { name: 'Stummschalten' }));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  await fireEvent.click(await screen.findByRole('button', { name: 'Zufall' }));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2));
  await fireEvent.click(await screen.findByRole('button', { name: /Wiederholen/ }));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(3));
  expect(sent().map((b) => [b.name, b.args])).toEqual([
    ['mute', { muted: true }],
    ['shuffle', { shuffle: true }],
    ['repeat', { mode: 'all' }]
  ]);
});

test('source and media pickers send select_source and play_media', async () => {
  render(CapabilityControl, {
    cap: cap({
      commands: [...BASIC, 'select_source', 'play_media'],
      attributes: { source_list: ['TV', 'HDMI 1'], media_list: [{ id: 'spotify:pl:1', name: 'Mix', kind: 'playlist' }, { id: 'ch1', name: 'Eins' }] },
      reported: { on: true, source: 'TV' }
    })
  });
  await fireEvent.change(screen.getByLabelText('Quelle'), { target: { value: 'HDMI 1' } });
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  await fireEvent.change(screen.getByLabelText('Wiedergabe wählen'), { target: { value: 'spotify:pl:1' } });
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2));
  await fireEvent.change(screen.getByLabelText('Wiedergabe wählen'), { target: { value: 'ch1' } });
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(3));
  expect(sent().map((b) => [b.name, b.args])).toEqual([
    ['select_source', { source: 'HDMI 1' }],
    ['play_media', { id: 'spotify:pl:1', kind: 'playlist' }],
    ['play_media', { id: 'ch1' }]
  ]);
});

test('key pad: the common keys the device declares as buttons, the rest in a list', async () => {
  const { container } = render(CapabilityControl, {
    cap: cap({ commands: [...BASIC, 'send_key'], attributes: { keys: ['up', 'select', 'volume_up', 'netflix', 'red'] } })
  });
  const pad = Array.from(container.querySelectorAll<HTMLButtonElement>('.remote button')).map((b) => b.dataset.key);
  expect(pad).toEqual(['up', 'select', 'volume_up']); // not 'down', 'home' …: the device does not declare them
  await fireEvent.click(container.querySelector('[data-key="select"]')!);
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  const more = screen.getByLabelText('Weitere Tasten') as HTMLSelectElement;
  expect(Array.from(more.options).map((o) => o.value)).toEqual(['', 'netflix', 'red']);
  await fireEvent.change(more, { target: { value: 'netflix' } });
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2));
  expect(sent().map((b) => [b.name, b.args])).toEqual([
    ['send_key', { key: 'select' }],
    ['send_key', { key: 'netflix' }]
  ]);
});

test('key pad without a key list shows all common keys and no list', () => {
  const { container } = render(CapabilityControl, { cap: cap({ commands: [...BASIC, 'send_key'] }) });
  expect(container.querySelectorAll('.remote button')).toHaveLength(13);
  expect(screen.queryByLabelText('Weitere Tasten')).toBeNull();
});

test('now playing shows the metadata; only safe cover URLs render', () => {
  const reported = { on: true, playing: true, media_title: 'Song', media_artist: 'Band', media_album: 'LP', position: 65, duration: 200, media_image_url: 'https://cdn.example/c.jpg' };
  const { container, unmount } = render(CapabilityControl, { cap: cap({ reported }) });
  expect(screen.getByText('Song')).toBeTruthy();
  expect(screen.getByText('Band')).toBeTruthy();
  expect(screen.getByText('1:05 / 3:20')).toBeTruthy();
  expect(container.querySelector('img')?.getAttribute('src')).toBe('https://cdn.example/c.jpg');
  expect(container.querySelector('img')?.getAttribute('referrerpolicy')).toBe('no-referrer');
  unmount();
  const bad = render(CapabilityControl, { cap: cap({ reported: { ...reported, media_image_url: 'http://cdn.example/c.jpg' } }) });
  expect(bad.container.querySelector('img')).toBeNull();
  expect(screen.getByText('Song')).toBeTruthy();
});

test('safeImageUrl: absolute https and small raster data URLs only (no same-origin paths)', () => {
  const o = 'https://home.example';
  expect(safeImageUrl('https://cdn.example/a.png', o)).toBe('https://cdn.example/a.png');
  expect(safeImageUrl('/api/v1/cover/1?x=2', o)).toBeNull(); // no same-origin requests chosen by a plugin
  expect(safeImageUrl('data:image/png;base64,iVBORw0KGgo=', o)).toBe('data:image/png;base64,iVBORw0KGgo=');
  for (const bad of ['http://cdn.example/a.png', 'javascript:alert(1)', '//evil.example/a.png', 'data:image/svg+xml;base64,PHN2Zz4=', 'data:text/html;base64,PGI+', 'https://u:p@cdn.example/a.png', 'ftp://x/a', '', 'cover.png', 5, null, undefined]) {
    expect(safeImageUrl(bad, o), String(bad)).toBeNull();
  }
});

test('clock formats positions', () => {
  expect(clock(5)).toBe('0:05');
  expect(clock(3725)).toBe('1:02:05');
  expect(clock(undefined)).toBe('');
  expect(clock(-1)).toBe('');
});

test('text control sends set_value with the typed text and respects the bounds', async () => {
  render(CapabilityControl, { cap: text({ attributes: { max_length: 5, pattern: '[a-z]+' } }) });
  const input = screen.getByRole('textbox') as HTMLInputElement;
  const send = screen.getByRole('button', { name: 'Senden' }) as HTMLButtonElement;
  expect(input.value).toBe('alt');
  expect(input.maxLength).toBe(5);
  expect(send.disabled).toBe(true); // unchanged
  // The pattern is not run in the browser (the core checks it).
  await fireEvent.input(input, { target: { value: 'ab1' } });
  expect(send.disabled).toBe(false);
  await fireEvent.input(input, { target: { value: 'abcdef' } });
  expect(send.disabled).toBe(true); // too long
  await fireEvent.input(input, { target: { value: 'neu' } });
  expect(send.disabled).toBe(false);
  await fireEvent.click(send);
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  expect(sent()[0]).toMatchObject({ name: 'set_value', args: { value: 'neu' } });
});

test('announce text starts empty, sends, and is cleared', async () => {
  render(CapabilityControl, { cap: text({ display_type: 'announce', reported: { value: 'old' }, attributes: { mode: 'announce' } }) });
  const input = screen.getByRole('textbox') as HTMLInputElement;
  expect(input.value).toBe('');
  expect((screen.getByRole('button', { name: 'Sprechen' }) as HTMLButtonElement).disabled).toBe(true);
  await fireEvent.input(input, { target: { value: 'Essen ist fertig' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Sprechen' }));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  expect(sent()[0]).toMatchObject({ name: 'set_value', args: { value: 'Essen ist fertig' } });
  await waitFor(() => expect(input.value).toBe(''));
});

test('text control without set_value (view only) shows the value', () => {
  render(CapabilityControl, { cap: text({ commands: [] }) });
  expect(screen.queryByRole('textbox')).toBeNull();
  expect(screen.getByText('alt')).toBeTruthy();
});

test('textBounds and textProblem mirror the core', () => {
  expect(textBounds({})).toMatchObject({ min: 0, max: 255, pattern: null });
  expect(textBounds({ max_length: 5000 }).max).toBe(1000);
  expect(textBounds({ min_length: 9, max_length: 2 })).toMatchObject({ min: 0, max: 255 });
  expect(textBounds({ pattern: '(' }).pattern).toBe('('); // kept as a hint, never compiled
  expect(textBounds({ pattern: 'x'.repeat(201) }).pattern).toBeNull();
  const b = textBounds({ min_length: 2, max_length: 3, pattern: '[a-z]+' });
  expect(textProblem('a', b)).toBe('short');
  expect(textProblem('abcd', b)).toBe('long');
  expect(textProblem('a1', b)).toBe(''); // the core decides on the pattern
  expect(textProblem('ab', b)).toBe('');
  expect(textProblem('äöü', textBounds({ max_length: 3 }))).toBe('');
});

test('presence binary sensor reads anwesend / abwesend (en: home / away)', async () => {
  const presence = (on: boolean) => cap({ type: 'binary_sensor', display_type: 'presence', commands: [], reported: { on } });
  const t = (key: string) => key;
  expect(describe(presence(true), presence(true).state, t as never).text).toBe('Binary.presence.on');
  const { unmount } = render(CapabilityControl, { cap: presence(true) });
  expect(screen.getByText('anwesend')).toBeTruthy();
  unmount();
  const { unmount: unmount2 } = render(CapabilityControl, { cap: presence(false) });
  expect(screen.getByText('abwesend')).toBeTruthy();
  expect(describe(presence(false), presence(false).state, ((k: string) => k) as never)).toMatchObject({ active: false });
  unmount2();
  locale.set('en');
  render(CapabilityControl, { cap: presence(false) });
  expect(screen.getByText('away')).toBeTruthy();
});

test('describe: media title and text value', () => {
  const t = (k: string) => ({ 'state.playing': 'spielt', 'state.paused': 'pausiert' })[k] ?? k;
  const m = cap({ reported: { on: true, playing: true, media_title: 'Song' } });
  expect(describe(m, m.state, t).text).toBe('Spielt · Song');
  const x = text({ reported: { value: 'hallo' } });
  expect(describe(x, x.state, t).text).toBe('hallo');
  expect(describe(text({ reported: {} }), text({ reported: {} }).state, t).text).toBe('–');
});

test('automation action parameters: new media commands, and set_value is text on a text capability', () => {
  expect(paramsFor('mute').map((p) => [p.name, p.kind])).toEqual([['muted', 'bool']]);
  expect(paramsFor('repeat')[0].enum).toEqual(['off', 'all', 'one']);
  expect(paramsFor('play_media').map((p) => [p.name, !!p.optional])).toEqual([['id', false], ['kind', true]]);
  expect(paramsFor('send_key')[0]).toMatchObject({ name: 'key', kind: 'string' });
  expect(paramsFor('set_value', 'number')[0].kind).toBe('number');
  expect(paramsFor('set_value', 'text')[0].kind).toBe('text');
});
