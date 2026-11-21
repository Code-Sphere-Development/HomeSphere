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
