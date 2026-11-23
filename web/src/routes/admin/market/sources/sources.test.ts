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

const stub = (sources: unknown[]) =>
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ sources }), { status: 200, headers: { 'Content-Type': 'application/json' } })));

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
