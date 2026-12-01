// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { goto } from '$app/navigation';
import { locale } from '$lib/i18n';
import Page from './+page.svelte';

vi.mock('$app/navigation', () => ({ goto: vi.fn() }));

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
const source = (id: string, name: string, extra: Record<string, unknown> = {}) => ({
  id,
  kind: 'caldav',
  name,
  url: 'https://cloud.example.org/dav',
  username: 'anna',
  has_secret: true,
  interval_min: 15,
  last_sync_at: '2026-11-24T08:30:00Z',
  last_error: '',
  calendars: [],
  ...extra
});
let calls: { method: string; url: string; body: unknown }[];
let discover: () => Response;

beforeEach(() => {
  locale.set('de');
  calls = [];
  vi.mocked(goto).mockClear();
  discover = () =>
    json({
      calendars: [
        { url: 'https://cloud.example.org/dav/work/', name: 'Arbeit', color: '#112233', writable: true },
        { url: 'https://cloud.example.org/dav/family/', name: 'Familie', color: '', writable: false },
        { url: 'https://cloud.example.org/dav/misc/', name: 'Sonstiges', color: '', writable: true }
      ],
      event_count: 0
    });
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      calls.push({ method, url, body: init?.body ? JSON.parse(String(init.body)) : null });
      if (url === '/api/v1/admin/calendars/sources/discover') return discover();
      if (url === '/api/v1/admin/calendars/sources' && method === 'POST') return json(source('new1', 'Zuhause', { last_sync_at: null }), 201);
      if (url === '/api/v1/admin/calendars/sources')
        // Not in name order: the table sorts by name (natural, case-insensitive).
        return json({
          sources: [
            source('s3', 'Quelle 10', { kind: 'ics', url: 'https://example.org/feed.ics', has_secret: false, calendars: [{ id: 'c9', name: 'Feed' }] }),
            source('s1', 'iCloud privat', { url: 'https://caldav.icloud.com', calendars: [{ id: 'c1', name: 'Privat' }, { id: 'c2', name: 'Arbeit' }] }),
            source('s2', 'Quelle 2', { last_sync_at: null, last_error: 'auth' })
          ]
        });
      return json({}, 404);
    })
  );
});
afterEach(() => vi.unstubAllGlobals());

const rows = () => within(screen.getByRole('table', { name: 'Kalender' })).getAllByRole('row').slice(1);
const cells = (i: number) => rows().map((r) => r.querySelectorAll('td')[i].textContent!.trim());

test('sources sorted by name, with kind, calendar count, last sync and status text', async () => {
  render(Page);
  await screen.findByRole('link', { name: 'Quelle 2' });
  expect(cells(0)).toEqual(['iCloud privat', 'Quelle 2', 'Quelle 10']);
  // iCloud is a CalDAV source on icloud.com; ICS shows as subscription.
  expect(cells(1)).toEqual(['iCloud', 'CalDAV', 'ICS-Abo']);
  expect(cells(2)).toEqual(['2', '0', '1']);
  expect(cells(3)[1]).toBe('noch nie');
  expect(cells(4)).toEqual(['In Ordnung', 'Anmeldung abgelehnt', 'In Ordnung']);
  expect(screen.getByRole('link', { name: 'Quelle 2' }).getAttribute('href')).toBe('/admin/calendars/sources/s2');
  await fireEvent.click(within(screen.getByRole('table')).getByRole('button', { name: /Name/ }));
  expect(cells(0)).toEqual(['Quelle 10', 'Quelle 2', 'iCloud privat']);
});

test('error class shown as text, never raw server text', async () => {
  render(Page);
  await screen.findByRole('link', { name: 'Quelle 2' });
  expect(screen.getByText('Anmeldung abgelehnt')).toBeTruthy();
  expect(screen.queryByText('auth')).toBeNull();
});

test('add flow discovers and saves selected calendars', async () => {
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: 'Quelle hinzufügen' }));
  const dialog = screen.getByRole('dialog');
  // Nothing can be saved before the connection was checked.
  expect((within(dialog).getByRole('button', { name: 'Quelle speichern' }) as HTMLButtonElement).disabled).toBe(true);
  await fireEvent.input(within(dialog).getByRole('textbox', { name: 'Name der Quelle' }), { target: { value: 'Zuhause' } });
  await fireEvent.input(within(dialog).getByLabelText('Adresse'), { target: { value: 'https://cloud.example.org/dav' } });
  await fireEvent.input(within(dialog).getByRole('textbox', { name: 'Benutzername' }), { target: { value: 'anna' } });
  await fireEvent.input(within(dialog).getByLabelText('Passwort'), { target: { value: 'geheim' } });
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Verbindung prüfen' }));
  const found = await within(dialog).findByRole('group', { name: 'Kalender übernehmen' });
  expect(calls.find((c) => c.url.endsWith('/discover'))!.body).toEqual({ kind: 'caldav', url: 'https://cloud.example.org/dav', username: 'anna', password: 'geheim' });
  // By name, all chosen at first.
  const boxes = within(found).getAllByRole('checkbox') as HTMLInputElement[];
  expect(boxes.map((b) => b.closest('label')!.textContent!.replace(/\s+/g, ' ').trim())).toEqual(['Arbeit (schreibbar)', 'Familie (nur lesen)', 'Sonstiges (schreibbar)']);
  expect(boxes.every((b) => b.checked)).toBe(true);
  await fireEvent.click(within(found).getByRole('checkbox', { name: /Familie/ }));
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Quelle speichern' }));
  await waitFor(() => expect(goto).toHaveBeenCalledWith('/admin/calendars/sources/new1'));
  expect(calls.find((c) => c.method === 'POST' && c.url === '/api/v1/admin/calendars/sources')!.body).toEqual({
    kind: 'caldav',
    name: 'Zuhause',
    url: 'https://cloud.example.org/dav',
    username: 'anna',
    password: 'geheim',
    interval_min: 15,
    calendars: [
      { url: 'https://cloud.example.org/dav/work/', name: 'Arbeit', color: '#112233', writable: true },
      { url: 'https://cloud.example.org/dav/misc/', name: 'Sonstiges', color: '', writable: true }
    ]
  });
});

test('iCloud presets the address and hints at the app-specific password; a changed address needs a new check', async () => {
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: 'Quelle hinzufügen' }));
  const dialog = screen.getByRole('dialog');
  await fireEvent.change(within(dialog).getByRole('combobox', { name: 'Art' }), { target: { value: 'icloud' } });
  expect((within(dialog).getByLabelText('Adresse') as HTMLInputElement).value).toBe('https://caldav.icloud.com');
  expect(within(dialog).getByText(/app-spezifisches Passwort/)).toBeTruthy();
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Verbindung prüfen' }));
  await within(dialog).findByRole('group', { name: 'Kalender übernehmen' });
  await fireEvent.input(within(dialog).getByLabelText('Adresse'), { target: { value: 'https://caldav.icloud.com/x' } });
  expect(within(dialog).queryByRole('group', { name: 'Kalender übernehmen' })).toBeNull();
});

test('an ICS subscription shows the event count and saves without calendars', async () => {
  discover = () => json({ calendars: [{ url: 'https://example.org/feed.ics', name: '', color: '', writable: false }], event_count: 12 });
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: 'Quelle hinzufügen' }));
  const dialog = screen.getByRole('dialog');
  await fireEvent.change(within(dialog).getByRole('combobox', { name: 'Art' }), { target: { value: 'ics' } });
  await fireEvent.input(within(dialog).getByRole('textbox', { name: 'Name der Quelle' }), { target: { value: 'Feiertage' } });
  await fireEvent.input(within(dialog).getByLabelText('Adresse'), { target: { value: 'https://example.org/feed.ics' } });
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Verbindung prüfen' }));
  await within(dialog).findByText('Der Kalender enthält 12 Termine.');
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Quelle speichern' }));
  await waitFor(() => expect(goto).toHaveBeenCalled());
  const body = calls.find((c) => c.method === 'POST' && c.url === '/api/v1/admin/calendars/sources')!.body as Record<string, unknown>;
  expect(body.kind).toBe('ics');
  expect(body.calendars).toEqual([]);
  expect(body).not.toHaveProperty('password');
});

test('a failing check shows the error class as text', async () => {
  discover = () => json({ error: { code: 'calendar_remote', message: 'the calendar server failed', class: 'unreachable' } }, 502);
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: 'Quelle hinzufügen' }));
  const dialog = screen.getByRole('dialog');
  await fireEvent.input(within(dialog).getByLabelText('Adresse'), { target: { value: 'https://nirgends.example' } });
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Verbindung prüfen' }));
  expect((await within(dialog).findByRole('alert')).textContent).toBe('Server nicht erreichbar');
});

test('a plugin source: choose the plugin, check its calendars, save without url or password', async () => {
  const base = globalThis.fetch;
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      if (url === '/api/v1/admin/calendars/plugins') return json({ plugins: [{ id: 'ts', name: 'TasksSphere', available: true }] });
      if (url === '/api/v1/admin/calendars/sources/discover' && init?.body && JSON.parse(String(init.body)).kind === 'plugin') {
        calls.push({ method: 'POST', url, body: JSON.parse(String(init.body)) });
        return json({ calendars: [{ url: 'c1', name: 'Termine', color: '#336699', writable: false }], event_count: 0 });
      }
      return (base as typeof fetch)(url, init);
    })
  );
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: 'Quelle hinzufügen' }));
  const dialog = screen.getByRole('dialog');
  await fireEvent.change(within(dialog).getByRole('combobox', { name: 'Art' }), { target: { value: 'plugin' } });
  const plugin = (await within(dialog).findByRole('combobox', { name: 'Plugin' })) as HTMLSelectElement;
  await waitFor(() => expect(plugin.value).toBe('ts'));
  // No address, user or password for a plugin.
  expect(within(dialog).queryByLabelText('Adresse')).toBeNull();
  expect(within(dialog).queryByLabelText('Passwort')).toBeNull();
  expect((within(dialog).getByRole('textbox', { name: 'Name der Quelle' }) as HTMLInputElement).value).toBe('TasksSphere');
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Verbindung prüfen' }));
  const found = await within(dialog).findByRole('group', { name: 'Kalender übernehmen' });
  expect(calls.find((c) => c.url.endsWith('/discover'))!.body).toEqual({ kind: 'plugin', plugin_id: 'ts' });
  expect(within(found).getAllByRole('checkbox')).toHaveLength(1);
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Quelle speichern' }));
  await waitFor(() => expect(goto).toHaveBeenCalledWith('/admin/calendars/sources/new1'));
  expect(calls.find((c) => c.method === 'POST' && c.url === '/api/v1/admin/calendars/sources')!.body).toEqual({
    kind: 'plugin',
    name: 'TasksSphere',
    url: '',
    plugin_id: 'ts',
    username: '',
    interval_min: 5,
    calendars: [{ url: 'c1', name: 'Termine', color: '#336699', writable: false }]
  });
});
