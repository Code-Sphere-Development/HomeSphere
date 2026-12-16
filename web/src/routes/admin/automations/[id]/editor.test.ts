// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { render, screen } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import { app } from '$lib/stores/app';
import Page from './+page.svelte';

vi.mock('$app/navigation', () => ({ goto: vi.fn(), beforeNavigate: vi.fn() }));
vi.mock('$app/state', () => ({ page: { url: new URL('http://x/admin/automations/new'), params: { id: 'new' } } }));

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });

beforeEach(() => {
  locale.set('de');
  app.set({ me: { id: 'u1', is_admin: true } as never, navigation: null, plugins: [], apps: [] });
  vi.stubGlobal('fetch', vi.fn(async () => json({}, 404)));
});
afterEach(() => vi.unstubAllGlobals());

test('the editor of a new rule has no owner field; the advanced settings keep the run mode', async () => {
  render(Page);
  expect(await screen.findByLabelText(/Ablauf-Modus/)).toBeTruthy();
  expect(screen.queryByLabelText(/Besitzer/)).toBeNull();
  expect(screen.queryByText(/Besitzer/)).toBeNull();
  expect(screen.queryByText(/mit den Rechten dieses Benutzers/)).toBeNull();
});
