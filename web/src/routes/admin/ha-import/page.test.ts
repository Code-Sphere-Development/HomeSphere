// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { render, screen, waitFor } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import { app } from '$lib/stores/app';
import Page from './+page.svelte';

beforeEach(() => locale.set('de'));
afterEach(() => vi.unstubAllGlobals());

const withPlugins = (ids: string[]) => app.set({ me: { is_admin: true } as never, navigation: null, plugins: ids.map((plugin_id) => ({ plugin_id, name: {}, pages: [], actions: [] })), apps: [] });

test('without the bridge plugin the page only says so, links to the marketplace and asks the core for nothing', () => {
  const f = vi.fn();
  vi.stubGlobal('fetch', f);
  withPlugins(['zigbee']);
  render(Page);
  expect(screen.getByText(/nicht installiert/)).toBeTruthy();
  expect(screen.getByRole('link', { name: 'Zum Marktplatz' }).getAttribute('href')).toBe('/admin/marktplatz/entdecken');
  expect(f).not.toHaveBeenCalled();
});

test('with the bridge plugin the assistant loads the automations', async () => {
  const f = vi.fn(async () => new Response(JSON.stringify({ available: true, reason: '', automations: [] }), { status: 200 }));
  vi.stubGlobal('fetch', f);
  withPlugins(['hass']);
  render(Page);
  await waitFor(() => expect(f).toHaveBeenCalled());
  expect(screen.queryByText(/nicht installiert/)).toBeNull();
});
