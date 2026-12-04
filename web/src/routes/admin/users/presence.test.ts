// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Page from './+page.svelte';

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
const user = (id: string, name: string) => ({
  id,
  username: name.toLowerCase(),
  display_name: name,
  kind: 'person',
  locale: 'de',
  is_admin: false,
  disabled: false,
  locked_until: null,
  totp_enrolled: false,
  role_ids: []
});
const cap = (id: string, name: string, type: string, display_type: string) => ({ id, name, type, display_type });
const device = (id: string, name: string, capabilities: unknown[]) => ({ id, name, is_group: false, capabilities, sources: [{ plugin_id: 'zigbee' }] });

let calls: { method: string; url: string; body?: unknown }[] = [];

beforeEach(() => {
  locale.set('de');
  calls = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      calls.push({ method, url, body: init?.body ? JSON.parse(String(init.body)) : undefined });
      if (method === 'GET' && url === '/api/v1/admin/users') return json({ users: [user('u2', 'Ben'), user('u1', 'Anna')] });
      if (method === 'GET' && url === '/api/v1/admin/roles') return json({ roles: [] });
      if (method === 'GET' && url === '/api/v1/admin/persons') {
        return json({
          persons: [
            { id: 'p1', user_id: 'u1', present: true, uncertain: false, sources: ['c1'] },
            { id: 'p2', user_id: '', present: false, uncertain: false, sources: [] }
          ]
        });
      }
      if (method === 'GET' && url === '/api/v1/admin/devices') {
        return json({
          devices: [
            device('d1', 'Flur', [cap('c1', 'Präsenz', 'binary_sensor', 'presence'), cap('c2', 'Tür', 'binary_sensor', 'door')]),
            device('d2', 'iPhone', [cap('c3', 'Anwesenheit', 'binary_sensor', 'presence')])
          ]
        });
      }
      if (method === 'GET' && url === '/api/v1/admin/users/u1/presence') {
        return json({ id: 'p1', debounce_seconds: 300, sources: ['c1', 'c3'], auto_sources: ['c3'], present: true, uncertain: false });
      }
      if (method === 'PATCH' || method === 'PUT') return json({});
      return json({ error: { code: 'not_found', message: 'x' } }, 404);
    })
  );
});
afterEach(() => vi.unstubAllGlobals());

test('the list shows the presence of each user and the notice for unassigned ones', async () => {
  render(Page);
  await screen.findByText('Anna');
  const rows = [...document.querySelectorAll('tbody tr')].map((r) => r.textContent ?? '');
  expect(rows.find((r) => r.includes('Anna'))).toContain('Zu Hause');
  expect(rows.find((r) => r.includes('Ben'))).toContain('–');
  expect(screen.getByRole('status').textContent).toContain('Nicht zugeordnete Anwesenheit: 1.');
});

test('the edit modal has the Anwesenheit section: phones are fixed, sources are saved with the debounce time', async () => {
  render(Page);
  await screen.findByText('Anna');
  const row = [...document.querySelectorAll('tbody tr')].find((r) => r.textContent?.includes('Anna'))!;
  await fireEvent.click(within(row as HTMLElement).getByRole('button', { name: 'Bearbeiten' }));
  const dialog = await screen.findByRole('dialog');
  await within(dialog).findByText('Geräte, die Anwesenheit melden');
  expect(dialog.textContent).toContain('Automatisch (Handys mit der HomeSphere-App): iPhone / Anwesenheit');
  const select = within(dialog).getByRole('listbox') as HTMLSelectElement;
  // Only presence-like capabilities, sorted by name; the phone is not offered, the door is not.
  expect([...select.options].map((o) => o.textContent)).toEqual(['Flur / Präsenz']);
  expect([...select.options].map((o) => o.selected)).toEqual([true]);
  await fireEvent.click(within(dialog).getByLabelText('Alle Binärsensoren anzeigen'));
  expect([...select.options].map((o) => o.textContent)).toEqual(['Flur / Präsenz', 'Flur / Tür']);
  const minutes = within(dialog).getByLabelText('Entprellzeit (Minuten)') as HTMLInputElement;
  expect(minutes.value).toBe('5');
  await fireEvent.input(minutes, { target: { value: '10' } });
  await fireEvent.submit(dialog.querySelector('form')!);
  await waitFor(() => expect(calls.some((c) => c.method === 'PUT')).toBe(true));
  expect(calls.find((c) => c.method === 'PUT')).toEqual({
    method: 'PUT',
    url: '/api/v1/admin/users/u1/presence',
    body: { sources: ['c1'], debounce_seconds: 600 }
  });
});
