// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Page from './+page.svelte';

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
let calls: { method: string; url: string; body?: unknown }[];

beforeEach(() => {
  locale.set('de');
  calls = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      calls.push({ method, url, body: init?.body ? JSON.parse(String(init.body)) : undefined });
      if (url === '/api/v1/admin/areas' && method === 'GET')
        return json({
          areas: [
            { id: 'b', name: 'Bad', position: 0, floor_id: 'og' },
            { id: 'k', name: 'Küche', position: 5, floor_id: 'eg' },
            { id: 'g', name: 'Garten', position: 1, floor_id: null }
          ],
          floors: [
            { id: 'eg', name: 'Erdgeschoss', level: 0, icon: '' },
            { id: 'og', name: 'Obergeschoss', level: 1, icon: '' }
          ]
        });
      if (method === 'PATCH') return json({});
      return json({}, 404);
    })
  );
});
afterEach(() => vi.unstubAllGlobals());

test('rooms are grouped by floor (level order), rooms without floor last; no manual order', async () => {
  render(Page);
  await waitFor(() => expect(screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent)).toEqual(['Erdgeschoss', 'Obergeschoss', 'Ohne Etage']));
  expect(screen.queryByRole('button', { name: /nach oben/ })).toBeNull();
});

test('the floor of a room changes right in the list', async () => {
  render(Page);
  const select = (await screen.findByLabelText('Etage: Garten')) as HTMLSelectElement;
  await fireEvent.change(select, { target: { value: 'og' } });
  await waitFor(() => expect(calls.find((c) => c.method === 'PATCH')).toMatchObject({ url: '/api/v1/admin/areas/g', body: { floor_id: 'og' } }));
});
