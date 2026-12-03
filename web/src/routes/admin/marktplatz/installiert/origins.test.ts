// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { render, screen, waitFor } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Page from './+page.svelte';

const plugin = (id: string, extra: Record<string, unknown> = {}) => ({
  id,
  name: { de: id, en: id },
  version: '1.0.0',
  builtin: false,
  origin: 'bundled',
  market_source: '',
  enabled: true,
  status: 'ready',
  last_error: '',
  restarts_24h: 0,
  updated_at: null,
  has_config: false,
  ...extra
});
const widget = (id: string, extra: Record<string, unknown> = {}) => ({
  id,
  type: `x-${id}`,
  version: '1.0.0',
  title: { de: id },
  binding: 'none',
  bytes: 1,
  installed_by: 'admin',
  installed_at: '2026-01-01T00:00:00Z',
  origin: 'upload',
  market_source: '',
  ...extra
});
const source = (id: string, name: string, official: boolean) => ({ id, name, official, url: '', public_key: '', key_id: '', enabled: true, prerelease: false, serial: 1, fetched_at: null, checked_at: null, last_error: '', insecure_http: false });

beforeEach(() => locale.set('de'));
afterEach(() => vi.unstubAllGlobals());

function stub() {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      const ok = (b: unknown) => new Response(JSON.stringify(b), { status: 200 });
      if (url.endsWith('/admin/plugins'))
        return ok({
          plugins: [
            plugin('hue'),
            plugin('offi', { origin: 'market', market_source: 'official' }),
            plugin('comm', { origin: 'market', market_source: 'friends' }),
            plugin('gh', { origin: 'github', github: { repo: 'acme/gh', tag: 'v1', latest_tag: 'v1', latest_version: '1.0.0', checked_at: null, last_error: '', update_available: false } }),
            plugin('hand', { origin: 'manual' })
          ]
        });
      if (url.endsWith('/admin/widgets')) return ok({ widgets: [widget('clock')] });
      if (url.endsWith('/admin/market/sources')) return ok({ sources: [source('official', 'HomeSphere', true), source('friends', 'Freunde', false)] });
      if (url.endsWith('/admin/market/installed')) return ok({ installed: [] });
      return ok({});
    })
  );
}

test('every package carries the badge of its origin; unofficial ones get the note, bundled and official ones none', async () => {
  stub();
  const { container } = render(Page);
  await waitFor(() => expect(screen.getByText('Eingebaut')).toBeTruthy());
  const row = (name: string) => [...container.querySelectorAll('tbody tr')].find((r) => r.querySelector('.name-text')?.textContent?.trim().startsWith(name))!;
  const origin = (name: string) => row(name).querySelector('[data-origin]')!;

  expect(origin('hue').getAttribute('data-origin')).toBe('builtin');
  expect(origin('hue').textContent?.trim()).toBe('Eingebaut');
  expect(origin('offi').getAttribute('data-origin')).toBe('official');
  expect(origin('offi').textContent?.trim()).toBe('Offiziell');
  expect(origin('comm').getAttribute('data-origin')).toBe('community');
  expect(origin('comm').textContent).toContain('Community · Freunde');
  expect(origin('gh').getAttribute('data-origin')).toBe('github');
  expect(origin('gh').textContent).toContain('Nicht geprüft · acme/gh');
  expect(origin('hand').getAttribute('data-origin')).toBe('manual');
  expect(origin('clock').textContent).toContain('Manuell hochgeladen');

  // the note: not checked by HomeSphere, runs with the rights of the plugin (the widget runs sandboxed)
  for (const n of ['comm', 'gh', 'hand']) expect(origin(n).textContent).toContain('Nicht von HomeSphere geprüft. Das Plugin läuft mit seinen Rechten');
  expect(origin('clock').textContent).toContain('Nicht von HomeSphere geprüft. Das Widget läuft abgeschottet');
  for (const n of ['hue', 'offi']) expect(origin(n).textContent).not.toContain('geprüft');
});

test('the origin column sorts bundled, official, community, GitHub, manual', async () => {
  stub();
  const { container } = render(Page);
  await waitFor(() => expect(screen.getByText('Eingebaut')).toBeTruthy());
  (screen.getByRole('button', { name: /Herkunft/ }) as HTMLButtonElement).click();
  await waitFor(() => {
    const kinds = [...container.querySelectorAll('tbody tr [data-origin]')].map((e) => e.getAttribute('data-origin'));
    expect(kinds).toEqual(['builtin', 'official', 'community', 'github', 'manual', 'manual']);
  });
});
