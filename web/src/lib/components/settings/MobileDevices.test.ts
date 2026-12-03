// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import MobileDevices from './MobileDevices.svelte';

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
const device = (id: string, name: string, extra: Record<string, unknown> = {}) => ({
  id,
  name,
  model: 'iPhone17,1',
  os_version: '26.1',
  app_version: '0.1.0',
  zone: 'home',
  created_at: '2026-03-01T10:00:00Z',
  last_report_at: '2026-03-01T11:00:00Z',
  online: true,
  ...extra
});

let calls: { method: string; url: string }[] = [];
let list: ReturnType<typeof device>[] = [];

beforeEach(() => {
  locale.set('de');
  calls = [];
  list = [device('b', 'Zweites iPhone', { online: false, last_report_at: null }), device('a', 'Annas iPhone')];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      calls.push({ method, url });
      if (method === 'DELETE') {
        list = list.filter((d) => !url.endsWith('/' + d.id));
        return new Response(null, { status: 204 });
      }
      return json({ devices: list });
    })
  );
});
afterEach(() => vi.unstubAllGlobals());

test('lists the own apps by name with their state', async () => {
  render(MobileDevices);
  await screen.findByText('Annas iPhone');
  const names = [...document.querySelectorAll('.apps strong')].map((e) => e.textContent);
  expect(names).toEqual(['Annas iPhone', 'Zweites iPhone']);
  expect(screen.getByText('erreichbar')).toBeTruthy();
  expect(screen.getByText('nicht erreichbar')).toBeTruthy();
  expect(screen.getByText('noch nicht gemeldet')).toBeTruthy();
});

test('Entfernen deletes the device and reloads the list', async () => {
  render(MobileDevices);
  await screen.findByText('Annas iPhone');
  await fireEvent.click(screen.getAllByRole('button', { name: 'Entfernen' })[0]);
  await waitFor(() => expect(screen.queryByText('Annas iPhone')).toBeNull());
  expect(calls).toContainEqual({ method: 'DELETE', url: '/api/v1/mobile/devices/a' });
  expect(screen.getByRole('status').textContent).toBe('App entfernt.');
});

test('says so when no app is registered', async () => {
  list = [];
  render(MobileDevices);
  await screen.findByText('Noch keine App registriert.');
});
