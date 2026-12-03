// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { tick } from 'svelte';
import { locale } from '$lib/i18n';
import { route } from './route-state.svelte';
import Page from './+page.svelte';

vi.mock('$app/state', async () => {
  const { route } = await import('./route-state.svelte');
  return { page: route };
});

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
const pkg = (id: string, name: string, requires: { type: string; id: string }[] = []) => ({
  source: 'official',
  source_name: 'Offiziell',
  source_key_id: 'k',
  insecure_http: false,
  type: 'widget',
  id,
  name: { de: name },
  summary: null,
  description: null,
  author: '',
  license: '',
  homepage: '',
  icon: '',
  screenshots: [],
  rating: null,
  requires,
  latest: { version: '1.0.0', compatible: true, incompatible: '', min_platform: '', released: '', changelog: null },
  compatible: true,
  incompatible: '',
  installed: null,
  update_available: false,
  update_version: ''
});
let installs: unknown[];
let slowA: (() => void) | null;

beforeEach(() => {
  locale.set('de');
  installs = [];
  slowA = null;
  route.params = { source: 'official', type: 'widget', id: 'a' };
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      if (url === '/api/v1/admin/market/packages/official/widget/a') {
        if (slowA) await new Promise<void>((r) => (slowA = r));
        return json(pkg('a', 'Paket A', [{ type: 'widget', id: 'b' }]));
      }
      if (url === '/api/v1/admin/market/packages/official/widget/b') return json(pkg('b', 'Paket B'));
      if (url === '/api/v1/admin/market/packages') return json({ packages: [pkg('a', 'Paket A'), pkg('b', 'Paket B')] });
      if (url === '/api/v1/admin/market/installed' && method === 'POST') {
        installs.push(JSON.parse(String(init!.body)));
        return json({ job_id: 'j1' });
      }
      if (url === '/api/v1/admin/market/jobs/j1') return json({ id: 'j1', step: 'done', done: true, error: '' });
      if (url === '/api/v1/admin/plugins') return json({ plugins: [] });
      if (url === '/api/v1/admin/widgets') return json({ widgets: [] });
      return json({}, 404);
    })
  );
});
afterEach(() => vi.unstubAllGlobals());

test('a dependency link on the same route shows the new package; its buttons act on it', async () => {
  render(Page);
  await screen.findByRole('heading', { name: 'Paket A', level: 1 });
  const link = await screen.findByRole('link', { name: /Paket B/ });
  expect(link.getAttribute('href')).toBe('/admin/marktplatz/entdecken/official/widget/b');
  route.params = { source: 'official', type: 'widget', id: 'b' }; // what following the link does
  await tick();
  await screen.findByRole('heading', { name: 'Paket B', level: 1 });
  expect(screen.queryByRole('heading', { name: 'Paket A', level: 1 })).toBeNull();
  await fireEvent.click(screen.getByRole('button', { name: 'Installieren' }));
  await waitFor(() => expect(installs).toEqual([expect.objectContaining({ type: 'widget', id: 'b' })]));
});

test('a late answer for the previous package does not replace the new one', async () => {
  slowA = () => {};
  render(Page);
  route.params = { source: 'official', type: 'widget', id: 'b' };
  await tick();
  await screen.findByRole('heading', { name: 'Paket B', level: 1 });
  slowA?.(); // A answers now
  await new Promise((r) => setTimeout(r, 20));
  expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Paket B');
});
