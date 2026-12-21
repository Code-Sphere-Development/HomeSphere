// @vitest-environment happy-dom
import { beforeEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { get } from 'svelte/store';
import { locale } from '$lib/i18n';
import {
  notifications,
  onNotificationMessage,
  sortEntries,
  applyEntry,
  resetNotifications,
  groupByDay,
  entryTime,
  notificationTarget,
  type NotificationEntry
} from '$lib/notify';
import { app } from '$lib/stores/app';
import Bell from './Bell.svelte';
import Center from './Center.svelte';

const api = vi.hoisted(() => ({ request: vi.fn() }));
const nav = vi.hoisted(() => ({ goto: vi.fn() }));
vi.mock('$app/navigation', () => nav);
vi.mock('$lib/api', async (orig) => ({ ...(await orig<typeof import('$lib/api')>()), request: api.request }));
vi.mock('$lib/ws', () => ({
  onNotification: vi.fn(() => () => {}),
  onReconnected: vi.fn(() => () => {}),
  onAccessChanged: vi.fn(() => () => {})
}));

/** A time `mins` minutes before now (the center formats relative to the real clock). */
const iso = (mins: number): string => new Date(Date.now() - mins * 60000).toISOString();
const admin = () => app.update((a) => ({ ...a, me: { is_admin: true } as never }));

function entry(over: Partial<NotificationEntry>): NotificationEntry {
  return {
    id: 'a', level: 'info', title: 'Titel', body: '', key: '', capability_ids: [], created_at: iso(0),
    last_at: iso(0), read_at: null, acked_at: null, count: 1, ...over
  };
}

let server: NotificationEntry[];

beforeEach(() => {
  cleanup();
  locale.set('de');
  app.update((a) => ({ ...a, me: null }));
  resetNotifications();
  server = [];
  nav.goto.mockReset();
  api.request.mockReset();
  api.request.mockImplementation(async (method: string, path: string) => {
    if (method === 'GET') {
      return { notifications: sortEntries(server), unread: server.filter((e) => !e.read_at).length, next_cursor: '' };
    }
    if (method === 'DELETE') {
      server = server.filter((x) => x.id !== decodeURIComponent(path.split('/').pop()!));
      return undefined;
    }
    if (path.endsWith('/delete-read')) {
      server = server.filter((e) => !e.read_at || (e.level === 'critical' && !e.acked_at));
      return undefined;
    }
    const m = /\/me\/notifications\/(.+)\/(read|ack)$/.exec(path);
    if (m) {
      const e = server.find((x) => x.id === m[1]);
      if (e) {
        e.read_at ??= 'now';
        if (m[2] === 'ack') e.acked_at = 'now';
      }
    }
    if (path.endsWith('/read-all')) server.forEach((e) => (e.read_at ??= 'now'));
    return undefined;
  });
});

test('live entries merge in newest first; an updated entry moves to the top', () => {
  const s0 = { items: [], unread: 0, next: '', loaded: true, failed: false };
  const s1 = applyEntry(s0, entry({ id: 'a', last_at: '2026-11-21T10:00:00Z' }), 1);
  const s2 = applyEntry(s1, entry({ id: 'b', last_at: '2026-11-21T10:05:00Z' }), 2);
  expect(s2.items.map((e) => e.id)).toEqual(['b', 'a']);
  const s3 = applyEntry(s2, entry({ id: 'a', count: 2, last_at: '2026-11-21T10:09:00Z' }), 2);
  expect(s3.items.map((e) => e.id)).toEqual(['a', 'b']);
  expect(s3.items[0].count).toBe(2);
  expect(s3.unread).toBe(2);
});

test('a message without an entry reloads the center', async () => {
  server = [entry({ id: 'x' })];
  onNotificationMessage({ unread: 0 });
  await waitFor(() => expect(get(notifications).items).toHaveLength(1));
});

test('the bell shows the unread count as number and in its name', async () => {
  server = [entry({ id: 'a' }), entry({ id: 'b' })];
  render(Bell);
  const btn = await screen.findByRole('button', { name: 'Mitteilungen, 2 ungelesen' });
  expect(btn.textContent).toContain('2');
  server.forEach((e) => (e.read_at = 'x'));
  cleanup();
  resetNotifications();
  render(Bell);
  expect(await screen.findByRole('button', { name: 'Mitteilungen' })).toBeTruthy();
});

test('the panel opens with the pinned critical entry first and the unread list; Escape closes it', async () => {
  server = [
    entry({ id: 'old', title: 'Alt', last_at: iso(180), read_at: 'x' }),
    entry({ id: 'mid', title: 'Mitte', last_at: iso(120) }),
    entry({ id: 'new', title: 'Neu da', level: 'critical', last_at: iso(1), count: 3 })
  ];
  render(Bell);
  const btn = await screen.findByRole('button', { name: /Mitteilungen/ });
  await fireEvent.click(btn);
  expect(btn.getAttribute('aria-expanded')).toBe('true');
  const dialog = screen.getByRole('dialog', { name: 'Mitteilungen' });
  expect(dialog.querySelector('.pinned')?.textContent).toContain('Neu da');
  expect(dialog.querySelector('.pinned')?.textContent).toContain('3×');
  expect(dialog.textContent).toContain('Kritisch'); // the level as a word, not only colour
  expect(dialog.textContent).toContain('Mitte');
  expect(dialog.textContent).not.toContain('Alt'); // default filter: unread only
  await fireEvent.keyDown(window, { key: 'Escape' });
  expect(screen.queryByRole('dialog')).toBeNull();
  expect(document.activeElement).toBe(btn);
});

test('a click outside closes the panel, a click inside the menu does not', async () => {
  server = [entry({ id: 'u', title: 'Ungelesen', last_at: iso(5) })];
  render(Bell);
  await fireEvent.click(await screen.findByRole('button', { name: /Mitteilungen/ }));
  await screen.findByText('Ungelesen', { selector: '.t' });
  await fireEvent.click(screen.getByRole('button', { name: 'Aktionen für Mitteilungen' }));
  await fireEvent.pointerDown(screen.getAllByRole('menuitem')[0]);
  expect(screen.queryByRole('dialog', { name: 'Mitteilungen' })).toBeTruthy();
  await fireEvent.pointerDown(document.body);
  expect(screen.queryByRole('dialog', { name: 'Mitteilungen' })).toBeNull();
});

test('the filter switches between unread and all; the count comes from the store', async () => {
  server = [entry({ id: 'u', title: 'Ungelesen', last_at: iso(5) }), entry({ id: 'r', title: 'Gelesen', last_at: iso(10), read_at: 'x' })];
  render(Center);
  await screen.findByText('Ungelesen', { selector: '.t' });
  const unreadTab = screen.getByRole('tab', { name: /Ungelesen/ });
  expect(unreadTab.getAttribute('aria-selected')).toBe('true');
  expect(unreadTab.textContent).toContain('1');
  expect(screen.queryByText('Gelesen', { selector: '.t' })).toBeNull();
  await fireEvent.click(screen.getByRole('tab', { name: 'Alle' }));
  expect(screen.getByText('Gelesen', { selector: '.t' })).toBeTruthy();
  expect(screen.getByRole('tab', { name: 'Alle' }).getAttribute('aria-selected')).toBe('true');
  await fireEvent.keyDown(screen.getByRole('tab', { name: 'Alle' }), { key: 'ArrowLeft' });
  expect(screen.getByRole('tab', { name: /Ungelesen/ }).getAttribute('aria-selected')).toBe('true');
});

test('without unread entries the done state offers "Alle anzeigen"', async () => {
  server = [entry({ id: 'r', title: 'Gelesen', read_at: 'x' })];
  render(Center);
  expect(await screen.findByText('Alles erledigt')).toBeTruthy();
  expect(screen.getByText('Keine ungelesenen Mitteilungen.')).toBeTruthy();
  await fireEvent.click(screen.getByRole('button', { name: 'Alle anzeigen' }));
  expect(screen.getByText('Gelesen', { selector: '.t' })).toBeTruthy();
});

test('an empty center is done in the unread view and says so in the all view', async () => {
  render(Center);
  expect(await screen.findByText('Alles erledigt')).toBeTruthy();
  await fireEvent.click(screen.getByRole('tab', { name: 'Alle' }));
  expect(screen.getByText('Keine Mitteilungen.')).toBeTruthy();
});

test('entries are grouped by day (Heute, Gestern, date), newest first, with time or relative time', () => {
  const now = new Date(2026, 11, 16, 12, 0, 0);
  const at = (d: Date) => d.toISOString();
  const g = groupByDay(
    [
      entry({ id: 'a', last_at: at(new Date(2026, 11, 14, 9, 0)) }),
      entry({ id: 'b', last_at: at(new Date(2026, 11, 16, 7, 0)) }),
      entry({ id: 'c', last_at: at(new Date(2026, 11, 15, 21, 0)) }),
      entry({ id: 'd', last_at: at(new Date(2026, 11, 16, 11, 0)) })
    ],
    now
  );
  expect(g.map((x) => x.label)).toEqual(['Heute', 'Gestern', expect.stringContaining('14')]);
  expect(g[0].items.map((e) => e.id)).toEqual(['d', 'b']);
  expect(entryTime(entry({ last_at: at(new Date(2026, 11, 16, 11, 48)) }), now)).toMatch(/12/);
  expect(entryTime(entry({ last_at: at(new Date(2026, 11, 15, 21, 40)) }), now)).toMatch(/21[:.]40/);
});

test('a pinned critical entry is acknowledged; a failure keeps it pinned and shows the error', async () => {
  server = [entry({ id: 'c', level: 'critical', title: 'Leck', last_at: iso(3) }), entry({ id: 'i', title: 'Info', last_at: iso(90) })];
  render(Center);
  await screen.findByText('Leck');
  expect(screen.getByText('Bleibt oben, bis bestätigt')).toBeTruthy();
  const impl = api.request.getMockImplementation()!;
  api.request.mockImplementation(async (method: string, path: string) => {
    if (path.endsWith('/ack')) throw new Error('boom');
    return impl(method, path);
  });
  await fireEvent.click(screen.getByRole('button', { name: 'Bestätigen' }));
  expect((await screen.findByRole('alert')).textContent).toContain('Die Bestätigung ist fehlgeschlagen');
  expect(screen.getByRole('button', { name: 'Bestätigen' })).toBeTruthy(); // still pinned, not "done"
  api.request.mockImplementation(impl);
  await waitFor(() => expect((screen.getByRole('button', { name: 'Bestätigen' }) as HTMLButtonElement).disabled).toBe(false));
  await fireEvent.click(screen.getByRole('button', { name: 'Bestätigen' }));
  await waitFor(() => expect(document.querySelector('.pinned')).toBeNull());
  await fireEvent.click(screen.getByRole('tab', { name: 'Alle' }));
  expect(screen.getByText('Leck', { selector: '.t' })).toBeTruthy(); // acknowledged: a normal entry now
});

test('the pinned critical entry stays whatever the filter says; its delete button is disabled with a reason', async () => {
  server = [entry({ id: 'c', level: 'critical', title: 'Leck', last_at: iso(3) })];
  render(Center);
  await screen.findByText('Leck');
  await fireEvent.click(screen.getByRole('tab', { name: 'Alle' }));
  expect(document.querySelector('.pinned')?.textContent).toContain('Leck');
  const del = screen.getByRole('button', { name: 'Löschen' }) as HTMLButtonElement;
  expect(del.disabled).toBe(true);
  expect(del.title).toContain('bestätigt');
});

test('a tap marks the entry read and keeps it in the unread view; without a target it expands', async () => {
  server = [entry({ id: 'i', title: 'Info', body: 'Ein langer Text', last_at: iso(90) })];
  render(Center);
  const row = (await screen.findByText('Info', { selector: '.t' })).closest('button')!;
  expect(row.getAttribute('aria-expanded')).toBe('false');
  await fireEvent.click(row);
  await waitFor(() => expect(api.request).toHaveBeenCalledWith('POST', '/me/notifications/i/read'));
  await waitFor(() => expect(row.getAttribute('aria-expanded')).toBe('true'));
  expect(screen.getByText('Info', { selector: '.t' })).toBeTruthy();
  expect(nav.goto).not.toHaveBeenCalled();
});

test('a task notification opens the Aufgaben dashboard and closes the window', async () => {
  server = [entry({ id: 't', title: 'Aufgabe fällig', key: 'task:x:2026-11-23', last_at: iso(90) }), entry({ id: 'o', key: 'other', title: 'Sonst', last_at: iso(100) })];
  const base = api.request.getMockImplementation()!;
  api.request.mockImplementation(async (method: string, path: string) =>
    path === '/dashboards' ? { dashboards: [{ slug: 'licht', template: 'lighting' }, { slug: 'aufgaben', template: 'todo' }] } : base(method, path)
  );
  const onclose = vi.fn();
  render(Center, { onclose });
  await fireEvent.click((await screen.findByText('Aufgabe fällig')).closest('button')!);
  await waitFor(() => expect(nav.goto).toHaveBeenCalledWith('/d/aufgaben'));
  expect(api.request).toHaveBeenCalledWith('POST', '/me/notifications/t/read');
  expect(onclose).toHaveBeenCalled();
});

test('device entries lead to the device only for administrators', async () => {
  server = [entry({ id: 'd', title: 'Batterie', capability_ids: ['cap1'], last_at: iso(90) })];
  const base = api.request.getMockImplementation()!;
  api.request.mockImplementation(async (method: string, path: string) =>
    path === '/devices' ? { devices: [{ id: 'dev9', capabilities: [{ id: 'cap1' }] }] } : base(method, path)
  );
  render(Center, { onclose: vi.fn() });
  let row = (await screen.findByText('Batterie')).closest('button')!;
  await fireEvent.click(row); // not an administrator: no management link, the row only expands
  await waitFor(() => expect(row.getAttribute('aria-expanded')).toBe('true'));
  expect(nav.goto).not.toHaveBeenCalled();
  expect(api.request).not.toHaveBeenCalledWith('GET', '/devices');

  cleanup();
  resetNotifications();
  server[0].read_at = null;
  admin();
  render(Center, { onclose: vi.fn() });
  row = (await screen.findByText('Batterie')).closest('button')!;
  await fireEvent.click(row);
  await waitFor(() => expect(nav.goto).toHaveBeenCalledWith('/admin/devices/dev9'));
});

test('targets: tasks for everyone, device and health only for administrators', () => {
  const list = [entry({ key: 'task:a:1' }), entry({ capability_ids: ['c'] }), entry({ key: 'default:mass_outage' }), entry({ key: 'x' })];
  expect(list.map((e) => notificationTarget(e, false))).toEqual(['tasks', null, null, null]);
  expect(list.map((e) => notificationTarget(e, true))).toEqual(['tasks', 'device', 'health', null]);
});

test('an entry without a capability list (null from an older core) has no target and does not throw', () => {
  const e = entry({ key: 'x', capability_ids: null as unknown as string[] });
  expect(notificationTarget(e, true)).toBeNull();
});

test('a row is deleted with its button', async () => {
  server = [entry({ id: 'i', title: 'Info', last_at: iso(90) }), entry({ id: 'j', title: 'Zwei', last_at: iso(100) })];
  render(Center);
  await screen.findByText('Info', { selector: '.t' });
  const buttons = screen.getAllByRole('button', { name: 'Löschen' }) as HTMLButtonElement[];
  expect(buttons).toHaveLength(2);
  expect(buttons[0].disabled).toBe(false);
  await fireEvent.click(buttons[0]);
  await waitFor(() => expect(api.request).toHaveBeenCalledWith('DELETE', '/me/notifications/i'));
  await waitFor(() => expect(screen.queryByText('Info', { selector: '.t' })).toBeNull());
});

test('the menu offers read-all, delete-read and the settings; entries are disabled when there is nothing to do', async () => {
  server = [entry({ id: 'u', title: 'Ungelesen', last_at: iso(5) })];
  const onclose = vi.fn();
  render(Center, { onclose });
  await screen.findByText('Ungelesen');
  await fireEvent.click(screen.getByRole('button', { name: 'Aktionen für Mitteilungen' }));
  const items = screen.getAllByRole('menuitem');
  expect(items.map((i) => i.textContent)).toEqual(['Alle als gelesen markieren', 'Gelesene löschen', 'Einstellungen für Mitteilungen']);
  expect(items[0].getAttribute('aria-disabled')).toBeNull();
  expect(items[1].getAttribute('aria-disabled')).toBe('true'); // nothing read
  await fireEvent.click(items[0]);
  await waitFor(() => expect(api.request).toHaveBeenCalledWith('POST', '/me/notifications/read-all'));
  await waitFor(() => expect(get(notifications).unread).toBe(0));
  await fireEvent.click(screen.getByRole('button', { name: 'Aktionen für Mitteilungen' }));
  expect(screen.getAllByRole('menuitem')[0].getAttribute('aria-disabled')).toBe('true');
  await fireEvent.click(screen.getAllByRole('menuitem')[2]);
  expect(nav.goto).toHaveBeenCalledWith('/settings/mitteilungen');
  expect(onclose).toHaveBeenCalled();
});

test('"Gelesene löschen" asks first and then deletes the read entries', async () => {
  server = [entry({ id: 'r', title: 'Gelesen', read_at: 'x', last_at: iso(90) }), entry({ id: 'u', title: 'Ungelesen', last_at: iso(100) })];
  render(Center);
  await screen.findByText('Ungelesen');
  await fireEvent.click(screen.getByRole('tab', { name: 'Alle' }));
  await fireEvent.click(screen.getByRole('button', { name: 'Aktionen für Mitteilungen' }));
  await fireEvent.click(screen.getByRole('menuitem', { name: 'Gelesene löschen' }));
  expect(api.request).not.toHaveBeenCalledWith('POST', '/me/notifications/delete-read');
  const dialog = screen.getByRole('dialog');
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Gelesene löschen' }));
  await waitFor(() => expect(api.request).toHaveBeenCalledWith('POST', '/me/notifications/delete-read'));
  await waitFor(() => expect(screen.queryByText('Gelesen', { selector: '.t' })).toBeNull());
  expect(screen.getByText('Ungelesen', { selector: '.t' })).toBeTruthy();
});

test('cancelling the confirmation deletes nothing; a failed delete shows an error', async () => {
  server = [entry({ id: 'r', title: 'Gelesen', read_at: 'x', last_at: iso(90) })];
  render(Center);
  await screen.findByText('Alles erledigt');
  await fireEvent.click(screen.getByRole('tab', { name: 'Alle' }));
  await fireEvent.click(screen.getByRole('button', { name: 'Aktionen für Mitteilungen' }));
  await fireEvent.click(screen.getByRole('menuitem', { name: 'Gelesene löschen' }));
  await fireEvent.click(screen.getByRole('button', { name: 'Abbrechen' }));
  expect(api.request).not.toHaveBeenCalledWith('POST', '/me/notifications/delete-read');
  expect(screen.queryByRole('dialog')).toBeNull();

  const impl = api.request.getMockImplementation()!;
  api.request.mockImplementation(async (method: string, path: string) => {
    if (method === 'DELETE') throw new Error('boom');
    return impl(method, path);
  });
  await fireEvent.click(screen.getByRole('button', { name: 'Löschen' }));
  expect((await screen.findByRole('alert')).textContent).toContain('Das Löschen ist fehlgeschlagen');
});

test('older entries are loaded at the end of the list', async () => {
  server = [entry({ id: 'u', title: 'Ungelesen', last_at: iso(5) })];
  const base = api.request.getMockImplementation()!;
  api.request.mockImplementation(async (method: string, path: string) => {
    if (method === 'GET' && path.includes('cursor=')) return { notifications: [entry({ id: 'older', title: 'Älter', last_at: iso(2000) })], unread: 2, next_cursor: '' };
    if (method === 'GET') return { ...(await base(method, path)), next_cursor: 'c1' };
    return base(method, path);
  });
  render(Center);
  await screen.findByText('Ungelesen', { selector: '.t' });
  await fireEvent.click(await screen.findByRole('button', { name: 'Ältere laden' }));
  await screen.findByText('Älter', { selector: '.t' });
  expect(screen.queryByRole('button', { name: 'Ältere laden' })).toBeNull();
});
