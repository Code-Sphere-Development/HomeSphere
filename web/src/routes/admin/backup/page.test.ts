// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Page from './+page.svelte';

beforeEach(() => locale.set('de'));
afterEach(() => vi.unstubAllGlobals());

const SETTINGS = { backup_schedule: '03:00', backup_keep: 7, backup_target_dir: '' };

function stub() {
  const calls: { method: string; url: string; body: unknown }[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      const body = init?.body ? JSON.parse(String(init.body)) : undefined;
      calls.push({ method, url, body });
      if (url.endsWith('/admin/backups')) return new Response(JSON.stringify({ backups: [] }), { status: 200 });
      if (url.endsWith('/admin/settings') && method === 'GET') return new Response(JSON.stringify({ settings: SETTINGS }), { status: 200 });
      if (url.endsWith('/admin/settings')) return new Response(JSON.stringify({ settings: { ...SETTINGS, ...(body as object) } }), { status: 200 });
      return new Response('{}', { status: 200 });
    })
  );
  return calls;
}

test('backup plan: readable summary, edited in a dialog and saved through the settings API', async () => {
  const calls = stub();
  render(Page);
  await screen.findByText('täglich 03:00, 7 behalten');
  const plan = screen.getByRole('region', { name: 'Sicherungsplan' });
  expect(within(plan).queryByRole('textbox')).toBeNull(); // nothing editable on the page itself
  await fireEvent.click(within(plan).getByRole('button', { name: 'Bearbeiten' }));
  const dialog = screen.getByRole('dialog');
  await fireEvent.input(within(dialog).getByLabelText(/Tägliche Sicherung um/), { target: { value: '04:30' } });
  await fireEvent.input(within(dialog).getByLabelText(/Aufzubewahrende Sicherungen/), { target: { value: '14' } });
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(calls.some((c) => c.method === 'PATCH')).toBe(true));
  expect(calls.find((c) => c.method === 'PATCH')!.body).toEqual({ backup_schedule: '04:30', backup_keep: 14 });
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  expect(screen.getByText('täglich 04:30, 14 behalten')).toBeTruthy();
});

test('backup plan: invalid values are not sent', async () => {
  const calls = stub();
  render(Page);
  await screen.findByText('täglich 03:00, 7 behalten');
  await fireEvent.click(within(screen.getByRole('region', { name: 'Sicherungsplan' })).getByRole('button', { name: 'Bearbeiten' }));
  const dialog = screen.getByRole('dialog');
  await fireEvent.input(within(dialog).getByLabelText(/Aufzubewahrende Sicherungen/), { target: { value: 'viele' } });
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Speichern' }));
  expect(await within(dialog).findByText('Bitte eine ganze Zahl eingeben.')).toBeTruthy();
  expect(calls.some((c) => c.method === 'PATCH')).toBe(false);
});

test('backup plan: switched off reads as such', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      if (url.endsWith('/admin/backups')) return new Response(JSON.stringify({ backups: [] }), { status: 200 });
      if (url.endsWith('/admin/settings')) return new Response(JSON.stringify({ settings: { ...SETTINGS, backup_schedule: '' } }), { status: 200 });
      return new Response('{}', { status: 200 });
    })
  );
  render(Page);
  expect(await screen.findByText('keine automatische Sicherung, 7 behalten')).toBeTruthy();
});
