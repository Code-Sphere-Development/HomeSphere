// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Page from './+page.svelte';

const src = (id: string, name: string, extra: Record<string, unknown> = {}) => ({
  id,
  name,
  url: `https://${id}.example/`,
  public_key: 'smarthome-market-v1:AAAA',
  key_id: '0123456789abcdef',
  enabled: true,
  prerelease: false,
  official: false,
  serial: 3,
  fetched_at: '2026-11-20T10:00:00Z',
  checked_at: '2026-11-20T10:00:00Z',
  last_error: '',
  insecure_http: false,
  ...extra
});

beforeEach(() => locale.set('de'));
afterEach(() => vi.unstubAllGlobals());

const noUnofficial = { github: [], manual: [] };
const stub = (sources: unknown[], unofficial: unknown = noUnofficial) =>
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      const body = String(url).includes('/sources/unofficial') ? unofficial : { sources };
      return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } });
    })
  );

test('official source first, then by name; status and HTTP as words', async () => {
  stub([src('b', 'Beta', { insecure_http: true, url: 'http://b.example/' }), src('o', 'Zentrale', { official: true }), src('a', 'Alpha', { last_error: 'signature invalid' })]);
  const { container } = render(Page);
  await waitFor(() => expect(screen.getByText('Alpha')).toBeTruthy());
  const names = [...container.querySelectorAll('tbody tr')].map((r) => r.querySelector('td .name')?.textContent);
  expect(names).toEqual(['Zentrale', 'Alpha', 'Beta']);
  expect(screen.getByText('Offiziell')).toBeTruthy();
  expect(screen.getByText('HTTP')).toBeTruthy();
  expect(screen.getByText('Fehler')).toBeTruthy();
  expect(screen.getByText('signature invalid')).toBeTruthy();
});

test('insecure http hint shown while the address uses http', async () => {
  stub([]);
  render(Page);
  await waitFor(() => expect(screen.getByText('Noch keine Quelle eingerichtet.')).toBeTruthy());
  await fireEvent.click(screen.getByRole('button', { name: 'Quelle hinzufügen' }));
  const url = screen.getByLabelText(/^Adresse/) as HTMLInputElement;
  await fireEvent.input(url, { target: { value: 'https://market.example/' } });
  expect(screen.queryByText(/Diese Adresse nutzt HTTP/)).toBeNull();
  await fireEvent.input(url, { target: { value: 'http://192.168.1.5:8000/' } });
  expect(screen.getByText(/Diese Adresse nutzt HTTP/)).toBeTruthy();
});

const pkg = (type: string, id: string, name: string, extra: Record<string, unknown> = {}) => ({ type, id, name, version: '1.0.0', update_available: false, ...extra });

test('GitHub repositories are listed as unreviewed sources with packages, sorted by name', async () => {
  stub([], {
    github: [
      { repo: 'acme/alpha', owner: 'acme', url: 'https://github.com/acme/alpha', checked_at: '2026-11-20T10:00:00Z', updated_at: '2026-11-19T10:00:00Z', packages: [pkg('plugin', 'a', 'Alpha-Plugin', { update_available: true, latest_version: '2.0.0' }), pkg('widget', 'w', 'Wetter')] },
      { repo: 'zed/other', owner: 'zed', url: 'https://github.com/zed/other', packages: [pkg('plugin', 'o', 'Other')] }
    ],
    manual: [pkg('widget', 'up', 'Hochgeladen')]
  });
  const { container } = render(Page);
  await waitFor(() => expect(screen.getByText('acme/alpha')).toBeTruthy());
  const repos = [...container.querySelectorAll('tbody tr')].map((r) => r.querySelector('td .name')?.textContent).filter(Boolean);
  expect(repos).toEqual(['acme/alpha', 'zed/other', 'Hochgeladen']);
  expect(screen.getAllByText('Nicht geprüfte Quelle')).toHaveLength(2);
  expect(screen.getByText('Alpha-Plugin')).toBeTruthy();
  expect(screen.getByText('Update 2.0.0')).toBeTruthy();
  expect(screen.getByText('Noch nie geprüft')).toBeTruthy();
  expect(screen.getByText('Manuell hochgeladen')).toBeTruthy();
  const link = screen.getAllByRole('link', { name: /^Repository öffnen/ })[0] as HTMLAnchorElement;
  expect(link.href).toBe('https://github.com/acme/alpha');
});

test('removing a repository lists the packages and uninstalls each one', async () => {
  const calls: string[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const u = String(url);
      calls.push(`${init?.method ?? 'GET'} ${u}`);
      if (init?.method === 'DELETE') return new Response(null, { status: 204 });
      const body = u.includes('/sources/unofficial')
        ? { github: [{ repo: 'acme/alpha', owner: 'acme', url: 'https://github.com/acme/alpha', packages: [pkg('plugin', 'a', 'Alpha-Plugin'), pkg('widget', 'w', 'Wetter')] }], manual: [] }
        : { sources: [] };
      return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } });
    })
  );
  render(Page);
  await waitFor(() => expect(screen.getByText('acme/alpha')).toBeTruthy());
  await fireEvent.click(screen.getByRole('button', { name: 'Pakete entfernen: acme/alpha' }));
  expect(screen.getByText(/Diese Pakete werden entfernt/)).toBeTruthy();
  const dialog = screen.getByRole('dialog');
  expect(dialog.textContent).toContain('Alpha-Plugin');
  expect(dialog.textContent).toContain('Wetter');
  const buttons = dialog.querySelectorAll('button');
  await fireEvent.click(buttons[buttons.length - 1]);
  await waitFor(() => expect(calls.filter((c) => c.startsWith('DELETE'))).toHaveLength(2));
  expect(calls).toContain('DELETE /api/v1/admin/plugins/a');
  expect(calls).toContain('DELETE /api/v1/admin/widgets/w');
});
