// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Page from './+page.svelte';

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });

const app = (id: string, name: string, extra: Record<string, unknown> = {}) => ({
  id,
  slug: id,
  name,
  icon: '',
  kind: 'external',
  upstream_url: 'http://10.0.0.5:3001',
  tls_skip_verify: false,
  open_mode: 'frame',
  port: 8100,
  hostname: '',
  catalog_id: '',
  position: 1,
  origin: 'http://home:8100',
  port_busy: false,
  status: 'up',
  access: [],
  ...extra
});

let list: ReturnType<typeof app>[];
let calls: { method: string; url: string; body?: unknown }[];
let createError: Response | null;
let patchError: Response | null;

beforeEach(() => {
  locale.set('de');
  calls = [];
  createError = null;
  patchError = null;
  list = [app('c', 'Charlie', { port_busy: true }), app('a', 'Alpha'), app('k', 'Kuma', { kind: 'installed', catalog_id: 'uptime-kuma', port: 0, hostname: 'kuma.example.org' })];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      const body = init?.body ? JSON.parse(String(init.body)) : undefined;
      calls.push({ method, url, body });
      if (url === '/api/v1/admin/apps' && method === 'GET') return json({ apps: list });
      if (url === '/api/v1/admin/apps' && method === 'POST') return createError ?? json({}, 201);
      if (url.startsWith('/api/v1/admin/apps/') && method === 'PATCH') return patchError ?? json({});
      if (url === '/api/v1/admin/apps/order') return new Response(null, { status: 204 });
      if (url === '/api/v1/admin/users') return json({ users: [] });
      if (url === '/api/v1/admin/roles') return json({ roles: [] });
      if (url === '/api/v1/admin/supervisor') return json({ error: { code: 'supervisor_unavailable', message: 'x' } }, 503);
      return json({}, 404);
    })
  );
});
afterEach(() => vi.unstubAllGlobals());

const names = () => screen.getAllByRole('row').slice(1).map((r) => r.querySelector('td:nth-child(2)')!.textContent!.trim());

test('the table keeps the API order, not an alphabetical one', async () => {
  render(Page);
  await waitFor(() => expect(names()).toEqual(['Charlie', 'Alpha', 'Kuma']));
  expect(screen.getByText('Port belegt')).toBeTruthy();
});

test('up is disabled on the first row, down on the last; a click sends the full id list', async () => {
  render(Page);
  await waitFor(() => expect(names()).toHaveLength(3));
  const ups = screen.getAllByRole('button', { name: 'Nach oben' }) as HTMLButtonElement[];
  const downs = screen.getAllByRole('button', { name: 'Nach unten' }) as HTMLButtonElement[];
  expect(ups.map((b) => b.disabled)).toEqual([true, false, false]);
  expect(downs.map((b) => b.disabled)).toEqual([false, false, true]);
  await fireEvent.click(ups[1]);
  await waitFor(() => expect(calls.find((c) => c.url.endsWith('/order'))?.body).toEqual({ ids: ['a', 'c', 'k'] }));
});

test('an installed app has no delete button but the supervisor hint', async () => {
  render(Page);
  await waitFor(() => expect(names()).toHaveLength(3));
  expect(screen.getAllByText('über Supervisor entfernen')).toHaveLength(1);
  const kumaRow = screen.getAllByRole('row').find((r) => r.textContent!.includes('Kuma'))!;
  expect(kumaRow.textContent).toContain('über Supervisor entfernen');
  const menuItems = async (row: HTMLElement) => {
    await fireEvent.click(within(row).getByRole('button', { name: /^Weitere Aktionen/ }));
    const names = screen.getAllByRole('menuitem').map((m) => m.textContent!.trim());
    await fireEvent.keyDown(screen.getByRole('menu'), { key: 'Escape' });
    return names;
  };
  expect(await menuItems(kumaRow)).toEqual(['Zugriff']);
  const alphaRow = screen.getAllByRole('row').find((r) => r.textContent!.includes('Alpha'))!;
  expect(await menuItems(alphaRow)).toEqual(['Zugriff', 'Löschen']);
});

test('a validation error names the field and shows its message there', async () => {
  createError = json({ error: { code: 'invalid_input', message: 'invalid: upstream_url' } }, 400);
  render(Page);
  await waitFor(() => expect(names()).toHaveLength(3));
  await fireEvent.click(screen.getByRole('button', { name: 'Hinzufügen' }));
  await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Neu' } });
  await fireEvent.input(screen.getByLabelText(/Upstream-Adresse/), { target: { value: 'ftp://x' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  const field = await screen.findByText(/Ungültige Adresse/);
  expect(field.closest('label')?.textContent).toContain('Upstream-Adresse');
  expect(calls.find((c) => c.method === 'POST')?.body).toMatchObject({ name: 'Neu', upstream_url: 'ftp://x', port: 0, hostname: '' });
});

test('the page shows the supervisor hint when there is no supervisor', async () => {
  render(Page);
  await waitFor(() => expect(screen.getByText(/Installieren ist nicht verfügbar/)).toBeTruthy());
});

test('a 409 conflict shows the port or hostname message', async () => {
  createError = json({ error: { code: 'conflict', message: 'port or hostname already in use' } }, 409);
  render(Page);
  await waitFor(() => expect(names()).toHaveLength(3));
  await fireEvent.click(screen.getByRole('button', { name: 'Hinzufügen' }));
  await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Neu' } });
  await fireEvent.input(screen.getByLabelText(/Upstream-Adresse/), { target: { value: 'http://x' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  expect(await screen.findByText('Port oder Hostname wird schon von einer anderen App genutzt.')).toBeTruthy();
});

test('editing sends a PATCH with the changed form and reloads; a field error shows in the dialog', async () => {
  render(Page);
  await waitFor(() => expect(names()).toHaveLength(3));
  const alphaRow = screen.getAllByRole('row').find((r) => r.textContent!.includes('Alpha'))!;
  await fireEvent.click(Array.from(alphaRow.querySelectorAll('button')).find((b) => b.textContent === 'Bearbeiten')!);
  expect((screen.getByLabelText('Name') as HTMLInputElement).value).toBe('Alpha');
  await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Alpha 2' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(calls.find((c) => c.method === 'PATCH')?.url).toBe('/api/v1/admin/apps/a'));
  expect(calls.find((c) => c.method === 'PATCH')?.body).toMatchObject({ name: 'Alpha 2', port: 8100, hostname: '' });
  await waitFor(() => expect(screen.queryByLabelText('Name')).toBeNull());

  patchError = json({ error: { code: 'invalid_input', message: 'invalid: port' } }, 400);
  await fireEvent.click(Array.from(alphaRow.querySelectorAll('button')).find((b) => b.textContent === 'Bearbeiten')!);
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  expect(await screen.findByText(/Ungültiger Port/)).toBeTruthy();
});
