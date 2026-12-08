// @vitest-environment happy-dom
import { beforeEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { get } from 'svelte/store';
import { locale } from '$lib/i18n';
import { notifications, onNotificationMessage, sortEntries, applyEntry, resetNotifications, type NotificationEntry } from '$lib/notify';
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

function entry(over: Partial<NotificationEntry>): NotificationEntry {
  return {
    id: 'a', level: 'info', title: 'Titel', body: '', key: '', capability_ids: [], created_at: '2026-11-21T10:00:00Z',
    last_at: '2026-11-21T10:00:00Z', read_at: null, acked_at: null, count: 1, ...over
  };
}

let server: NotificationEntry[];

beforeEach(() => {
  cleanup();
  locale.set('de');
  resetNotifications();
  server = [];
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

test('the panel opens, lists newest first with level words, and Escape closes it', async () => {
  server = [
    entry({ id: 'old', title: 'Alt', last_at: '2026-11-21T09:00:00Z', read_at: 'x' }),
    entry({ id: 'new', title: 'Neu da', level: 'critical', last_at: '2026-11-21T11:00:00Z', count: 3 })
  ];
  render(Bell);
  const btn = await screen.findByRole('button', { name: /Mitteilungen/ });
  await fireEvent.click(btn);
  expect(btn.getAttribute('aria-expanded')).toBe('true');
  const dialog = screen.getByRole('dialog', { name: 'Mitteilungen' });
  const titles = [...dialog.querySelectorAll('.title')].map((e) => e.textContent);
  expect(titles).toEqual(['Neu da', 'Alt']);
  expect(dialog.textContent).toContain('Kritisch'); // the level as a word, not only colour
  expect(dialog.textContent).toContain('3×');
  await fireEvent.keyDown(window, { key: 'Escape' });
  expect(screen.queryByRole('dialog')).toBeNull();
  expect(document.activeElement).toBe(btn);
});

test('read, acknowledge and read-all go through the API and update the list', async () => {
  server = [entry({ id: 'c', level: 'critical', title: 'Leck' }), entry({ id: 'i', title: 'Info', last_at: '2026-11-21T09:00:00Z' })];
  render(Center);
  await screen.findByText('Leck');
  expect(screen.getAllByText('Neu')).toHaveLength(2);

  await fireEvent.click(screen.getByRole('button', { name: 'Bestätigen' }));
  await waitFor(() => expect(api.request).toHaveBeenCalledWith('POST', '/me/notifications/c/ack'));
  await waitFor(() => expect(screen.queryByRole('button', { name: 'Bestätigen' })).toBeNull());
  expect(screen.getByText('Bestätigt')).toBeTruthy();

  await fireEvent.click(screen.getByRole('button', { name: 'Als gelesen markieren' }));
  await waitFor(() => expect(api.request).toHaveBeenCalledWith('POST', '/me/notifications/i/read'));
  await waitFor(() => expect(screen.queryAllByText('Neu')).toHaveLength(0));

  server.push(entry({ id: 'n', title: 'Noch eine', last_at: '2026-11-21T12:00:00Z' }));
  onNotificationMessage({ notification: server[2], unread: 1 });
  await screen.findByText('Noch eine');
  await fireEvent.click(screen.getByRole('button', { name: 'Alle als gelesen markieren' }));
  await waitFor(() => expect(api.request).toHaveBeenCalledWith('POST', '/me/notifications/read-all'));
  await waitFor(() => expect(get(notifications).unread).toBe(0));
});

test('an empty center says so', async () => {
  render(Center);
  expect(await screen.findByText('Keine Mitteilungen.')).toBeTruthy();
});

test('a task reminder leads to the Aufgaben dashboard', async () => {
  server = [entry({ id: 't', key: 'task:x:2026-11-23' }), entry({ id: 'o', key: 'other', last_at: '2026-11-20T10:00:00Z' })];
  const get = api.request.getMockImplementation()!;
  api.request.mockImplementation(async (method: string, path: string) =>
    path === '/dashboards' ? { dashboards: [{ slug: 'licht', template: 'lighting' }, { slug: 'aufgaben', template: 'todo' }] } : get(method, path)
  );
  nav.goto.mockReset();
  const onclose = vi.fn();
  render(Center, { onclose });
  const buttons = await screen.findAllByRole('button', { name: 'Zu den Aufgaben' });
  expect(buttons).toHaveLength(1); // only the task entry
  await fireEvent.click(buttons[0]);
  await waitFor(() => expect(nav.goto).toHaveBeenCalledWith('/d/aufgaben'));
  expect(onclose).toHaveBeenCalled();
});

test('an entry is deleted with its button; an unacknowledged critical one cannot be', async () => {
  server = [entry({ id: 'c', level: 'critical', title: 'Leck' }), entry({ id: 'i', title: 'Info', last_at: '2026-11-21T09:00:00Z' })];
  render(Center);
  await screen.findByText('Leck');
  const buttons = screen.getAllByRole('button', { name: 'Löschen' }) as HTMLButtonElement[];
  expect(buttons).toHaveLength(2);
  expect(buttons[0].disabled).toBe(true); // critical, not acknowledged
  expect(buttons[0].title).toContain('bestätigt');
  expect(buttons[1].disabled).toBe(false);
  await fireEvent.click(buttons[1]);
  await waitFor(() => expect(api.request).toHaveBeenCalledWith('DELETE', '/me/notifications/i'));
  await waitFor(() => expect(screen.queryByText('Info')).toBeNull());

  await fireEvent.click(screen.getByRole('button', { name: 'Bestätigen' }));
  await waitFor(() => expect((screen.getByRole('button', { name: 'Löschen' }) as HTMLButtonElement).disabled).toBe(false));
});

test('"Gelesene löschen" asks first and then deletes the read entries', async () => {
  server = [
    entry({ id: 'r', title: 'Gelesen', read_at: 'x' }),
    entry({ id: 'u', title: 'Ungelesen', last_at: '2026-11-21T09:00:00Z' })
  ];
  render(Center);
  await screen.findByText('Gelesen');
  await fireEvent.click(screen.getByRole('button', { name: 'Gelesene löschen' }));
  expect(api.request).not.toHaveBeenCalledWith('POST', '/me/notifications/delete-read');
  const dialog = screen.getByRole('dialog');
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Gelesene löschen' }));
  await waitFor(() => expect(api.request).toHaveBeenCalledWith('POST', '/me/notifications/delete-read'));
  await waitFor(() => expect(screen.queryByText('Gelesen')).toBeNull());
  expect(screen.getByText('Ungelesen')).toBeTruthy();
});

test('cancelling the confirmation deletes nothing; a failed delete shows an error', async () => {
  server = [entry({ id: 'r', title: 'Gelesen', read_at: 'x' })];
  render(Center);
  await screen.findByText('Gelesen');
  await fireEvent.click(screen.getByRole('button', { name: 'Gelesene löschen' }));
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
