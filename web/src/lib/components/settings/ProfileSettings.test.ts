// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import { app, type Me } from '$lib/stores/app';
import ProfileSettings from './ProfileSettings.svelte';

const me = (emails: string[]): Me =>
  ({ id: 'u1', username: 'anna', display_name: 'Anna', email: 'anna@example.org', emails, kind: 'person', locale: 'de', is_admin: false, role_ids: [], theme: 'auto', user_theme: null }) as Me;

type Call = { method: string; url: string; body: unknown };
let calls: Call[];
let putStatus: number;

beforeEach(() => {
  locale.set('de');
  app.set({ me: me(['alt@example.org']), navigation: null, plugins: [], apps: [] });
  calls = [];
  putStatus = 200;
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      calls.push({ method, url, body: init?.body ? JSON.parse(String(init.body)) : undefined });
      if (url.endsWith('/me/emails') && putStatus !== 200)
        return new Response(JSON.stringify({ error: { code: 'email_taken', message: 'taken' } }), { status: putStatus });
      if (url.endsWith('/me') && method === 'GET') {
        const put = calls.find((c) => c.method === 'PUT');
        return new Response(JSON.stringify(me((put?.body as { emails: string[] } | undefined)?.emails ?? ['alt@example.org'])), { status: 200 });
      }
      if (url.endsWith('/auth/state')) return new Response(JSON.stringify({ setup_required: false, authenticated: true }), { status: 200 });
      return new Response(JSON.stringify(me([])), { status: 200 });
    })
  );
});
afterEach(() => vi.unstubAllGlobals());

const extraInputs = () => screen.getAllByLabelText('Weitere E-Mail-Adresse') as HTMLInputElement[];

test('shows the primary and the additional addresses in their own section', () => {
  render(ProfileSettings);
  expect((screen.getByLabelText('Hauptadresse (optional)') as HTMLInputElement).value).toBe('anna@example.org');
  expect(extraInputs().map((i) => i.value)).toEqual(['alt@example.org', '']);
  expect(document.querySelectorAll('.field-grid .emails, .field-grid [type=email]').length).toBe(0);
});

test('add and remove addresses, then save: PATCH /me and PUT /me/emails', async () => {
  render(ProfileSettings);
  await fireEvent.input(extraInputs()[1], { target: { value: ' Neu@Example.org ' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Adresse hinzufügen' }));
  expect(extraInputs().map((i) => i.value)).toEqual(['alt@example.org', 'Neu@Example.org', '']);
  await fireEvent.click(screen.getByRole('button', { name: 'Entfernen: alt@example.org' }));
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(screen.getByRole('status')).toBeTruthy());
  expect(calls.find((c) => c.method === 'PATCH' && c.url.endsWith('/me'))!.body).toMatchObject({ email: 'anna@example.org' });
  expect(calls.find((c) => c.method === 'PUT')!.body).toEqual({ emails: ['Neu@Example.org'] });
});

test('a typed but not added address is saved, too; unchanged lists send no PUT', async () => {
  render(ProfileSettings);
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(screen.getByRole('status')).toBeTruthy());
  expect(calls.some((c) => c.method === 'PUT')).toBe(false);

  await fireEvent.input(extraInputs().at(-1)!, { target: { value: 'tippt@example.org' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(calls.some((c) => c.method === 'PUT')).toBe(true));
  expect(calls.find((c) => c.method === 'PUT')!.body).toEqual({ emails: ['alt@example.org', 'tippt@example.org'] });
});

test('shows the error when an address is taken', async () => {
  putStatus = 409;
  render(ProfileSettings);
  await fireEvent.input(extraInputs().at(-1)!, { target: { value: 'fremd@example.org' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  const alert = await screen.findByRole('alert');
  expect(alert.textContent).toContain('gehört bereits einem anderen Benutzer');
  expect(screen.queryByRole('status')).toBeNull();
});
