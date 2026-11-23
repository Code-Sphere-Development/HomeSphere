// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Page from './+page.svelte';

vi.mock('$app/state', () => ({ page: { params: { id: 'r1' }, url: new URL('http://x/admin/roles/r1') } }));
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
const grant = (id: string, target_kind: string, target_id: string, level = 'view') => ({ id, user_id: null, role_id: 'r1', subject_name: 'Familie', target_kind, target_id, level, valid_from: null, valid_until: null });
let posted: unknown;

beforeEach(() => {
  locale.set('de');
  posted = null;
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      if (url === '/api/v1/admin/grants' && method === 'POST') {
        posted = JSON.parse(String(init!.body));
        return json({}, 201);
      }
      if (url.startsWith('/api/v1/admin/grants?role_id=r1'))
        return json({ grants: [grant('g2', 'device', 'd1', 'control'), grant('g1', 'area', 'k'), grant('g0', 'all', '')] });
      if (url === '/api/v1/admin/roles') return json({ roles: [{ id: 'r1', name: 'Familie', require_2fa: true }] });
      if (url === '/api/v1/admin/users')
        return json({
          users: [
            { id: 'u1', username: 'anna', display_name: 'Anna', role_ids: ['r1'] },
            { id: 'u2', username: 'bob', display_name: 'Bob', role_ids: [] }
          ]
        });
      if (url === '/api/v1/admin/areas') return json({ areas: [{ id: 'k', name: 'Küche', position: 0, floor_id: 'eg' }], floors: [{ id: 'eg', name: 'EG', level: 0, icon: '' }] });
      if (url === '/api/v1/admin/devices') return json({ devices: [{ id: 'd1', name: 'Haustür', is_group: false, area_id: null, capabilities: [], sources: [] }] });
      return json({}, 404);
    })
  );
});
afterEach(() => vi.unstubAllGlobals());

test('a role shows its rights (broad to narrow, room with floor) and its members', async () => {
  render(Page);
  await screen.findByRole('heading', { name: 'Familie', level: 1 });
  const table = await screen.findByRole('table', { name: 'Rechte' });
  const targets = within(table).getAllByRole('row').slice(1).map((r) => r.querySelectorAll('td')[1].textContent);
  expect(targets).toEqual(['Alles', 'Küche (EG)', 'Haustür']);
  expect(screen.getByRole('link', { name: 'Anna' }).getAttribute('href')).toBe('/admin/users/u1/effective');
  expect(screen.queryByRole('link', { name: 'Bob' })).toBeNull();
});

test('"Recht hinzufügen" opens the grant dialog with the role fixed', async () => {
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: 'Recht hinzufügen' }));
  const dialog = screen.getByRole('dialog');
  expect(within(dialog).queryByText('Subjekt')).toBeNull(); // no subject choice
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(posted).toMatchObject({ role_id: 'r1', target_kind: 'all', level: 'view' }));
});
