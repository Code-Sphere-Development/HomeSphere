// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import { session } from '$lib/stores/session';
import Page from './+page.svelte';

beforeEach(() => locale.set('de'));
afterEach(() => {
  vi.unstubAllGlobals();
  session.set({ loaded: false, state: null });
});

const user = (id: string, is_admin: boolean) => ({ id, username: id, display_name: id, kind: 'person', is_admin, role_ids: [], disabled: false });

function signIn(isAdmin: boolean) {
  session.set({
    loaded: true,
    state: { setup_required: false, authenticated: true, mfa_pending: false, totp_enrollment_required: false, user: { ...user('me', isAdmin), locale: 'de' } }
  });
}

function stub(tokens: unknown[] = [], users = [user('root', true), user('anna', false)]) {
  const posts: { url: string; body: any }[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      if (method === 'POST') {
        posts.push({ url, body: JSON.parse(String(init?.body)) });
        return new Response('{"token":"sh_x"}', { status: 201 });
      }
      if (url.endsWith('/admin/tokens')) return new Response(JSON.stringify({ tokens }), { status: 200 });
      if (url.endsWith('/admin/users')) return new Response(JSON.stringify({ users }), { status: 200 });
      if (url.endsWith('/admin/areas')) return new Response('{"areas":[],"floors":[]}', { status: 200 });
      if (url.endsWith('/admin/devices')) return new Response('{"devices":[]}', { status: 200 });
      return new Response('{}', { status: 200 });
    })
  );
  return posts;
}

async function openForm() {
  await fireEvent.click(await screen.findByRole('button', { name: 'Token anlegen' }));
  return screen.getByRole('dialog');
}

test('the administration option is only offered to administrators', async () => {
  signIn(false);
  stub();
  render(Page);
  const dialog = await openForm();
  expect(within(dialog).queryByLabelText('Verwaltungszugriff')).toBeNull();
});

test('administration access: off by default, needs an administrator user, warns, and is sent as admin', async () => {
  signIn(true);
  const posts = stub();
  render(Page);
  const dialog = await openForm();
  await within(dialog).findByRole('option', { name: 'root' });
  const box = within(dialog).getByLabelText('Verwaltungszugriff') as HTMLInputElement;
  expect(box.checked).toBe(false);
  // No administrator as the token's user yet: not selectable.
  expect(box.disabled).toBe(true);

  const select = within(dialog).getByLabelText('Benutzer') as HTMLSelectElement;
  select.value = 'root';
  await fireEvent.change(select);
  expect(box.disabled).toBe(false);

  await fireEvent.click(box);
  expect(within(dialog).getByText(/Die Zwei-Faktor-Anmeldung gilt für Tokens nicht/)).toBeTruthy();

  await fireEvent.input(within(dialog).getByLabelText('Name'), { target: { value: 'Skript' } });
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Token erzeugen' }));
  await vi.waitFor(() => expect(posts.length).toBe(1));
  expect(posts[0].url).toContain('/admin/tokens');
  expect(posts[0].body.scope.admin).toBe(true);
  expect(posts[0].body.scope.targets).toEqual([]);
});

test('administration access is not selectable for a user who is no administrator', async () => {
  signIn(true);
  stub([], [user('anna', false)]);
  render(Page);
  const dialog = await openForm();
  await within(dialog).findByRole('option', { name: 'anna' });
  const select = within(dialog).getByLabelText('Benutzer') as HTMLSelectElement;
  select.value = 'anna';
  await fireEvent.change(select);
  expect((within(dialog).getByLabelText('Verwaltungszugriff') as HTMLInputElement).disabled).toBe(true);
  expect(within(dialog).getByText(/nur für Administratoren als Token-Benutzer/)).toBeTruthy();
});

test('without the option the payload carries admin: false', async () => {
  signIn(true);
  const posts = stub();
  render(Page);
  const dialog = await openForm();
  await within(dialog).findByRole('option', { name: 'root' });
  await fireEvent.change(within(dialog).getByLabelText('Benutzer'), { target: { value: 'root' } });
  await fireEvent.input(within(dialog).getByLabelText('Name'), { target: { value: 'Lesen' } });
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Token erzeugen' }));
  await vi.waitFor(() => expect(posts.length).toBe(1));
  expect(posts[0].body.scope.admin).toBe(false);
});

test('the list marks tokens with administration access', async () => {
  signIn(true);
  stub([
    { id: 't1', user_id: 'root', name: 'Verwalter', scope: { read_only: false, targets: [], metrics: false, admin: true }, scope_invalid: false, expires_at: null, created_at: '2026-12-01T10:00:00Z', last_used_at: null },
    { id: 't2', user_id: 'root', name: 'Alt', scope: { read_only: true, targets: [], metrics: false }, scope_invalid: false, expires_at: null, created_at: '2026-11-01T10:00:00Z', last_used_at: null }
  ]);
  render(Page);
  await screen.findByText('Verwalter');
  expect(screen.getAllByText(/Verwaltung/).length).toBeGreaterThan(0);
  const rows = screen.getAllByRole('row').slice(1);
  expect(rows[0].textContent).toContain('Verwaltung');
  expect(rows[1].textContent).not.toContain('Verwaltung');
});
