// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { goto } from '$app/navigation';
import { locale } from '$lib/i18n';
import Page from './+page.svelte';

vi.mock('$app/navigation', () => ({ goto: vi.fn() }));

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
const list = (id: string, name: string, extra: Record<string, unknown> = {}) => ({
  id,
  name,
  icon: 'mdi:format-list-checks',
  area_id: '',
  person_id: '',
  notify_due: true,
  notify_overdue_time: '18:00',
  level: 'edit',
  open_count: 0,
  overdue_count: 0,
  access: [],
  ...extra
});
let calls: { method: string; url: string; body: unknown }[];

beforeEach(() => {
  locale.set('de');
  calls = [];
  vi.mocked(goto).mockClear();
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      calls.push({ method, url, body: init?.body ? JSON.parse(String(init.body)) : null });
      if (url === '/api/v1/admin/tasks/lists' && method === 'POST') return json(list('new1', 'Garten'), 201);
      if (url === '/api/v1/admin/tasks/lists')
        // Not in name order: the table sorts by name (natural, case-insensitive).
        return json({
          lists: [
            list('l3', 'Liste 10'),
            list('l1', 'putzen', { area_id: 'k', person_id: 'p1', open_count: 5, overdue_count: 2 }),
            list('l2', 'Liste 2', { access: [{ role_id: 'r1', level: 'complete' }, { user_id: 'u1', level: 'edit' }] })
          ]
        });
      if (url === '/api/v1/admin/users') return json({ users: [{ id: 'u1', username: 'anna', display_name: 'Anna', role_ids: [] }] });
      if (url === '/api/v1/admin/roles') return json({ roles: [{ id: 'r1', name: 'Familie', require_2fa: false }] });
      if (url === '/api/v1/admin/areas') return json({ areas: [{ id: 'k', name: 'Küche', position: 0 }] });
      if (url === '/api/v1/admin/persons') return json({ persons: [{ id: 'p1', name: 'Bert' }] });
      return json({}, 404);
    })
  );
});
afterEach(() => vi.unstubAllGlobals());

const rows = () => within(screen.getByRole('table', { name: 'Aufgaben' })).getAllByRole('row').slice(1);
const cells = (i: number) => rows().map((r) => r.querySelectorAll('td')[i].textContent);

test('the lists are sorted by name (natural), with room or person, open tasks and rights', async () => {
  render(Page);
  await screen.findByRole('link', { name: 'putzen' });
  expect(cells(0)).toEqual(['Liste 2', 'Liste 10', 'putzen']);
  expect(cells(1)).toEqual(['', '', 'Küche · Bert']);
  expect(cells(2)).toEqual(['0', '0', '5, davon 2 überfällig']);
  // Users first, then roles; without entries only admins see a list.
  expect(cells(3)).toEqual(['Anna: Bearbeiten, Rolle Familie: Abhaken', 'Nur Admins', 'Nur Admins']);
  expect(screen.getByRole('link', { name: 'Liste 2' }).getAttribute('href')).toBe('/admin/tasks/l2');
  // The name column can be sorted the other way round.
  await fireEvent.click(within(screen.getByRole('table')).getByRole('button', { name: /Name/ }));
  expect(cells(0)).toEqual(['putzen', 'Liste 10', 'Liste 2']);
});

test('a new list is created by name and opens its page', async () => {
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: 'Liste anlegen' }));
  const dialog = screen.getByRole('dialog');
  await fireEvent.input(within(dialog).getByRole('textbox', { name: 'Name' }), { target: { value: 'Garten' } });
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Liste anlegen' }));
  await waitFor(() => expect(goto).toHaveBeenCalledWith('/admin/tasks/new1'));
  expect(calls.find((c) => c.method === 'POST')!.body).toEqual({ name: 'Garten' });
});
