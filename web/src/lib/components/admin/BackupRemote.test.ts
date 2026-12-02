// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import BackupRemote from './BackupRemote.svelte';

beforeEach(() => locale.set('de'));
afterEach(() => vi.unstubAllGlobals());

const CLIENT = '0a1b2c3d-1111-2222-3333-444455556666';

function remote(extra: object = {}) {
  return {
    kind: 'onedrive',
    url: '',
    region: '',
    username: '',
    has_password: false,
    client_id: CLIENT,
    tenant: 'consumers',
    connected: false,
    enabled: true,
    last_ok_at: null,
    last_file: '',
    last_error: '',
    ...extra
  };
}

/** Fake API: the device login answers "pending" `pending` times, then `final`. */
function stub(opts: { pending?: number; final?: { status: string; error?: string }; initial?: ReturnType<typeof remote> } = {}) {
  const calls: { method: string; url: string; body: unknown }[] = [];
  let current: ReturnType<typeof remote> | null = opts.initial ?? null;
  let polls = 0;
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      const body = init?.body ? JSON.parse(String(init.body)) : undefined;
      calls.push({ method, url, body });
      const json = (v: unknown) => new Response(JSON.stringify(v), { status: 200 });
      if (url.endsWith('/admin/backup-remote') && method === 'GET') return json({ remote: current });
      if (url.endsWith('/admin/backup-remote') && method === 'PUT') {
        current = remote({ client_id: (body as { client_id: string }).client_id, tenant: (body as { tenant: string }).tenant, connected: current?.connected ?? false });
        return json({ remote: current });
      }
      if (url.endsWith('/onedrive/login') && method === 'POST') {
        return json({ login: { user_code: 'ABCD-EFGH', verification_uri: 'https://microsoft.com/devicelogin', expires_in: 900, interval: 1 } });
      }
      if (url.endsWith('/onedrive/login')) {
        polls++;
        const final = opts.final ?? { status: 'done' };
        if (polls <= (opts.pending ?? 0)) return json({ status: 'pending' });
        if (final.status === 'done' && current) current = { ...current, connected: true };
        return json(final);
      }
      return json({});
    })
  );
  return calls;
}

/** Opens the dialog of an already configured OneDrive target (client ID empty: the user types it). */
async function openOneDrive() {
  render(BackupRemote);
  await fireEvent.click(await screen.findByRole('button', { name: 'Bearbeiten' }));
  const dialog = screen.getByRole('dialog');
  await screen.findByLabelText('Client-ID der Entra-App');
  return dialog;
}

test('OneDrive: only the app fields show; signing in saves, shows code and link, polls until done', async () => {
  const calls = stub({ pending: 1, initial: remote({ client_id: '' }) });
  const dialog = await openOneDrive();
  expect(within(dialog).queryByLabelText(/WebDAV-Verzeichnis/)).toBeNull();
  expect(within(dialog).queryByLabelText(/Passwort/)).toBeNull();
  const login = within(dialog).getByRole('button', { name: 'Mit Microsoft anmelden' }) as HTMLButtonElement;
  expect(login.disabled).toBe(true); // no client ID yet
  await fireEvent.input(within(dialog).getByLabelText('Client-ID der Entra-App'), { target: { value: ` ${CLIENT} ` } });
  await fireEvent.click(login);

  await within(dialog).findByText('ABCD-EFGH');
  const link = within(dialog).getByRole('link', { name: 'https://microsoft.com/devicelogin' });
  expect(link.getAttribute('href')).toBe('https://microsoft.com/devicelogin');
  expect(within(dialog).getByText(/Warte auf die Bestätigung/)).toBeTruthy();
  const put = calls.find((c) => c.method === 'PUT')!;
  expect(put.body).toEqual({ kind: 'onedrive', client_id: CLIENT, tenant: 'consumers', enabled: true });
  expect(calls.findIndex((c) => c.method === 'PUT')).toBeLessThan(calls.findIndex((c) => c.method === 'POST'));

  await within(dialog).findByText(/Angemeldet\. Die nächste Sicherung/, undefined, { timeout: 5000 });
  expect(calls.filter((c) => c.url.endsWith('/onedrive/login') && c.method === 'GET').length).toBeGreaterThanOrEqual(2);
  // The page behind shows the connected account.
  await waitFor(() => expect(screen.getAllByText('Angemeldet').length).toBeGreaterThan(0));
}, 10000);

test('OneDrive: a failed sign-in shows the reason and can be repeated', async () => {
  const calls = stub({ final: { status: 'error', error: 'the sign-in was declined' }, initial: remote() });
  const dialog = await openOneDrive();
  await fireEvent.input(within(dialog).getByLabelText('Client-ID der Entra-App'), { target: { value: CLIENT } });
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Mit Microsoft anmelden' }));
  expect(await within(dialog).findByText(/Anmeldung fehlgeschlagen: the sign-in was declined/, undefined, { timeout: 5000 })).toBeTruthy();
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Mit Microsoft anmelden' }));
  await waitFor(() => expect(calls.filter((c) => c.method === 'POST').length).toBe(2));
}, 10000);

test('OneDrive: saving sends only the app settings; cancelling stops the polling', async () => {
  const calls = stub({ pending: 1000, initial: remote({ tenant: 'common' }) });
  const dialog = await openOneDrive();
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  const puts = calls.filter((c) => c.method === 'PUT');
  expect(puts).toHaveLength(1);
  expect(puts[0].body).toEqual({ kind: 'onedrive', client_id: CLIENT, tenant: 'common', enabled: true });
  expect(screen.getByText('Noch nicht angemeldet')).toBeTruthy();
  expect(calls.some((c) => c.method === 'POST')).toBe(false);

  // Start a login and cancel: no more status polls afterwards.
  await fireEvent.click(screen.getByRole('button', { name: 'Bearbeiten' }));
  const d2 = screen.getByRole('dialog');
  await fireEvent.click(within(d2).getByRole('button', { name: 'Mit Microsoft anmelden' }));
  await within(d2).findByText('ABCD-EFGH');
  await fireEvent.click(within(d2).getByRole('button', { name: 'Abbrechen' }));
  const n = calls.filter((c) => c.url.endsWith('/onedrive/login') && c.method === 'GET').length;
  await new Promise((r) => setTimeout(r, 1500));
  expect(calls.filter((c) => c.url.endsWith('/onedrive/login') && c.method === 'GET').length).toBe(n);
}, 10000);
