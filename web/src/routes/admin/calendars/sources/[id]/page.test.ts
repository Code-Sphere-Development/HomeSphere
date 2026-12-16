// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Page from './+page.svelte';

vi.mock('$app/state', () => ({ page: { params: { id: 's1' }, url: new URL('http://x/admin/calendars/sources/s1') } }));
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
let src: Record<string, unknown>;
let sync: () => Response;
let calls: { method: string; url: string; body: unknown }[];

beforeEach(() => {
  locale.set('de');
  calls = [];
  src = {
    id: 's1',
    kind: 'caldav',
    name: 'Nextcloud',
    url: 'https://cloud.example.org/dav',
    username: 'anna',
    has_secret: true,
    interval_min: 15,
    last_sync_at: '2026-11-24T08:30:00Z',
    last_error: '',
    calendars: [
      { id: 'c2', source_id: 's1', url: 'https://cloud.example.org/dav/work/', name: 'Arbeit', color: '', writable: true, problems: ['rrule_unsupported', 'truncated'] },
      { id: 'c1', source_id: 's1', url: 'https://cloud.example.org/dav/family/', name: 'Familie', color: '#112233', writable: false }
    ]
  };
  sync = () => json(src);
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      const body = init?.body ? JSON.parse(String(init.body)) : null;
      calls.push({ method, url, body });
      if (url === '/api/v1/admin/calendars/plugins') return json({ plugins: [{ id: 'gcal', name: 'Google Kalender', available: true }] });
      if (url === '/api/v1/admin/calendars/sources/s1/sync') return sync();
      if (url === '/api/v1/admin/calendars/sources/s1' && method === 'PATCH') return json({ ...src, ...body, password: undefined, has_secret: body.password === '' ? false : true });
      if (url === '/api/v1/admin/calendars/sources/discover')
        return json({
          calendars: [
            { url: 'https://cloud.example.org/dav/work/', name: 'Arbeit', color: '', writable: true },
            { url: 'https://cloud.example.org/dav/family/', name: 'Familie', color: '', writable: false },
            { url: 'https://cloud.example.org/dav/new/', name: 'Neu', color: '', writable: true }
          ],
          event_count: 0
        });
      if (url === '/api/v1/admin/calendars/sources/s1/calendars') return json(src);
      if (url === '/api/v1/admin/calendars/sources') return json({ sources: [src] });
      return json({}, 404);
    })
  );
});
afterEach(() => vi.unstubAllGlobals());

async function openEdit() {
  await screen.findByRole('heading', { name: 'Nextcloud', level: 1 });
  await fireEvent.click(screen.getByRole('button', { name: 'Bearbeiten' }));
  return screen.getByRole('dialog');
}

test('password never prefilled: "gesetzt" is shown, the field stays empty, only a typed one is sent', async () => {
  render(Page);
  await openEdit();
  const field = screen.getByLabelText('Neues Passwort') as HTMLInputElement;
  expect(field.value).toBe('');
  expect(screen.getByText(/Passwort: gesetzt/)).toBeTruthy();
  // Saving without a new password does not send one.
  await fireEvent.input(screen.getByRole('spinbutton', { name: /Abgleich alle/ }), { target: { value: '30' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(calls.some((c) => c.method === 'PATCH')).toBe(true));
  expect(calls.find((c) => c.method === 'PATCH')!.body).toEqual({ interval_min: 30 });
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  await openEdit();
  await fireEvent.input(screen.getByLabelText('Neues Passwort'), { target: { value: 'neu' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(calls.filter((c) => c.method === 'PATCH')).toHaveLength(2));
  expect(calls.filter((c) => c.method === 'PATCH')[1].body).toEqual({ password: 'neu' });
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  await openEdit();
  expect((screen.getByLabelText('Neues Passwort') as HTMLInputElement).value).toBe('');
});

test('without a stored password the page says so', async () => {
  src.has_secret = false;
  render(Page);
  await openEdit();
  expect(screen.getByText(/Passwort: keins/)).toBeTruthy();
});

test('the stored password state is the description of the field; the interval starts at 5', async () => {
  render(Page);
  await openEdit();
  const field = screen.getByLabelText('Neues Passwort');
  const described = (field.getAttribute('aria-describedby') ?? '')
    .split(' ')
    .map((id) => document.getElementById(id)?.textContent ?? '')
    .join(' ');
  expect(described).toContain('Passwort: gesetzt');
  expect(described).toContain('Leer lassen');
  expect(screen.getByRole('spinbutton', { name: /Abgleich alle/ }).getAttribute('min')).toBe('5');
});

test('error class shown as text', async () => {
  src.last_error = 'secret_missing';
  render(Page);
  const err = await screen.findByTestId('source-error');
  expect(err.textContent).toContain('Passwort fehlt');
  expect(err.textContent).not.toContain('secret_missing');
});

test('"Jetzt abgleichen" syncs and reloads; a failing server shows its class', async () => {
  render(Page);
  await screen.findByRole('heading', { name: 'Nextcloud', level: 1 });
  await fireEvent.click(screen.getByRole('button', { name: 'Jetzt abgleichen' }));
  await screen.findByText('Abgleich abgeschlossen.');
  expect(calls.some((c) => c.method === 'POST' && c.url.endsWith('/s1/sync'))).toBe(true);
  sync = () => {
    src.last_error = 'timeout';
    return json({ error: { code: 'calendar_remote', message: 'the calendar server failed', class: 'timeout' } }, 502);
  };
  await fireEvent.click(screen.getByRole('button', { name: 'Jetzt abgleichen' }));
  await waitFor(() => expect(screen.getAllByText('Zeitüberschreitung').length).toBeGreaterThan(0));
  // shown once: by the reloaded state, not again by the failed action
  expect(screen.getAllByRole('alert')).toHaveLength(1);
});

test('the calendars are listed by name with their problems', async () => {
  render(Page);
  await screen.findByRole('heading', { name: 'Nextcloud', level: 1 });
  const table = screen.getByRole('table', { name: 'Kalender' });
  const rows = within(table).getAllByRole('row').slice(1);
  expect(rows.map((r) => r.querySelectorAll('td')[0].textContent!.trim())).toEqual(['Arbeit', 'Familie']);
  expect(rows[0].textContent).toContain('Wiederholung nicht unterstützt, Gekürzt (zu viele Termine)');
  expect(screen.getByRole('link', { name: 'Arbeit' }).getAttribute('href')).toBe('/admin/calendars/c2');
});

test('calendars are added after a new discovery with the stored password', async () => {
  render(Page);
  await screen.findByRole('heading', { name: 'Nextcloud', level: 1 });
  await fireEvent.click(screen.getByRole('button', { name: 'Kalender neu laden' }));
  const group = await screen.findByRole('group', { name: 'Kalender übernehmen' });
  expect(calls.find((c) => c.url.endsWith('/discover'))!.body).toEqual({ kind: 'caldav', source_id: 's1' });
  const boxes = within(group).getAllByRole('checkbox') as HTMLInputElement[];
  expect(boxes.map((b) => b.checked)).toEqual([true, true, false]);
  await fireEvent.click(within(group).getByRole('checkbox', { name: 'Neu' }));
  await fireEvent.click(within(group).getByRole('checkbox', { name: 'Familie' }));
  await fireEvent.click(within(group).getByRole('button', { name: 'Auswahl übernehmen' }));
  await waitFor(() => expect(calls.some((c) => c.method === 'PATCH' && c.url.endsWith('/calendars'))).toBe(true));
  expect((calls.find((c) => c.url.endsWith('/s1/calendars'))!.body as { calendars: { name: string }[] }).calendars.map((c) => c.name)).toEqual(['Arbeit', 'Neu']);
});

test('a changed address or username needs a new password before saving', async () => {
  render(Page);
  await openEdit();
  const save = screen.getByRole('button', { name: 'Speichern' }) as HTMLButtonElement;
  expect(screen.getByText('Leer lassen, um das gespeicherte Passwort zu behalten.')).toBeTruthy();
  await fireEvent.input(screen.getByLabelText('Adresse'), { target: { value: 'https://cloud.example.org/neu' } });
  expect(screen.getByTestId('password-hint').textContent).toContain('muss das Passwort neu eingegeben werden');
  expect(save.disabled).toBe(true);
  await fireEvent.input(screen.getByLabelText('Neues Passwort'), { target: { value: 'pw' } });
  expect(save.disabled).toBe(false);
  await fireEvent.input(screen.getByLabelText('Neues Passwort'), { target: { value: '' } });
  expect(save.disabled).toBe(true);
  await fireEvent.input(screen.getByLabelText('Adresse'), { target: { value: 'https://cloud.example.org/dav' } });
  await fireEvent.input(screen.getByLabelText('Benutzername'), { target: { value: 'bert' } });
  expect(save.disabled).toBe(true);
  await fireEvent.click(screen.getByRole('checkbox', { name: 'Gespeichertes Passwort entfernen' }));
  expect(save.disabled).toBe(false);
});

function asPluginSource(lastError = '') {
  src = {
    id: 's1',
    kind: 'plugin',
    name: 'Google Kalender',
    url: '',
    plugin_id: 'gcal',
    username: '',
    has_secret: false,
    interval_min: 5,
    last_sync_at: '2026-11-24T08:30:00Z',
    last_error: lastError,
    calendars: [{ id: 'c1', source_id: 's1', url: 'anna@example.org|primary', name: 'Anna', color: '', writable: true }]
  };
}

test('a plugin source edits only name and interval and sends nothing else', async () => {
  asPluginSource();
  render(Page);
  await screen.findByRole('heading', { name: 'Google Kalender', level: 1 });
  // The summary names the plugin (linked), not an address, account or password.
  await screen.findByRole('link', { name: 'Google Kalender' });
  expect(screen.queryByText('Adresse')).toBeNull();
  expect(screen.queryByText('Passwort')).toBeNull();
  await fireEvent.click(screen.getByRole('button', { name: 'Bearbeiten' }));
  const dialog = screen.getByRole('dialog');
  expect(within(dialog).queryByLabelText('Adresse')).toBeNull();
  expect(within(dialog).queryByLabelText('Benutzername')).toBeNull();
  expect(within(dialog).queryByLabelText('Neues Passwort')).toBeNull();
  await fireEvent.input(within(dialog).getByLabelText('Name der Quelle'), { target: { value: 'Privat' } });
  await fireEvent.input(within(dialog).getByRole('spinbutton', { name: /Abgleich alle/ }), { target: { value: '10' } });
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(calls.some((c) => c.method === 'PATCH')).toBe(true));
  expect(calls.find((c) => c.method === 'PATCH')!.body).toEqual({ name: 'Privat', interval_min: 10 });
});

test('an expired sign-in of a plugin source says what to do and links to the plugin', async () => {
  asPluginSource('plugin_auth');
  render(Page);
  const msg = await screen.findByTestId('source-error');
  expect(msg.textContent).toContain('Die Anmeldung beim Anbieter ist abgelaufen. Verbinde das Konto im Plugin neu.');
  const link = screen.getByTestId('plugin-link') as HTMLAnchorElement;
  expect(link.getAttribute('href')).toBe('/admin/plugins/gcal');
});

test('a general plugin error links to the plugin page, a CalDAV error does not', async () => {
  asPluginSource('plugin_error');
  const { unmount } = render(Page);
  expect((await screen.findByTestId('source-error')).textContent).toContain('Logs');
  expect(screen.getByTestId('plugin-link')).toBeTruthy();
  unmount();
  src.kind = 'caldav';
  src.plugin_id = '';
  src.last_error = 'auth';
  render(Page);
  expect((await screen.findByTestId('source-error')).textContent).toContain('Anmeldung abgelehnt');
  expect(screen.queryByTestId('plugin-link')).toBeNull();
});
