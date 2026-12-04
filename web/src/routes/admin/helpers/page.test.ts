// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Page from './+page.svelte';

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
const user = (id: string, name: string) => ({ id, username: name.toLowerCase(), display_name: name, kind: 'person', role_ids: [] });

let persons: Record<string, unknown>[] = [];
let calls: { method: string; url: string; body?: unknown }[] = [];

beforeEach(() => {
  locale.set('de');
  calls = [];
  persons = [
    { id: 'p1', name: 'Anna', user_id: 'u1', present: true, uncertain: false, sources: [] },
    { id: 'p2', name: 'Gast', user_id: '', present: false, uncertain: true, sources: ['c1'] }
  ];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      calls.push({ method, url, body: init?.body ? JSON.parse(String(init.body)) : undefined });
      if (url === '/api/v1/admin/modes') return json({ modes: [] });
      if (method === 'GET' && url === '/api/v1/admin/persons') return json({ persons });
      if (url === '/api/v1/admin/users') return json({ users: [user('u2', 'Ben'), user('u1', 'Anna')] });
      if (url === '/api/v1/admin/devices') return json({ devices: [{ id: 'd1', name: 'Flur', is_group: false, sources: [], capabilities: [{ id: 'c1', name: 'Präsenz' }] }] });
      if (method === 'PATCH') {
        persons = persons.map((p) => (p.id === 'p2' ? { ...p, user_id: 'u2', name: 'Ben' } : p));
        return json({});
      }
      if (method === 'DELETE') {
        persons = persons.filter((p) => !url.endsWith('/' + p.id));
        return new Response(null, { status: 204 });
      }
      return json({ error: { code: 'not_found', message: 'x' } }, 404);
    })
  );
});
afterEach(() => vi.unstubAllGlobals());

test('presence is no helper any more: only persons without a user show up, as "nicht zugeordnet"', async () => {
  render(Page);
  await screen.findByText('Nicht zugeordnete Anwesenheit');
  expect(screen.queryByRole('button', { name: 'Person anlegen' })).toBeNull();
  const rows = () => [...document.querySelectorAll('tbody tr')].map((r) => r.textContent ?? '');
  await waitFor(() => expect(rows().some((r) => r.includes('Gast') && r.includes('Flur / Präsenz') && r.includes('abwesend (unsicher)'))).toBe(true));
  expect(rows().some((r) => r.includes('Anna'))).toBe(false);
});

test('an unassigned person is given to a user without a presence', async () => {
  render(Page);
  await screen.findByText('Nicht zugeordnete Anwesenheit');
  await fireEvent.click(screen.getByRole('button', { name: 'Benutzer zuordnen' }));
  const dialog = await screen.findByRole('dialog');
  const select = within(dialog).getByLabelText('Verknüpfter Benutzer') as HTMLSelectElement;
  expect([...select.options].map((o) => o.textContent)).toEqual(['Ben']); // Anna has one already
  await fireEvent.submit(dialog.querySelector('form')!);
  await waitFor(() => expect(calls.some((c) => c.method === 'PATCH')).toBe(true));
  expect(calls.find((c) => c.method === 'PATCH')).toEqual({ method: 'PATCH', url: '/api/v1/admin/persons/p2', body: { user_id: 'u2' } });
  await waitFor(() => expect(screen.queryByText('Nicht zugeordnete Anwesenheit')).toBeNull());
});
