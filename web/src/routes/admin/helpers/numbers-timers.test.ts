// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Page from './+page.svelte';

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });

let numbers: Record<string, unknown>[] = [];
let timers: Record<string, unknown>[] = [];
let calls: { method: string; url: string; body?: unknown }[] = [];

beforeEach(() => {
  locale.set('de');
  calls = [];
  numbers = [
    { id: 'n2', name: 'Zeta', min: 0, max: 100, step: 5, unit: '%', value: 40 },
    { id: 'n1', name: 'Absenk', min: 10, max: 20, step: 0.5, unit: '°C', value: 17.5 }
  ];
  timers = [
    { id: 't1', name: 'Waschmaschine', duration_seconds: 5400, state: 'active', remaining_seconds: 600, finishes_at: new Date(Date.now() + 600_000).toISOString() },
    { id: 't2', name: 'Ei', duration_seconds: 300, state: 'idle', remaining_seconds: 0, finishes_at: null }
  ];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      calls.push({ method, url, body: init?.body ? JSON.parse(String(init.body)) : undefined });
      if (url === '/api/v1/admin/modes') return json({ modes: [] });
      if (url === '/api/v1/admin/persons') return json({ persons: [] });
      if (url === '/api/v1/admin/users') return json({ users: [] });
      if (url === '/api/v1/admin/devices') return json({ devices: [] });
      if (url === '/api/v1/admin/numbers' && method === 'GET') return json({ numbers });
      if (url === '/api/v1/admin/timers' && method === 'GET') return json({ timers });
      if (method === 'POST' || method === 'PATCH') return json({});
      if (method === 'DELETE') return new Response(null, { status: 204 });
      return json({ error: { code: 'not_found', message: 'x' } }, 404);
    })
  );
});
afterEach(() => vi.unstubAllGlobals());

test('numbers are listed sorted by name with range, step and value', async () => {
  render(Page);
  await screen.findByText('Absenk');
  const table = screen.getByRole('table', { name: 'Zahlen' });
  const body = [...table.querySelectorAll('tbody tr')].map((r) => r.textContent ?? '');
  expect(body).toHaveLength(2);
  expect(body[0]).toContain('Absenk');
  expect(body[0]).toContain('10 °C – 20 °C, Schrittweite 0.5');
  expect(body[0]).toContain('17.5 °C');
  expect(body[1]).toContain('Zeta');
});

test('a number is created in a modal with its bounds, step, unit and initial value', async () => {
  render(Page);
  await screen.findByText('Absenk');
  await fireEvent.click(screen.getByRole('button', { name: 'Zahl anlegen' }));
  const dialog = await screen.findByRole('dialog');
  await fireEvent.input(within(dialog).getByLabelText('Name'), { target: { value: 'Komfort' } });
  await fireEvent.input(within(dialog).getByLabelText('Minimum'), { target: { value: '16' } });
  await fireEvent.input(within(dialog).getByLabelText('Maximum'), { target: { value: '24' } });
  await fireEvent.input(within(dialog).getByLabelText('Schrittweite'), { target: { value: '0.5' } });
  await fireEvent.input(within(dialog).getByLabelText('Einheit'), { target: { value: '°C' } });
  await fireEvent.input(within(dialog).getByLabelText('Anfangswert'), { target: { value: '21' } });
  await fireEvent.submit(dialog.querySelector('form')!);
  await waitFor(() => expect(calls.some((c) => c.method === 'POST')).toBe(true));
  expect(calls.find((c) => c.method === 'POST')).toEqual({
    method: 'POST',
    url: '/api/v1/admin/numbers',
    body: { name: 'Komfort', min: 16, max: 24, step: 0.5, unit: '°C', initial: 21 }
  });
});

test('editing a number sends the changed definition (no initial value)', async () => {
  render(Page);
  await screen.findByText('Absenk');
  const row = screen.getByText('Absenk').closest('tr')!;
  await fireEvent.click(within(row).getByRole('button', { name: 'Bearbeiten' }));
  const dialog = await screen.findByRole('dialog');
  expect(within(dialog).queryByLabelText('Anfangswert')).toBeNull();
  await fireEvent.input(within(dialog).getByLabelText('Maximum'), { target: { value: '22' } });
  await fireEvent.submit(dialog.querySelector('form')!);
  await waitFor(() => expect(calls.some((c) => c.method === 'PATCH')).toBe(true));
  expect(calls.find((c) => c.method === 'PATCH')).toEqual({
    method: 'PATCH',
    url: '/api/v1/admin/numbers/n1',
    body: { name: 'Absenk', min: 10, max: 22, step: 0.5, unit: '°C' }
  });
});

test('timers are listed sorted by name with duration and state; control buttons follow the state', async () => {
  render(Page);
  await screen.findByText('Waschmaschine');
  const table = screen.getByRole('table', { name: 'Timer' });
  const body = [...table.querySelectorAll('tbody tr')];
  expect(body.map((r) => r.querySelector('td')?.textContent)).toEqual(['Ei', 'Waschmaschine']);
  expect(body[1].textContent).toContain('1 h 30 min');
  expect(body[1].textContent).toMatch(/läuft \(noch (9 min 5\d s|10 min)\)/);
  const idle = within(body[0] as HTMLElement);
  expect((idle.getByRole('button', { name: 'Pausieren' }) as HTMLButtonElement).disabled).toBe(true);
  await fireEvent.click(idle.getByRole('button', { name: 'Weitere Aktionen: Ei' }));
  expect(screen.getByRole('menuitem', { name: 'Abbrechen' }).getAttribute('aria-disabled')).toBe('true');
  await fireEvent.keyDown(screen.getByRole('menu'), { key: 'Escape' });
  const running = within(body[1] as HTMLElement);
  expect((running.getByRole('button', { name: 'Pausieren' }) as HTMLButtonElement).disabled).toBe(false);
  await fireEvent.click(running.getByRole('button', { name: 'Pausieren' }));
  await waitFor(() => expect(calls.some((c) => c.url === '/api/v1/admin/timers/t1/pause')).toBe(true));
});

test('a timer is created with hours, minutes and seconds at once', async () => {
  render(Page);
  await screen.findByText('Waschmaschine');
  await fireEvent.click(screen.getByRole('button', { name: 'Timer anlegen' }));
  const dialog = await screen.findByRole('dialog');
  await fireEvent.input(within(dialog).getByLabelText('Name'), { target: { value: 'Tee' } });
  // the form starts with the default of 5 minutes
  expect((within(dialog).getByLabelText('Dauer: Minuten') as HTMLInputElement).value).toBe('5');
  await fireEvent.input(within(dialog).getByLabelText('Dauer: Stunden'), { target: { value: '1' } });
  await fireEvent.input(within(dialog).getByLabelText('Dauer: Minuten'), { target: { value: '30' } });
  await fireEvent.input(within(dialog).getByLabelText('Dauer: Sekunden'), { target: { value: '15' } });
  await fireEvent.submit(dialog.querySelector('form')!);
  await waitFor(() => expect(calls.some((c) => c.method === 'POST')).toBe(true));
  expect(calls.find((c) => c.method === 'POST')).toEqual({ method: 'POST', url: '/api/v1/admin/timers', body: { name: 'Tee', duration_seconds: 5415 } });
});

test('90 minutes stay while typing and carry over to 1 h 30 min when the field is left', async () => {
  render(Page);
  await screen.findByText('Waschmaschine');
  await fireEvent.click(screen.getByRole('button', { name: 'Timer anlegen' }));
  const dialog = await screen.findByRole('dialog');
  const minutes = within(dialog).getByLabelText('Dauer: Minuten') as HTMLInputElement;
  await fireEvent.input(minutes, { target: { value: '90' } });
  expect(minutes.value).toBe('90');
  await fireEvent.blur(minutes);
  await waitFor(() => expect(minutes.value).toBe('30'));
  expect((within(dialog).getByLabelText('Dauer: Stunden') as HTMLInputElement).value).toBe('1');
});

test('deleting a timer asks first', async () => {
  render(Page);
  await screen.findByText('Waschmaschine');
  const row = screen.getByText('Waschmaschine').closest('tr')!;
  await fireEvent.click(within(row).getByRole('button', { name: 'Weitere Aktionen: Waschmaschine' }));
  await fireEvent.click(screen.getByRole('menuitem', { name: 'Löschen' }));
  const dialog = await screen.findByRole('dialog');
  expect(dialog.textContent).toContain('Waschmaschine');
  expect(calls.some((c) => c.method === 'DELETE')).toBe(false);
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Löschen' }));
  await waitFor(() => expect(calls.some((c) => c.method === 'DELETE' && c.url === '/api/v1/admin/timers/t1')).toBe(true));
});
