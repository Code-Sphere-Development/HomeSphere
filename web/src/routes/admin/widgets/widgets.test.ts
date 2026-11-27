// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Page from './+page.svelte';

const pkg = (id: string, installedAt: string) => ({
  id,
  type: `x-${id}`,
  version: '1.0.0',
  title: { de: id, en: id },
  binding: 'none',
  bytes: 100,
  installed_by: 'admin',
  installed_at: installedAt
});

beforeEach(() => locale.set('de'));
afterEach(() => vi.unstubAllGlobals());

test('"installed at" sorts by time, not by the formatted date text', async () => {
  const body = { widgets: [pkg('neu', '2026-01-10T09:00:00Z'), pkg('alt', '2025-12-20T09:00:00Z')] };
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify(body), { status: 200 })));
  const { container } = render(Page);
  await waitFor(() => expect(screen.getByText('neu')).toBeTruthy());
  await fireEvent.click(screen.getByRole('button', { name: /Installiert am/ }));
  const names = () => [...container.querySelectorAll('tbody tr')].map((r) => r.querySelector('td')?.textContent?.trim());
  expect(names()).toEqual(['alt', 'neu']);
  await fireEvent.click(screen.getByRole('button', { name: /Installiert am/ }));
  expect(names()).toEqual(['neu', 'alt']);
});

test('install from GitHub, see an update, install it', async () => {
  const gh = { repo: 'acme/weather', tag: 'v1.0.0', latest_tag: 'v1.1.0', latest_version: '1.1.0', checked_at: null, last_error: '', update_available: true };
  let list: unknown[] = [];
  const calls: { method: string; url: string; body: unknown }[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      calls.push({ method, url, body: init?.body ? JSON.parse(String(init.body)) : undefined });
      if (url.endsWith('/admin/widgets') && method === 'GET') return new Response(JSON.stringify({ widgets: list }), { status: 200 });
      if (url.endsWith('/admin/widgets/github')) {
        list = [{ ...pkg('weather', '2026-01-10T09:00:00Z'), origin: 'github', github: gh }];
        return new Response(JSON.stringify(list[0]), { status: 200 });
      }
      if (url.endsWith('/github/update')) return new Response(JSON.stringify({ ...pkg('weather', '2026-01-10T09:00:00Z'), version: '1.1.0' }), { status: 200 });
      return new Response('{}', { status: 200 });
    })
  );
  render(Page);
  await fireEvent.input(await screen.findByRole('textbox', { name: 'GitHub-Repository' }), { target: { value: ' acme/weather ' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Installieren' }));
  await waitFor(() => expect(screen.getByText('GitHub · acme/weather')).toBeTruthy());
  expect(calls.find((c) => c.url.endsWith('/admin/widgets/github'))!.body).toEqual({ repo: 'acme/weather', replace: false });
  expect(screen.getByText('1.0.0 → 1.1.0')).toBeTruthy();
  await fireEvent.click(screen.getByRole('button', { name: 'Aktualisieren auf 1.1.0' }));
  await waitFor(() => expect(calls.some((c) => c.method === 'POST' && c.url.endsWith('/admin/widgets/weather/github/update'))).toBe(true));
});
