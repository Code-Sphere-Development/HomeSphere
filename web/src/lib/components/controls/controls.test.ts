// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import type { Capability } from '$lib/devices';
import CapabilityControl from './CapabilityControl.svelte';

// What the server lists per type (internal/devices commandTable).
const COMMANDS: Record<string, string[]> = {
  switch: ['turn_on', 'turn_off', 'toggle'],
  light: ['turn_on', 'turn_off', 'toggle', 'set_brightness', 'set_color_temp', 'set_color'],
  lock: ['lock', 'unlock'],
  alarm: ['arm_home', 'arm_away', 'arm_night', 'disarm']
};

function cap(over: Partial<Capability> & { reported?: unknown; availability?: string; pending?: boolean } = {}): Capability {
  const { reported = { on: false }, availability = 'available', pending = false, ...rest } = over;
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
      reported,
      reported_at: null,
      desired: null,
      desired_at: null,
      pending,
      unconfirmed: false
    },
    commands: COMMANDS[rest.type ?? 'switch'] ?? [],
    ...rest
  };
}

function lock(over: Partial<Capability> = {}): Capability {
  return cap({ type: 'lock', display_type: 'lock', security_relevant: true, reported: { locked: true }, ...over });
}

let fetchMock: ReturnType<typeof vi.fn>;

function reply(status: number, body: unknown) {
  fetchMock.mockImplementationOnce(
    async () => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
  );
}

function sentBodies(): Record<string, unknown>[] {
  return fetchMock.mock.calls.map(([, init]) => JSON.parse((init as RequestInit).body as string));
}

beforeEach(() => {
  locale.set('de');
  fetchMock = vi.fn(
    async () =>
      new Response(JSON.stringify({ pending: true, skipped: [] }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' }
      })
  );
  vi.stubGlobal('fetch', fetchMock);
});

afterEach(() => {
  vi.unstubAllGlobals();
});

async function completeSlider(slider: HTMLElement) {
  for (let i = 0; i < 10; i++) await fireEvent.keyDown(slider, { key: 'ArrowRight' });
}

test('lock control never sends command on single tap', async () => {
  render(CapabilityControl, { cap: lock() });
  const slider = screen.getByRole('slider');

  // Tapping, clicking, a pointer press without sliding, Enter, Space and End
  // trigger nothing; neither does any button of the control.
  await fireEvent.click(slider);
  await fireEvent.pointerDown(slider, { clientX: 5, pointerId: 1 });
  await fireEvent.pointerUp(slider, { clientX: 5, pointerId: 1 });
  for (const key of ['Enter', ' ', 'End']) await fireEvent.keyDown(slider, { key });
  for (const b of screen.queryAllByRole('button')) await fireEvent.click(b);
  expect(fetchMock).not.toHaveBeenCalled();

  // Half way and letting go (focus lost) springs back.
  for (let i = 0; i < 5; i++) await fireEvent.keyDown(slider, { key: 'ArrowRight' });
  await fireEvent.blur(slider);
  expect(slider.getAttribute('aria-valuenow')).toBe('0');
  expect(fetchMock).not.toHaveBeenCalled();

  // Sliding all the way sends the command, with confirm:true.
  await completeSlider(slider);
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  expect(fetchMock.mock.calls[0][0]).toBe('/api/v1/capabilities/c1/command');
  expect(sentBodies()[0]).toEqual({ name: 'unlock', args: {}, confirm: true });
});

test('pin dialog shown when require_pin', async () => {
  render(CapabilityControl, { cap: lock({ require_pin: true }) });
  await completeSlider(screen.getByRole('slider'));
  const dialog = await screen.findByRole('dialog');
  expect(dialog).toBeTruthy();
  expect(fetchMock).not.toHaveBeenCalled();

  // A wrong PIN keeps the dialog open with a message.
  reply(403, { error: { code: 'pin_invalid', message: 'PIN missing or wrong' } });
  await fireEvent.input(screen.getByLabelText('PIN'), { target: { value: '0000' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Bestätigen' }));
  await screen.findByText('Die PIN ist falsch.');
  expect(screen.getByRole('dialog')).toBeTruthy();

  await fireEvent.input(screen.getByLabelText('PIN'), { target: { value: '1234' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Bestätigen' }));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2));
  expect(sentBodies()[1]).toEqual({ name: 'unlock', args: {}, confirm: true, pin: '1234' });
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
});

test('account lock after wrong PINs is shown clearly', async () => {
  render(CapabilityControl, { cap: lock({ require_pin: true }) });
  await completeSlider(screen.getByRole('slider'));
  reply(423, { error: { code: 'account_locked', message: 'locked' } });
  await fireEvent.input(await screen.findByLabelText('PIN'), { target: { value: '9999' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Bestätigen' }));
  await screen.findByText(/vorübergehend gesperrt/);
});

test('alarm needs the slider too; choosing a mode sends nothing', async () => {
  render(CapabilityControl, {
    cap: cap({ type: 'alarm', display_type: 'alarm', security_relevant: true, reported: { mode: 'disarmed' } })
  });
  await fireEvent.click(screen.getByLabelText('Abwesend scharf'));
  for (const b of screen.queryAllByRole('button')) await fireEvent.click(b);
  expect(fetchMock).not.toHaveBeenCalled();
  await completeSlider(screen.getByRole('slider'));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  expect(sentBodies()[0]).toEqual({ name: 'arm_away', args: {}, confirm: true });
});

test('unavailable state shows text label, not only color', () => {
  const { container } = render(CapabilityControl, { cap: cap({ availability: 'unavailable' }) });
  const label = screen.getByText('nicht verfügbar');
  expect(label.closest('[data-status="unavailable"]')?.querySelector('svg')).toBeTruthy();
  for (const el of container.querySelectorAll('button, input, select')) {
    expect((el as HTMLButtonElement).disabled).toBe(true);
  }
});

test('read-only widget has disabled controls', async () => {
  const { container } = render(CapabilityControl, {
    cap: cap({ type: 'light', display_type: 'light', reported: { on: true, brightness: 50 } }),
    readOnly: true
  });
  const controls = container.querySelectorAll('button, input, select');
  expect(controls.length).toBeGreaterThan(0);
  for (const el of controls) expect((el as HTMLButtonElement).disabled).toBe(true);
  expect(screen.getByText('nur lesen')).toBeTruthy();
  await fireEvent.click(screen.getByRole('switch'));
  expect(fetchMock).not.toHaveBeenCalled();
});

test('view level alone is read-only too', () => {
  const { container } = render(CapabilityControl, { cap: cap({ level: 'view' }) });
  for (const el of container.querySelectorAll('button, input, select')) {
    expect((el as HTMLButtonElement).disabled).toBe(true);
  }
});

test('pending state shows "wird geschaltet…" until reported', async () => {
  const { rerender } = render(CapabilityControl, { cap: cap({ pending: true, reported: { on: false } }) });
  expect(screen.getByText('wird geschaltet…')).toBeTruthy();
  await rerender({ cap: cap({ pending: false, reported: { on: true } }) });
  expect(screen.queryByText('wird geschaltet…')).toBeNull();

  // After an accepted command it shows at once, until the next state arrives.
  await fireEvent.click(screen.getByRole('switch'));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  expect(sentBodies()[0]).toEqual({ name: 'turn_off', args: {}, confirm: false });
  await screen.findByText('wird geschaltet…');
  await rerender({ cap: cap({ pending: false, reported: { on: false } }) });
  expect(screen.queryByText('wird geschaltet…')).toBeNull();
});

test('group shows "3 von 5 an"', async () => {
  render(CapabilityControl, {
    cap: cap({ reported: { on: true, on_count: 3, member_count: 5 } }),
    isGroup: true
  });
  expect(screen.getByText('3 von 5 an')).toBeTruthy();

  // Skipped members are reported in a notice.
  reply(200, { pending: true, skipped: ['x', 'y'] });
  await fireEvent.click(screen.getByRole('switch'));
  await screen.findByText('2 Mitglieder wurden übersprungen (keine Berechtigung oder nicht erreichbar).');
});

test('light group offers brightness, colour and colour temperature and sends them to the group', async () => {
  render(CapabilityControl, {
    cap: cap({ type: 'light', display_type: 'light', reported: { on: true, on_count: 2, member_count: 4 } }),
    isGroup: true
  });
  expect(screen.getByText('2 von 4 an')).toBeTruthy();
  // No reported values: defaults, never NaN.
  expect(screen.getByText('Helligkeit')).toBeTruthy();
  expect(document.body.textContent).not.toContain('NaN');
  const color = document.querySelector('input[type=color]') as HTMLInputElement;
  expect(color).toBeTruthy();
  reply(200, { pending: true });
  await fireEvent.change(color, { target: { value: '#ff0000' } });
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  expect(sentBodies()[0]).toEqual({ name: 'set_color', args: { rgb: '#ff0000' }, confirm: false });
  // The last commanded colour stays shown.
  expect(screen.getByText('#FF0000')).toBeTruthy();
});

test('light group only shows the commands the server lists', () => {
  render(CapabilityControl, {
    cap: cap({ type: 'light', display_type: 'light', commands: ['turn_on', 'turn_off', 'set_brightness'], reported: { on: false, on_count: 0, member_count: 2 } }),
    isGroup: true
  });
  expect(document.querySelector('input[type=color]')).toBeNull();
  expect(document.querySelector('input[type=range]')).toBeTruthy();
});

test('switch group stays a plain switch', () => {
  render(CapabilityControl, { cap: cap({ reported: { on: false, on_count: 0, member_count: 2 } }), isGroup: true });
  expect(document.querySelector('input[type=range]')).toBeNull();
  expect(screen.getByText('0 von 2 an')).toBeTruthy();
});

test('security relevant non-lock capability asks for confirmation first', async () => {
  render(CapabilityControl, { cap: cap({ security_relevant: true }) });
  await fireEvent.click(screen.getByRole('switch'));
  expect(fetchMock).not.toHaveBeenCalled();
  await screen.findByRole('dialog');
  await fireEvent.click(screen.getByRole('button', { name: 'Ausführen' }));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  expect(sentBodies()[0]).toEqual({ name: 'turn_on', args: {}, confirm: true });
});

test('holding the arrow key completes the slider once; releasing re-arms it', async () => {
  render(CapabilityControl, { cap: lock() });
  const slider = screen.getByRole('slider');
  for (let i = 0; i < 25; i++) await fireEvent.keyDown(slider, { key: 'ArrowRight', repeat: i > 0 });
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  await new Promise((r) => setTimeout(r, 0));
  for (let i = 0; i < 5; i++) await fireEvent.keyDown(slider, { key: 'ArrowRight', repeat: true });
  expect(fetchMock).toHaveBeenCalledTimes(1);
  await fireEvent.keyUp(slider, { key: 'ArrowRight' });
  await completeSlider(slider);
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2));
});

test('keyboard progress springs back after a pause', async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
  try {
    render(CapabilityControl, { cap: lock() });
    const slider = screen.getByRole('slider');
    for (let i = 0; i < 5; i++) await fireEvent.keyDown(slider, { key: 'ArrowRight' });
    expect(slider.getAttribute('aria-valuenow')).toBe('50');
    vi.advanceTimersByTime(1000);
    await fireEvent.keyDown(slider, { key: 'ArrowRight' }); // input restarts the pause
    vi.advanceTimersByTime(1000);
    await Promise.resolve();
    expect(slider.getAttribute('aria-valuenow')).toBe('60');
    vi.advanceTimersByTime(600);
    await Promise.resolve();
    expect(slider.getAttribute('aria-valuenow')).toBe('0');
    for (let i = 0; i < 4; i++) await fireEvent.keyDown(slider, { key: 'ArrowRight' });
    expect(fetchMock).not.toHaveBeenCalled();
  } finally {
    vi.useRealTimers();
  }
});

test('dragging the handle to the end completes, a short drag does not', async () => {
  const rect = vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue({
    x: 0, y: 0, top: 0, left: 0, right: 250, bottom: 44, width: 250, height: 44, toJSON: () => ({})
  } as DOMRect);
  try {
    render(CapabilityControl, { cap: lock() });
    const slider = screen.getByRole('slider');
    await fireEvent.pointerDown(slider, { clientX: 0, pointerId: 1 });
    await fireEvent.pointerMove(slider, { clientX: 120, pointerId: 1 }); // 60 %
    await fireEvent.pointerUp(slider, { clientX: 120, pointerId: 1 });
    expect(slider.getAttribute('aria-valuenow')).toBe('0');
    expect(fetchMock).not.toHaveBeenCalled();
    await fireEvent.pointerDown(slider, { clientX: 0, pointerId: 2 });
    await fireEvent.pointerMove(slider, { clientX: 200, pointerId: 2 }); // 100 % of the 200 px travel
    await fireEvent.pointerUp(slider, { clientX: 200, pointerId: 2 });
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
    expect(sentBodies()[0]).toEqual({ name: 'unlock', args: {}, confirm: true });
  } finally {
    rect.mockRestore();
  }
});

test('a state arriving before the command answer is not overwritten by "wird geschaltet…"', async () => {
  let answer: (r: Response) => void = () => {};
  fetchMock.mockImplementationOnce(() => new Promise<Response>((resolve) => (answer = resolve)));
  const { rerender } = render(CapabilityControl, { cap: cap({ reported: { on: false } }) });
  await fireEvent.click(screen.getByRole('switch'));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  // The confirmation (pending:false) is faster than the HTTP answer.
  await rerender({ cap: cap({ pending: false, reported: { on: true } }) });
  answer(new Response(JSON.stringify({ pending: true, skipped: [] }), { status: 200 }));
  await waitFor(() => expect(screen.getByRole('switch').hasAttribute('disabled')).toBe(false));
  expect(screen.queryByText('wird geschaltet…')).toBeNull();
});

test('only commands offered by the server are shown', () => {
  const { container } = render(CapabilityControl, {
    cap: cap({ type: 'light', display_type: 'light', reported: { on: true, brightness: 50 }, commands: ['turn_on', 'turn_off'] })
  });
  expect(container.querySelector('input[type="range"]')).toBeNull();
  expect((screen.getByRole('switch') as HTMLButtonElement).disabled).toBe(false);
  render(CapabilityControl, { cap: cap({ type: 'button', display_type: 'button', commands: [] }) });
  expect(screen.queryByRole('button', { name: 'Auslösen' })).toBeNull();
});

test('a lock that can unlatch has a slider of its own for "open"', async () => {
  render(CapabilityControl, { cap: lock({ commands: ['lock', 'unlock', 'open'] }) });
  const sliders = screen.getAllByRole('slider');
  expect(sliders).toHaveLength(2);
  const open = screen.getByRole('slider', { name: 'Zum Öffnen schieben' });
  await completeSlider(open);
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  expect(sentBodies()[0]).toEqual({ name: 'open', args: {}, confirm: true });
});

test('vacuum shows the plugin text, then a built-in text, then the raw state', () => {
  const vac = (state: string, attributes: Record<string, unknown> = {}) =>
    cap({ type: 'vacuum', display_type: 'vacuum', reported: { state }, attributes, commands: ['start', 'pause'] });
  const { unmount } = render(CapabilityControl, { props: { cap: vac('washing_paused', { value_labels: { washing_paused: 'Waschen pausiert' } }) } });
  expect(screen.getByText('Waschen pausiert')).toBeTruthy();
  unmount();
  const second = render(CapabilityControl, { props: { cap: vac('docked') } });
  expect(screen.getByText('in der Station')).toBeTruthy();
  second.unmount();
  render(CapabilityControl, { props: { cap: vac('something_new') } });
  expect(screen.getByText('something_new')).toBeTruthy();
});

test('a time text gets a time picker and is sent once on leaving the field', async () => {
  const pattern = '^([01][0-9]|2[0-3]):[0-5][0-9]$';
  render(CapabilityControl, {
    props: {
      cap: cap({
        type: 'text',
        display_type: 'time',
        reported: { value: '22:00' },
        attributes: { min_length: 5, max_length: 5, pattern },
        commands: ['set_value']
      })
    }
  });
  const input = screen.getByLabelText('Uhrzeit') as HTMLInputElement;
  expect(input.type).toBe('time');
  expect(input.value).toBe('22:00');
  expect(screen.queryByRole('button', { name: 'Senden' })).toBeNull();
  await fireEvent.input(input, { target: { value: '23:00' } });
  await fireEvent.input(input, { target: { value: '23:30' } });
  expect(fetchMock).not.toHaveBeenCalled();
  await fireEvent.blur(input);
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  expect(sentBodies()[0]).toMatchObject({ name: 'set_value', args: { value: '23:30' } });
  await fireEvent.blur(input);
  expect(fetchMock).toHaveBeenCalledTimes(1);
});
