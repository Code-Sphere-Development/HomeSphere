// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Page from './+page.svelte';

vi.mock('$app/state', () => ({ page: { params: { id: 'l1' }, url: new URL('http://x/admin/tasks/l1') } }));
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
const theList = {
  id: 'l1',
  name: 'Putzplan',
  icon: 'mdi:broom',
  area_id: 'k',
  person_id: '',
  notify_due: true,
  notify_overdue_time: '18:00',
  level: 'edit',
  open_count: 2,
  overdue_count: 1,
  access: [
    { role_id: 'r1', level: 'complete' },
    { user_id: 'u2', level: 'view' }
  ]
};
const task = (id: string, title: string, due_date: string, extra: Record<string, unknown> = {}) => ({
  id,
  list_id: 'l1',
  title,
  notes: '',
  due_date,
  due_time: '',
  assignee_id: '',
  assignee_name: '',
  needs_assignment: false,
  assign_name: '',
  assign_email: '',
  recurrence: null,
  rotation: [],
  done_at: null,
  done_by: '',
  overdue: false,
  recurring: false,
  last_done_at: null,
  last_done_by: '',
  ...extra
});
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
      if (url === '/api/v1/admin/tasks/lists/l1/access' && method === 'PUT') return json({ access: body });
      if (url === '/api/v1/admin/tasks/lists/l1' && method === 'PATCH') return json({ ...theList, ...body });
      if (url === '/api/v1/admin/tasks/lists') return json({ lists: [theList] });
      if (url === '/api/v1/admin/users')
        return json({
          users: [
            { id: 'u2', username: 'bob', display_name: 'Bob', role_ids: [] },
            { id: 'u1', username: 'anna', display_name: 'Anna', role_ids: [] }
          ]
        });
      if (url === '/api/v1/admin/roles') return json({ roles: [{ id: 'r1', name: 'Familie', require_2fa: false }] });
      if (url === '/api/v1/admin/areas') return json({ areas: [{ id: 'k', name: 'Küche', position: 0, floor_id: 'eg' }], floors: [{ id: 'eg', name: 'EG', level: 0, icon: '' }] });
      if (url === '/api/v1/tasks/lists/l1')
        return json({
          list: theList,
          tasks: [task('t2', 'Fenster', ''), task('t1', 'Bad putzen', '2026-11-20', { overdue: true, recurring: true, recurrence: { freq: 'daily', interval: 2, mode: 'fixed' } })],
          today: '2026-11-23',
          next_day_at: '2026-11-24T00:00:00+01:00'
        });
      if (url === '/api/v1/dashboards') return json({ dashboards: [{ id: 'd1', slug: 'aufgaben', title: 'Aufgaben', template: 'todo' }] });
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

test('the rights: users first, then roles; a new right replaces the whole list with a bare array', async () => {
  render(Page);
  await screen.findByRole('heading', { name: 'Putzplan', level: 1 });
  expect(accessRows()).toEqual([
    ['Bob', 'Ansehen'],
    ['Rolle Familie', 'Abhaken']
  ]);
  await fireEvent.click(screen.getByRole('button', { name: 'Recht hinzufügen' }));
  const dialog = screen.getByRole('dialog');
  // Users by name in the picker.
  const picker = within(dialog).getByRole('combobox', { name: 'Benutzer' }) as HTMLSelectElement;
  expect([...picker.querySelectorAll('option')].map((o) => o.textContent)).toEqual(['', 'Anna', 'Bob']);
  await choose(picker, 'u1');
  await choose(within(dialog).getByRole('combobox', { name: 'Stufe' }) as HTMLSelectElement, 'edit');
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  const put = calls.find((c) => c.method === 'PUT')!;
  expect(put.url).toBe('/api/v1/admin/tasks/lists/l1/access');
  expect(put.body).toEqual([
    { user_id: 'u1', level: 'edit' },
    { user_id: 'u2', level: 'view' },
    { role_id: 'r1', level: 'complete' }
  ]);
  expect(accessRows()[0]).toEqual(['Anna', 'Bearbeiten']);
});

test('turning the daily summary off saves an empty time', async () => {
  render(Page);
  await screen.findByRole('heading', { name: 'Putzplan', level: 1 });
  // Read-only on the page; editing happens in a dialog.
  expect(screen.queryByRole('combobox', { name: 'Raum' })).toBeNull();
  await fireEvent.click(screen.getAllByRole('button', { name: 'Bearbeiten' })[0]);
  const dialog = await screen.findByRole('dialog');
  expect((within(dialog).getByRole('combobox', { name: 'Raum' }) as HTMLSelectElement).value).toBe('k');
  await fireEvent.click(screen.getByRole('checkbox', { name: 'Tägliche Sammelmeldung zu überfälligen Aufgaben' }));
  expect(screen.queryByLabelText('Sammelmeldung um')).toBeNull();
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(calls.some((c) => c.method === 'PATCH')).toBe(true));
  expect(calls.find((c) => c.method === 'PATCH')!.body).toEqual({
    name: 'Putzplan',
    icon: 'mdi:broom',
    area_id: 'k',
    person_id: '',
    notify_due: true,
    notify_overdue_time: ''
  });
  await screen.findByRole('status');
});

test('the tasks are shown read-only (overdue first, undated last) with a link to the Aufgaben dashboard', async () => {
  render(Page);
  const table = await screen.findByRole('table', { name: 'Offene Aufgaben' });
  await waitFor(() => expect(within(table).getAllByRole('row')).toHaveLength(3));
  const rows = within(table).getAllByRole('row').slice(1);
  expect(rows.map((r) => r.querySelectorAll('td')[0].textContent)).toEqual(['Bad putzen', 'Fenster']);
  expect(rows[0].querySelectorAll('td')[1].textContent).toBe('überfällig seit 3 Tagen');
  expect(rows[0].querySelectorAll('td')[3].textContent).toBe('Alle 2 Tage');
  expect(rows[1].querySelectorAll('td')[3].textContent).toBe('einmalig');
  // Nothing to tick or edit here.
  expect(within(table).queryAllByRole('button').filter((b) => !b.closest('thead'))).toEqual([]);
  expect((await screen.findByRole('link', { name: 'Im Aufgaben-Dashboard öffnen' })).getAttribute('href')).toBe('/d/aufgaben');
});

test('tasks needing an assignment show what was sent and can be filtered', async () => {
  const base = globalThis.fetch;
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      if (url === '/api/v1/tasks/lists/l1')
        return json({
          list: theList,
          tasks: [
            task('t1', 'Bad putzen', '2026-11-20'),
            task('t2', 'Fenster', '', { needs_assignment: true, assign_name: 'Dora', assign_email: 'dora@example.org', external: true }),
            task('t3', 'Müll', '', { assignee_id: 'u1', assignee_name: 'Anna' })
          ],
          today: '2026-11-23',
          next_day_at: '2026-11-24T00:00:00+01:00'
        });
      return base(url, init);
    })
  );
  render(Page);
  const table = await screen.findByRole('table', { name: 'Offene Aufgaben' });
  await waitFor(() => expect(within(table).getAllByRole('row')).toHaveLength(4));
  const assigneeOf = (title: string) =>
    within(table).getAllByRole('row').find((r) => r.querySelectorAll('td')[0]?.textContent === title)!.querySelectorAll('td')[2].textContent;
  expect(assigneeOf('Fenster')).toBe('Zuweisung nötig (gesendet: Dora <dora@example.org>)');
  expect(assigneeOf('Müll')).toBe('Anna');
  await fireEvent.click(await screen.findByRole('checkbox', { name: /Nur Aufgaben mit nötiger Zuweisung/ }));
  await waitFor(() => expect(within(table).getAllByRole('row')).toHaveLength(2));
  expect(within(table).getAllByRole('row')[1].querySelectorAll('td')[0].textContent).toBe('Fenster');
});
