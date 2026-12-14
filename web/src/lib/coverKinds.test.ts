// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { displayTypesFor } from '$lib/admin/types';
import { commandLabel } from '$lib/automations';
import CapabilityControl from '$lib/components/controls/CapabilityControl.svelte';
import { COVER_KINDS } from '$lib/coverKinds';
import type { Capability, CapabilityState } from '$lib/devices';
import { locale, t } from '$lib/i18n';
import { iconPath } from '$lib/icons';
import { describe as describeCap } from '$lib/widgets/builtin/describe';

function cap(displayType: string, reported: unknown): Capability {
  return {
    id: 'c1',
    device_id: 'd1',
    key: 'main',
    name: 'Haupt',
    type: 'cover',
    display_type: displayType,
    security_relevant: false,
    require_pin: false,
    confirms_state: true,
    attributes: {},
    level: 'control',
    state: { availability: 'available', reported, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false },
    commands: ['open', 'close', 'stop', 'set_position']
  };
}

const state = (reported: unknown): CapabilityState => cap('cover', reported).state!;

let fetchMock: ReturnType<typeof vi.fn>;

beforeEach(() => {
  locale.set('de');
  fetchMock = vi.fn(async () => new Response(JSON.stringify({ pending: true, skipped: [] }), { status: 200, headers: { 'Content-Type': 'application/json' } }));
  vi.stubGlobal('fetch', fetchMock);
});

afterEach(() => {
  vi.unstubAllGlobals();
});

const sent = () => fetchMock.mock.calls.map(([, init]) => JSON.parse((init as RequestInit).body as string));

test('desk: Hoch / Stopp / Runter and Höhe, same commands and arguments as ever', async () => {
  const first = render(CapabilityControl, { cap: cap('desk', { position: 72 }) });
  expect(screen.getByText('Höhe: 72 %')).toBeTruthy();
  expect(screen.queryByText('Position: 72 %')).toBeNull();
  first.unmount();
  // A command in flight disables the control: one fresh control per command.
  let n = 0;
  for (const action of [
    () => fireEvent.click(screen.getByRole('button', { name: 'Hoch' })),
    () => fireEvent.click(screen.getByRole('button', { name: 'Stopp' })),
    () => fireEvent.click(screen.getByRole('button', { name: 'Runter' })),
    () => fireEvent.change(screen.getByRole('slider'), { target: { value: '40' } })
  ]) {
    const r = render(CapabilityControl, { cap: cap('desk', { position: 72 }) });
    await action();
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(++n));
    r.unmount();
  }
  expect(sent().map((b) => b.name)).toEqual(['open', 'stop', 'close', 'set_position']);
  expect(sent()[3].args).toEqual({ value: 40 });
  expect(sent()[0].args).toEqual({});
});

test('cover: the slider is "Position", not the media player text (regression)', () => {
  render(CapabilityControl, { cap: cap('cover', { position: 30 }) });
  expect(screen.getByText('Position: 30 %')).toBeTruthy();
  expect(screen.queryByText(/Wiedergabeposition/)).toBeNull();
  expect(screen.getByRole('button', { name: 'Öffnen' })).toBeTruthy();
  expect(screen.getByRole('button', { name: 'Schließen' })).toBeTruthy();
});

test('awning: Ausfahren / Einfahren', () => {
  render(CapabilityControl, { cap: cap('awning', { position: 0 }) });
  expect(screen.getByRole('button', { name: 'Ausfahren' })).toBeTruthy();
  expect(screen.getByRole('button', { name: 'Einfahren' })).toBeTruthy();
});

test('describe: desk says Oben, Unten, percent and the movement', () => {
  const d = (dt: string, r: unknown) => describeCap(cap(dt, r), state(r), t);
  expect(d('desk', { position: 100 })).toEqual({ text: 'Oben', active: true });
  expect(d('desk', { position: 0 })).toEqual({ text: 'Unten', active: false });
  expect(d('desk', { position: 72 })).toEqual({ text: '72 %', active: true });
  expect(d('desk', { position: 50, state: 'opening' }).text).toBe('Fährt hoch');
  expect(d('desk', { position: 50, state: 'closing' }).text).toBe('Fährt runter');
});

test('describe: the other kinds keep the shutter words', () => {
  for (const dt of ['cover', 'shade', 'blind', 'curtain', 'garage', 'gate', 'window_cover']) {
    const d = (r: unknown) => describeCap(cap(dt, r), state(r), t);
    expect(d({ position: 100 }).text).toBe('Offen');
    expect(d({ position: 0 }).text).toBe('Geschlossen');
    expect(d({ position: 60 }).text).toBe('60 % offen');
  }
  expect(describeCap(cap('awning', { position: 100 }), state({ position: 100 }), t).text).toBe('Ausgefahren');
});

test('english wording', () => {
  locale.set('en');
  expect(describeCap(cap('desk', { position: 100 }), state({ position: 100 }), t).text).toBe('Top');
  expect(commandLabel('open', cap('desk', {}))).toBe('Up');
});

test('automation actions use the words of the kind', () => {
  expect(commandLabel('open', cap('desk', {}))).toBe('Hoch');
  expect(commandLabel('close', cap('desk', {}))).toBe('Runter');
  expect(commandLabel('open', cap('cover', {}))).toBe('Öffnen');
  expect(commandLabel('open')).toBe('Öffnen');
  expect(commandLabel('set_position', cap('desk', {}))).toBe('Position setzen');
});

test('the dialog offers the kinds for cover only', () => {
  for (const k of COVER_KINDS) expect(displayTypesFor('cover')).toContain(k);
  expect(displayTypesFor('cover')[0]).toBe('cover');
  for (const other of ['switch', 'light', 'lock', 'binary_sensor', 'sensor', 'climate', 'media_player']) {
    for (const k of COVER_KINDS) expect(displayTypesFor(other)).not.toContain(k);
  }
});

test('every kind has a symbol of its own and a name in both languages', async () => {
  const icons = new Set(['cover', ...COVER_KINDS].map((k) => iconPath(null, k)));
  expect(icons.size).toBe(COVER_KINDS.length); // 9 keys, "shade" shares the shutter symbol with the automatic "cover"
  for (const l of ['de', 'en'] as const) {
    locale.set(l);
    for (const k of COVER_KINDS) expect(t(`display_types.${k}`)).not.toBe(`display_types.${k}`);
  }
});
