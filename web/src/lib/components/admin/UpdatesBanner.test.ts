// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import { app } from '$lib/stores/app';
import { systemUpdateAvailable, systemUpdateVersion } from '$lib/systemUpdate';
import { pendingUpdates, type UpdateItem } from '$lib/updates';
import UpdatesBanner from './UpdatesBanner.svelte';

const item = (o: Partial<UpdateItem>): UpdateItem => ({ kind: 'market', type: 'plugin', id: 'x', name: 'X', installed: '1.0.0', available: '1.1.0', ...o });

beforeEach(() => {
  locale.set('de');
  app.set({ me: { is_admin: true } as never, navigation: null, plugins: [], apps: [] });
  systemUpdateAvailable.set(0);
  systemUpdateVersion.set('');
  pendingUpdates.set([]);
});
afterEach(() => vi.unstubAllGlobals());

type Call = { method: string; url: string };

/** A core that accepts updates (jobs end done at once) and answers the reload with an empty list. */
function stub(failJob = false) {
  const calls: Call[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      calls.push({ method, url });
      if (method === 'POST' && url.endsWith('/update')) return new Response('{"job_id":"j1"}', { status: 202 });
      if (url.includes('/admin/market/jobs/')) {
        return new Response(JSON.stringify({ id: 'j1', step: failJob ? 'failed' : 'done', error: failJob ? 'kaputt' : '', done: true }), { status: 200 });
      }
      if (method === 'POST') return new Response('{}', { status: 200 });
      if (url.endsWith('/admin/market/installed')) return new Response('{"installed":[]}', { status: 200 });
      if (url.endsWith('/admin/plugins')) return new Response('{"plugins":[]}', { status: 200 });
      if (url.endsWith('/admin/widgets')) return new Response('{"widgets":[]}', { status: 200 });
      return new Response('{}', { status: 200 });
    })
  );
  return calls;
}

test('hidden without updates and for non-admins', () => {
  const { container, unmount } = render(UpdatesBanner);
  expect(container.querySelector('section')).toBeNull();
  unmount();
  systemUpdateAvailable.set(1);
  pendingUpdates.set([item({})]);
  app.set({ me: { is_admin: false } as never, navigation: null, plugins: [], apps: [] });
  const r = render(UpdatesBanner);
  expect(r.container.querySelector('section')).toBeNull();
});

test('the core row names the version and links to the Aktualisierung page without starting anything', () => {
  const calls = stub();
  systemUpdateAvailable.set(1);
  systemUpdateVersion.set('v0.7.0');
  render(UpdatesBanner);
  expect(screen.getByText('Updates verfügbar')).toBeTruthy();
  expect(screen.getByText('HomeSphere v0.7.0 ist verfügbar')).toBeTruthy();
  expect(screen.getByRole('link', { name: 'Aktualisieren' }).getAttribute('href')).toBe('/admin/update');
  expect(calls).toHaveLength(0);
});

test('without a known version the core row says so in general', () => {
  systemUpdateAvailable.set(1);
  render(UpdatesBanner);
  expect(screen.getByText('Eine neue Version von HomeSphere ist verfügbar')).toBeTruthy();
});

test('a market plugin is updated through the update job, which is followed, then the list reloads', async () => {
  const calls = stub();
  pendingUpdates.set([item({ id: 'demo', name: 'Demo', installed: '1.0.0', available: '1.2.0' })]);
  render(UpdatesBanner);
  expect(screen.getByText('1.0.0 → 1.2.0')).toBeTruthy();
  expect(screen.queryByRole('button', { name: 'Alle aktualisieren' })).toBeNull();
  await fireEvent.click(screen.getByRole('button', { name: 'Aktualisieren' }));
  await waitFor(() => expect(screen.getByText('Demo wurde aktualisiert.')).toBeTruthy());
  expect(calls.some((c) => c.method === 'POST' && c.url.endsWith('/admin/market/installed/plugin/demo/update'))).toBe(true);
  expect(calls.some((c) => c.url.includes('/admin/market/jobs/j1'))).toBe(true);
  await waitFor(() => {
    let list: UpdateItem[] = [];
    pendingUpdates.subscribe((v) => (list = v))();
    expect(list).toEqual([]);
  });
});

test('a GitHub plugin is updated by one request', async () => {
  const calls = stub();
  pendingUpdates.set([item({ kind: 'plugin-github', id: 'gh1', name: 'Hub' })]);
  render(UpdatesBanner);
  await fireEvent.click(screen.getByRole('button', { name: 'Aktualisieren' }));
  await waitFor(() => expect(screen.getByText('Hub wurde aktualisiert.')).toBeTruthy());
  expect(calls.some((c) => c.method === 'POST' && c.url.endsWith('/admin/plugins/gh1/github/update'))).toBe(true);
});

test('a failed job shows the error inline', async () => {
  stub(true);
  pendingUpdates.set([item({ id: 'demo', name: 'Demo' })]);
  render(UpdatesBanner);
  await fireEvent.click(screen.getByRole('button', { name: 'Aktualisieren' }));
  await waitFor(() => expect(screen.getByRole('alert').textContent).toContain('kaputt'));
});

test('"Alle aktualisieren" updates one after the other; rows are sorted by name', async () => {
  const calls = stub();
  pendingUpdates.set([item({ id: 'b', name: 'Zeta' }), item({ id: 'a', name: 'alpha' }), item({ kind: 'widget-github', type: 'widget', id: 'w', name: 'Mitte' })]);
  render(UpdatesBanner);
  const names = screen.getAllByRole('listitem').map((li) => li.querySelector('strong')?.textContent);
  expect(names).toEqual(['alpha', 'Mitte', 'Zeta']);
  await fireEvent.click(screen.getByRole('button', { name: 'Alle aktualisieren' }));
  await waitFor(() => expect(screen.getByText('Zeta wurde aktualisiert.')).toBeTruthy());
  const posts = calls.filter((c) => c.method === 'POST').map((c) => c.url.replace(/^.*\/admin\//, ''));
  expect(posts).toEqual(['market/installed/plugin/a/update', 'widgets/w/github/update', 'market/installed/plugin/b/update']);
});
