// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import { app, formFactor, type Me } from '$lib/stores/app';
import Page from './+page.svelte';

const params = vi.hoisted(() => ({ slug: 'mein', tab: undefined as string | undefined }));
vi.mock('$app/state', () => ({ page: { params } }));
vi.mock('$app/navigation', () => ({ beforeNavigate: vi.fn(), goto: vi.fn() }));
// The content area beside an open sidebar on an iPad in landscape: 735 px for the grid (cells of ~54 px).
vi.mock('$lib/layout/narrow', async (orig) => ({
  ...(await orig<typeof import('$lib/layout/narrow')>()),
  observeContentSize: (on: (s: { gridPx: number; gapPx: number; remPx: number }) => void) => {
    on({ gridPx: 735, gapPx: 8, remPx: 16 });
    return () => {};
  }
}));

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
const calls: { method: string; url: string }[] = [];
const tile = { id: 'w1', type: 'tile', x: 0, y: 0, w: 2, h: 1, capability_id: 'c1' };
const sections = [{ id: 's1', title: '', area_id: '', collapsible: false, widgets: [tile] }];
let withTiles = true;
const layout = () => ({ version: 3, fit: false, tabs: [{ id: 'main', subheader: [], sections: withTiles ? sections : [{ ...sections[0], widgets: [{ ...tile, type: 'energy_chart' }] }] }] });

beforeEach(() => {
  locale.set('de');
  formFactor.set('desktop');
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      calls.push({ method: init?.method ?? 'GET', url });
      if (url.includes('/dashboards/mein')) {
        const dashboard = { id: 'dash1', slug: 'mein', title: 'Mein Dashboard', icon: '', nav_icon: null, show_in_sidebar: true, position: 1, template: null, created_at: '', background: { kind: 'none' } };
        return json({ dashboard, tabs: [{ id: 'main', title: '', icon: '' }], layout: layout(), revision: 1, inherited_from: null });
      }
      if (url.endsWith('/devices')) return json({ devices: [] });
      if (url.includes('/me/navigation')) return json({ items: [], start_dashboard_id: null });
      if (url.endsWith('/admin/areas')) return json({ areas: [], floors: [] });
      return json({ error: { code: 'not_found' } }, 404);
    })
  );
  app.set({ me: { id: 'u1', username: 'u', display_name: 'U', kind: 'human', locale: 'de', is_admin: true, role_ids: [], theme: 'auto', user_theme: null } as Me, navigation: null, plugins: [], apps: [] });
});

afterEach(() => {
  calls.length = 0;
  withTiles = true;
  vi.unstubAllGlobals();
  app.set({ me: null, navigation: null, plugins: [], apps: [] });
});

const layoutGets = () => calls.filter((c) => c.method === 'GET' && c.url.includes('/dashboards/mein')).map((c) => c.url.split('form_factor=')[1]);

test('a desktop with a narrow content area shows the tablet layout of the dashboard', async () => {
  render(Page);
  await screen.findByRole('heading', { name: 'Mein Dashboard' });
  expect(layoutGets()).toEqual(['desktop', 'tablet']);
  expect(calls.filter((c) => c.method !== 'GET')).toEqual([]);
});

test('a desktop layout without tiles that would have to be widened is kept', async () => {
  withTiles = false;
  render(Page);
  await screen.findByRole('heading', { name: 'Mein Dashboard' });
  expect(layoutGets()).toEqual(['desktop']);
});

test("editing keeps the device's own layout: the editor loads desktop and nothing is saved as tablet", async () => {
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: 'Bearbeiten' }));
  expect(await screen.findByRole('toolbar', { name: 'Dashboard bearbeiten' })).toBeTruthy();
  expect(layoutGets()).toContain('desktop');
  await fireEvent.click(screen.getByRole('button', { name: 'Fertig' }));
  await screen.findByRole('button', { name: 'Bearbeiten' });
  expect(calls.filter((c) => c.method === 'PUT')).toEqual([]);
  expect(layoutGets().at(-1)).toBe('tablet');
});
