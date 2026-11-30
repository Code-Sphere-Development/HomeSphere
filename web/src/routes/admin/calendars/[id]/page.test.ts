// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Page from './+page.svelte';

vi.mock('$app/state', () => ({ page: { params: { id: 'c1' }, url: new URL('http://x/admin/calendars/c1') } }));
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
const calendar = { id: 'c1', source_id: 's1', url: 'https://cloud.example.org/dav/family/', name: 'Familie', color: '', writable: true };
let calls: { method: string; url: string; body: unknown }[];

beforeEach(() => {
  locale.set('de');
  calls = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      const body = init?.body ? JSON.parse(String(init.body)) : null;
      calls.push({ method, url, body });
      if (url === '/api/v1/admin/calendars/c1/access' && method === 'PUT') return json({ access: body });
      if (url === '/api/v1/admin/calendars/c1/access')
        return json({
          access: [
            { role_id: 'r1', level: 'edit' },
            { user_id: 'u2', level: 'view' }
          ]
        });
      if (url === '/api/v1/admin/calendars/c1' && method === 'PATCH') return json({ ...calendar, ...body });
      if (url === '/api/v1/admin/calendars/sources') return json({ sources: [{ id: 's1', kind: 'caldav', name: 'Nextcloud', url: 'x', username: '', has_secret: true, interval_min: 15, last_sync_at: null, last_error: '', calendars: [calendar] }] });
      if (url === '/api/v1/admin/users')
        return json({
          users: [
            { id: 'u2', username: 'bob', display_name: 'Bob', role_ids: [] },
            { id: 'u1', username: 'anna', display_name: 'Anna', role_ids: [] }
          ]
        });
      if (url === '/api/v1/admin/roles') return json({ roles: [{ id: 'r1', name: 'Familie', require_2fa: false }] });
      return json({}, 404);
    })
  );
});
afterEach(() => vi.unstubAllGlobals());

// happy-dom does not know :checked on options, which Svelte's select binding reads.
const choose = async (select: HTMLSelectElement, value: string) => {
  const orig = select.querySelector.bind(select);
  select.querySelector = ((q: string) => (q === ':checked' ? [...select.options].find((o) => o.value === value) : orig(q))) as typeof select.querySelector;
  await fireEvent.change(select, { target: { value } });
};
const accessRows = () =>
  within(screen.getByRole('table', { name: 'Rechte' }))
    .getAllByRole('row')
    .slice(1)
    .map((r) => [...r.querySelectorAll('td')].slice(0, 2).map((c) => c.textContent));

test('access table saves: users first, then roles; the whole list goes as a bare array', async () => {
  render(Page);
  await screen.findByRole('heading', { name: 'Familie', level: 1 });
  expect(accessRows()).toEqual([
    ['Bob', 'Ansehen'],
    ['Rolle Familie', 'Bearbeiten']
  ]);
  await fireEvent.click(screen.getByRole('button', { name: 'Recht hinzufügen' }));
  const dialog = screen.getByRole('dialog');
  const picker = within(dialog).getByRole('combobox', { name: 'Benutzer' }) as HTMLSelectElement;
  expect([...picker.querySelectorAll('option')].map((o) => o.textContent)).toEqual(['', 'Anna', 'Bob']);
  await choose(picker, 'u1');
  await choose(within(dialog).getByRole('combobox', { name: 'Stufe' }) as HTMLSelectElement, 'edit');
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  const put = calls.find((c) => c.method === 'PUT')!;
  expect(put.url).toBe('/api/v1/admin/calendars/c1/access');
  expect(put.body).toEqual([
    { user_id: 'u1', level: 'edit' },
    { user_id: 'u2', level: 'view' },
    { role_id: 'r1', level: 'edit' }
  ]);
  expect(accessRows()[0]).toEqual(['Anna', 'Bearbeiten']);
});

test('removing a right sends the list without it', async () => {
  render(Page);
  await screen.findByRole('heading', { name: 'Familie', level: 1 });
  const row = within(screen.getByRole('table', { name: 'Rechte' })).getAllByRole('row')[1];
  await fireEvent.click(within(row).getByRole('button', { name: 'Löschen' }));
  await fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Löschen' }));
  await waitFor(() => expect(calls.some((c) => c.method === 'PUT')).toBe(true));
  expect(calls.find((c) => c.method === 'PUT')!.body).toEqual([{ role_id: 'r1', level: 'edit' }]);
});

test('name and colour are edited in a dialog; "automatisch" sends an empty colour', async () => {
  render(Page);
  await screen.findByRole('heading', { name: 'Familie', level: 1 });
  expect(screen.queryByRole('textbox', { name: 'Name' })).toBeNull();
  await fireEvent.click(screen.getAllByRole('button', { name: 'Bearbeiten' })[0]);
  let dialog = screen.getByRole('dialog');
  await fireEvent.input(within(dialog).getByRole('textbox', { name: 'Name' }), { target: { value: 'Familie & Freunde' } });
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(calls.some((c) => c.method === 'PATCH')).toBe(true));
  expect(calls.find((c) => c.method === 'PATCH')!.body).toEqual({ name: 'Familie & Freunde', color: '' });
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  await fireEvent.click(screen.getAllByRole('button', { name: 'Bearbeiten' })[0]);
  dialog = screen.getByRole('dialog');
  await fireEvent.click(within(dialog).getByRole('checkbox', { name: 'Automatisch (aus der Palette)' }));
  await fireEvent.input(within(dialog).getByLabelText('Farbe'), { target: { value: '#ff0000' } });
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(calls.filter((c) => c.method === 'PATCH')).toHaveLength(2));
  expect(calls.filter((c) => c.method === 'PATCH')[1].body).toEqual({ name: 'Familie & Freunde', color: '#ff0000' });
});
