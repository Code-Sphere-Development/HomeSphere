// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import type { Capability } from '$lib/devices';
import CapabilityControl from './CapabilityControl.svelte';

// The slim form of the device page rows (prop compact) against the unchanged dashboard form.

function cap(over: Partial<Capability> & { reported?: unknown } = {}): Capability {
  const { reported = { on: false }, ...rest } = over;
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
      availability: 'available',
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

const select = () =>
  cap({
    type: 'select',
    display_type: 'select',
    reported: { option: 'low' },
    attributes: { options: ['low', 'high'] },
    commands: ['select_option']
  });

let fetchMock: ReturnType<typeof vi.fn>;

beforeEach(() => {
  locale.set('de');
  fetchMock = vi.fn(
    async () =>
      new Response(JSON.stringify({ pending: true, skipped: [] }), { status: 200, headers: { 'Content-Type': 'application/json' } })
  );
  vi.stubGlobal('fetch', fetchMock);
});

afterEach(() => {
  vi.unstubAllGlobals();
});

test('compact switch is a toggle without text and still sends the command', async () => {
  render(CapabilityControl, { props: { cap: cap(), compact: true } });
  const toggle = screen.getByRole('switch', { name: 'Haupt' });
  expect(toggle.textContent?.trim()).toBe('');
  await fireEvent.click(toggle);
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  expect(JSON.parse((fetchMock.mock.calls[0][1] as RequestInit).body as string)).toMatchObject({ name: 'turn_on' });
});

test('the dashboard form of the switch keeps its state word', () => {
  render(CapabilityControl, { props: { cap: cap() } });
  expect(screen.getByRole('switch', { name: 'Haupt' }).textContent).toContain('aus');
});

test('compact select is only the dropdown, named by aria-label, without label or value line', async () => {
  const { container } = render(CapabilityControl, { props: { cap: select(), compact: true } });
  const dropdown = screen.getByRole('combobox', { name: 'Haupt' }) as HTMLSelectElement;
  expect(dropdown.value).toBe('low');
  expect(screen.queryByText('Auswahl')).toBeNull();
  // The current option appears only inside the dropdown, never as a second line.
  expect(container.querySelectorAll('.value')).toHaveLength(0);
  await fireEvent.change(dropdown, { target: { value: 'high' } });
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  expect(JSON.parse((fetchMock.mock.calls[0][1] as RequestInit).body as string)).toMatchObject({
    name: 'select_option',
    args: { option: 'high' }
  });
});

test('the dashboard form of the select keeps its label', () => {
  render(CapabilityControl, { props: { cap: select() } });
  expect(screen.getByText('Auswahl')).toBeTruthy();
});

test('compact number is an input with the unit behind it', () => {
  render(CapabilityControl, {
    props: {
      cap: cap({ type: 'number', reported: { value: 20 }, attributes: { unit: 'm²' }, commands: ['set_value'] }),
      compact: true
    }
  });
  expect((screen.getByRole('spinbutton', { name: 'Haupt' }) as HTMLInputElement).value).toBe('20');
  expect(screen.getByText('m²')).toBeTruthy();
  expect(screen.queryByText(/Wert/)).toBeNull();
});

test('compact time text is the time picker without label', () => {
  render(CapabilityControl, {
    props: {
      cap: cap({ type: 'text', display_type: 'time', reported: { value: '22:00' }, commands: ['set_value'] }),
      compact: true
    }
  });
  const input = screen.getByLabelText('Haupt') as HTMLInputElement;
  expect(input.type).toBe('time');
  expect(screen.queryByText('Uhrzeit')).toBeNull();
});

test('compact button is a small trigger button with the name', async () => {
  render(CapabilityControl, { props: { cap: cap({ type: 'button', reported: null, commands: ['press'] }), compact: true } });
  await fireEvent.click(screen.getByRole('button', { name: /Haupt/ }));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
});

test('compact lock keeps the swipe flow', async () => {
  render(CapabilityControl, {
    props: { cap: cap({ type: 'lock', reported: { locked: true }, commands: ['lock', 'unlock'] }), compact: true }
  });
  const slider = screen.getByRole('slider');
  for (let i = 0; i < 10; i++) await fireEvent.keyDown(slider, { key: 'ArrowRight' });
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
});

test('compact vacuum leaves the state to the main bar but keeps the commands', () => {
  const vacuum = cap({ type: 'vacuum', reported: { state: 'docked' }, commands: ['start', 'pause'] });
  const { container, unmount } = render(CapabilityControl, { props: { cap: vacuum, compact: true } });
  expect(container.querySelectorAll('.value')).toHaveLength(0);
  expect(screen.getAllByRole('button')).toHaveLength(2);
  unmount();
  const full = render(CapabilityControl, { props: { cap: vacuum } });
  expect(full.container.querySelectorAll('.value')).toHaveLength(1);
});

test('compact keeps status and errors of the command flow', async () => {
  fetchMock.mockImplementationOnce(
    async () => new Response(JSON.stringify({ error: { code: 'device_error', message: 'Gerät antwortet nicht' } }), { status: 502, headers: { 'Content-Type': 'application/json' } })
  );
  render(CapabilityControl, { props: { cap: cap(), compact: true } });
  await fireEvent.click(screen.getByRole('switch', { name: 'Haupt' }));
  expect(await screen.findByRole('alert')).toBeTruthy();
});

test('compact and unavailable shows only the label, no input', () => {
  const c = cap({ type: 'number', reported: { value: 1 }, commands: ['set_value'] });
  c.state.availability = 'unavailable';
  render(CapabilityControl, { props: { cap: c, compact: true } });
  expect(screen.getByText('nicht verfügbar')).toBeTruthy();
  expect(screen.queryByRole('spinbutton')).toBeNull();
});

test('compact keeps the flow error after the capability turns unavailable', async () => {
  fetchMock.mockImplementationOnce(
    async () => new Response(JSON.stringify({ error: { code: 'device_error', message: 'Gerät antwortet nicht' } }), { status: 502, headers: { 'Content-Type': 'application/json' } })
  );
  const view = render(CapabilityControl, { props: { cap: cap(), compact: true } });
  await fireEvent.click(screen.getByRole('switch', { name: 'Haupt' }));
  expect(await screen.findByRole('alert')).toBeTruthy();
  const next = cap();
  next.state.availability = 'unavailable';
  await view.rerender({ cap: next, compact: true });
  expect(screen.queryByRole('switch')).toBeNull();
  expect(screen.getByRole('alert')).toBeTruthy();
});

test('compact media player keeps the dashboard grid and drops only the repeated state text', () => {
  const player = cap({
    type: 'media_player',
    reported: { on: true, playing: true, media_title: 'Lied' },
    commands: ['turn_on', 'turn_off', 'play', 'pause']
  });
  const { container } = render(CapabilityControl, { props: { cap: player, compact: true } });
  expect(container.querySelector('.cap')?.classList.contains('compact')).toBe(false);
  expect(screen.queryByText('spielt')).toBeNull();
  expect(screen.getByRole('switch', { name: 'Haupt' }).textContent?.trim()).toBe('');
});

// A button has no state, so the plugin reports none: no "Zustand unbekannt" label (compact or not),
// but "nicht verfügbar" stays.
const button = (availability: 'unknown' | 'unavailable') => {
  const c = cap({ type: 'button', display_type: 'button', commands: ['press'] });
  return { ...c, state: { ...c.state, availability, reported: null } } as Capability;
};

test.each([true, false])('button: no "unknown" label, unavailable stays (compact=%s)', (compact) => {
  const a = render(CapabilityControl, { cap: button('unknown'), compact });
  expect(a.container.querySelector('[data-status="unknown"]')).toBeNull();
  a.unmount();
  const b = render(CapabilityControl, { cap: button('unavailable'), compact });
  expect(b.container.querySelector('[data-status="unavailable"]')).not.toBeNull();
});

test('non-button with unknown state still shows the "unknown" label', () => {
  const c = cap();
  const { container } = render(CapabilityControl, { cap: { ...c, state: { ...c.state, availability: 'unknown', reported: null } } as Capability });
  expect(container.querySelector('[data-status="unknown"]')).not.toBeNull();
});

test('a light without part keeps the whole dashboard control', () => {
  render(CapabilityControl, {
    cap: cap({ type: 'light', reported: { on: true, brightness: 50 }, commands: ['turn_on', 'turn_off', 'set_brightness'] })
  });
  expect(screen.getByText('Helligkeit: 50 %')).toBeTruthy();
  expect(screen.getByRole('switch', { name: 'Haupt' })).toBeTruthy();
});
