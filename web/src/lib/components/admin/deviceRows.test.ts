// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { createRawSnippet } from 'svelte';
import { fireEvent, render, screen, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import type { Capability } from '$lib/devices';
import type { AdminCapability } from '$lib/admin/types';
import CapabilityChip from './CapabilityChip.svelte';
import CapabilityHero from './CapabilityHero.svelte';
import CapabilityRow from './CapabilityRow.svelte';

// The device page's rows and main bar (capability rows in group boxes, chips).

function admin(over: Partial<AdminCapability> = {}): AdminCapability {
  return {
    id: 'c1',
    device_id: 'd1',
    key: 'k',
    name: 'Saugstufe',
    type: 'switch',
    display_override: '',
    display_type: 'switch',
    security_relevant: false,
    confirms_state: true,
    require_pin: false,
    expected_offline: false,
    offline_windows: [],
    stale_after_seconds: null,
    position: 0,
    availability: 'available',
    ...over
  };
}

function view(over: Partial<Capability> & { reported?: unknown; availability?: string } = {}): Capability {
  const { reported = { on: true }, availability = 'available', ...rest } = over;
  return {
    id: 'c1',
    device_id: 'd1',
    key: 'k',
    name: 'Saugstufe',
    type: 'switch',
    display_type: 'switch',
    security_relevant: false,
    require_pin: false,
    confirms_state: true,
    attributes: {},
    level: 'control',
    state: { availability, reported, reported_at: null, desired: null, desired_at: null, pending: false, unconfirmed: false },
    commands: ['turn_on', 'turn_off'],
    ...rest
  };
}

beforeEach(() => {
  locale.set('de');
  vi.stubGlobal('fetch', vi.fn(async () => new Response('{}', { status: 200, headers: { 'Content-Type': 'application/json' } })));
});
afterEach(() => vi.unstubAllGlobals());

const noop = () => {};

test('a compact row with a switch: name, toggle without text, tools', async () => {
  const onsettings = vi.fn();
  const onstats = vi.fn();
  render(CapabilityRow, { props: { cap: admin(), view: view(), onsettings, onstats } });
  const row = screen.getByRole('group', { name: 'Saugstufe' });
  expect(within(row).getByRole('switch', { name: 'Saugstufe' }).textContent?.trim()).toBe('');
  await fireEvent.click(within(row).getByRole('button', { name: 'Statistik von Saugstufe' }));
  await fireEvent.click(within(row).getByRole('button', { name: 'Einstellungen für „Saugstufe“' }));
  expect(onstats).toHaveBeenCalledTimes(1);
  expect(onsettings).toHaveBeenCalledTimes(1);
});

test('a select row shows the dropdown once, without label or second value', () => {
  const v = view({ type: 'select', display_type: 'select', reported: { option: 'low' }, attributes: { options: ['low', 'high'] }, commands: ['select_option'] });
  render(CapabilityRow, { props: { cap: admin({ type: 'select' }), view: v, onsettings: noop } });
  const row = screen.getByRole('group', { name: 'Saugstufe' });
  expect(within(row).getAllByRole('combobox')).toHaveLength(1);
  expect(within(row).queryByText('Auswahl')).toBeNull();
  // The chosen option's text occurs only inside the dropdown, not as a text beside it.
  const chosen = (within(row).getByRole('combobox') as HTMLSelectElement).selectedOptions[0].textContent ?? '';
  expect(within(row).getAllByText(chosen)).toHaveLength(1);
});

test('a sensor row shows its value, bold, and keeps a hidden placeholder where there are no statistics', () => {
  const v = view({ type: 'sensor', display_type: '', reported: { value: 17, unit: 'min' }, commands: [], level: 'view' });
  const { container } = render(CapabilityRow, { props: { cap: admin({ type: 'sensor' }), view: v, onsettings: noop } });
  const row = screen.getByRole('group', { name: 'Saugstufe' });
  expect(within(row).getByText(/17/).className).toContain('val');
  expect(within(row).queryByRole('button', { name: /Statistik/ })).toBeNull();
  // Placeholder for the missing statistics button, so the pencils line up.
  expect(container.querySelector('.icon-btn.blank')).not.toBeNull();
});

test('an unavailable capability shows the label and shows only the label (the control component stays mounted)', () => {
  const v = view({ availability: 'unavailable' });
  render(CapabilityRow, { props: { cap: admin({ availability: 'unavailable' }), view: v, onsettings: noop } });
  const row = screen.getByRole('group', { name: 'Saugstufe' });
  expect(within(row).getByText('nicht verfügbar')).toBeTruthy();
  // Only the label: no second, disabled control beside it.
  expect(within(row).queryByRole('switch')).toBeNull();
});

test('an unavailable sensor shows just the label', () => {
  const v = view({ type: 'sensor', reported: { value: 1 }, commands: [], level: 'view', availability: 'unavailable' });
  render(CapabilityRow, { props: { cap: admin({ type: 'sensor', availability: 'unavailable' }), view: v, onsettings: noop } });
  expect(within(screen.getByRole('group', { name: 'Saugstufe' })).getByText('nicht verfügbar')).toBeTruthy();
});

test('a lock row names its slider after the capability', () => {
  const v = view({ name: 'Haustür', type: 'lock', display_type: 'lock', reported: { locked: true }, commands: ['lock', 'unlock'] });
  render(CapabilityRow, { props: { cap: admin({ name: 'Haustür', type: 'lock' }), view: v, onsettings: noop } });
  expect(screen.getByRole('slider', { name: 'Haustür: Zum Entriegeln schieben' })).toBeTruthy();
});

test('a time row stays in the row (not wide), a free text row is wide', () => {
  const time = view({ type: 'text', display_type: 'time', reported: { value: '22:00' }, commands: ['set_value'] });
  const a = render(CapabilityRow, { props: { cap: admin({ type: 'text', display_type: 'time' }), view: time, onsettings: noop } });
  expect(a.container.querySelector('.cap-row')?.classList.contains('wide')).toBe(false);
  a.unmount();
  const text = view({ type: 'text', display_type: 'text', reported: { value: 'x' }, commands: ['set_value'] });
  const b = render(CapabilityRow, { props: { cap: admin({ type: 'text', display_type: 'text' }), view: text, onsettings: noop } });
  expect(b.container.querySelector('.cap-row')?.classList.contains('wide')).toBe(true);
});

test('the main bar shows name, state, control and chips; a problem chip is warn-coloured', async () => {
  const hero = view({ id: 'v', type: 'vacuum', display_type: 'vacuum', name: 'Saugroboter', reported: { state: 'docked' }, commands: ['start', 'pause'] });
  const battery = view({ id: 'b', type: 'sensor', display_type: 'battery', name: 'Akku', reported: { value: 100, unit: '%' }, commands: [], level: 'view' });
  const error = view({ id: 'e', type: 'sensor', name: 'Fehler', reported: { value: 'Wischpad zu nass', problem: true }, commands: [], level: 'view' });
  const fine = view({ id: 'f', type: 'sensor', name: 'Status', reported: { value: 'Bereit' }, commands: [], level: 'view' });
  const { container } = render(CapabilityHero, {
    props: {
      cap: admin({ id: 'v', type: 'vacuum', name: 'Saugroboter' }),
      view: hero,
      onsettings: noop,
      children: createRawSnippet(() => ({ render: () => '<span id="chips"></span>' }))
    }
  });
  const bar = screen.getByRole('region', { name: 'Saugroboter' });
  // The state stands once, large (the control's own state line is omitted); the commands stay.
  expect(bar.querySelector('#chips')).not.toBeNull();
  expect(container.querySelectorAll('.state')).toHaveLength(1);
  expect(container.querySelectorAll('.value')).toHaveLength(0);
  expect(within(bar).getAllByRole('button', { name: /Starten|Pause|start|pause/i }).length).toBeGreaterThan(0);

  render(CapabilityChip, { props: { cap: admin({ id: 'b', type: 'sensor', name: 'Akku' }), view: battery } });
  const bad = render(CapabilityChip, { props: { cap: admin({ id: 'e', type: 'sensor', name: 'Fehler' }), view: error } });
  const ok = render(CapabilityChip, { props: { cap: admin({ id: 'f', type: 'sensor', name: 'Status' }), view: fine } });
  expect(screen.getByText('Akku').closest('.chip')?.getAttribute('data-problem')).toBeNull();
  expect(bad.container.querySelector('.chip')?.getAttribute('data-problem')).toBe('true');
  expect(bad.container.textContent).toContain('Wischpad zu nass');
  expect(ok.container.querySelector('.chip')?.getAttribute('data-problem')).toBeNull();
});

test('a chip without the viewer form renders nothing', () => {
  const { container } = render(CapabilityChip, { props: { cap: admin({ type: 'sensor' }) } });
  expect(container.querySelector('.chip')).toBeNull();
});

test('the main bar of a media player says only playing, without the title, and keeps the grid layout', () => {
  const player = view({
    id: 'mp',
    type: 'media_player',
    display_type: 'media_player',
    name: 'Radio',
    reported: { on: true, playing: true, media_title: 'Mein Lied' },
    commands: ['turn_on', 'turn_off', 'play', 'pause']
  });
  const { container } = render(CapabilityHero, { props: { cap: admin({ id: 'mp', type: 'media_player', name: 'Radio' }), view: player, onsettings: noop } });
  expect(container.querySelector('.state')?.textContent).toMatch(/^Spielt|^Wiedergabe/i);
  expect(container.querySelector('.state')?.textContent).not.toContain('Mein Lied');
  expect(container.querySelector('.cap')?.classList.contains('compact')).toBe(false);
});
