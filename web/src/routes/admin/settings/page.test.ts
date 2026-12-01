// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Page from './+page.svelte';

beforeEach(() => locale.set('de'));
afterEach(() => vi.unstubAllGlobals());

interface Call {
  method: string;
  url: string;
  body: unknown;
}

const SETTINGS = {
  session_lifetime: '720h',
  backup_schedule: '03:00',
  backup_keep: 7,
  backup_target_dir: '',
  'location.address': 'Alte Straße 1, Berlin',
  'location.latitude': 52.5,
  'location.longitude': 13.4,
  'location.timezone': 'Europe/Berlin'
};

function stub() {
  const calls: Call[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      const body = init?.body ? JSON.parse(String(init.body)) : undefined;
      calls.push({ method, url, body });
      if (url.endsWith('/admin/settings') && method === 'GET') return new Response(JSON.stringify({ settings: SETTINGS }), { status: 200 });
      if (url.endsWith('/admin/settings')) return new Response(JSON.stringify({ settings: { ...SETTINGS, ...(body as object) } }), { status: 200 });
      return new Response('{}', { status: 200 });
    })
  );
  return calls;
}

test('the backup plan is no longer part of the system settings', async () => {
  stub();
  render(Page);
  await screen.findByText('Sitzungsdauer');
  expect(screen.queryByText('Sicherungsplan')).toBeNull();
  expect(screen.queryByText(/Tägliche Sicherung um/)).toBeNull();
  expect(screen.getByText('Sitzungsdauer')).toBeTruthy(); // others are still there
});
