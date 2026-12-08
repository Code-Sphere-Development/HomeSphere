import { writable } from 'svelte/store';
import { mdiAlertOctagon, mdiAlertOutline, mdiInformationOutline } from '@mdi/js';
import { request } from './api';
import type { NotificationMessage } from './ws';

export type Level = 'info' | 'warning' | 'critical';

/** An entry of the notification center (internal/notify Entry). */
export interface NotificationEntry {
  id: string;
  level: Level;
  title: string;
  body: string;
  key: string;
  capability_ids: string[];
  created_at: string;
  last_at: string;
  read_at: string | null;
  acked_at: string | null;
  /** How many occurrences the entry summarizes. */
  count: number;
}

export interface NotifyState {
  items: NotificationEntry[];
  unread: number;
  /** Cursor of the next (older) page; '' at the end. */
  next: string;
  loaded: boolean;
  failed: boolean;
}

interface Page {
  notifications: NotificationEntry[];
  unread: number;
  next_cursor: string;
}

/** Level icon: the level is also written out, never colour alone. */
export const levelIcons: Record<Level, string> = {
  info: mdiInformationOutline,
  warning: mdiAlertOutline,
  critical: mdiAlertOctagon
};

/** Newest first: last occurrence, then id (the order of the server). */
export function sortEntries(items: NotificationEntry[]): NotificationEntry[] {
  return [...items].sort((a, b) => (a.last_at === b.last_at ? (a.id < b.id ? 1 : -1) : a.last_at < b.last_at ? 1 : -1));
}

/** Adds or replaces an entry of a live message; the list stays newest first. */
export function applyEntry(state: NotifyState, e: NotificationEntry, unread: number): NotifyState {
  const items = sortEntries([e, ...state.items.filter((i) => i.id !== e.id)]);
  return { ...state, items, unread };
}

const empty: NotifyState = { items: [], unread: 0, next: '', loaded: false, failed: false };

export const notifications = writable<NotifyState>(empty);

let current = empty;
notifications.subscribe((v) => (current = v));

export function resetNotifications(): void {
  notifications.set(empty);
}

/** (Re)loads the first page. */
export async function loadNotifications(): Promise<void> {
  try {
    const p = await request<Page>('GET', '/me/notifications?limit=50');
    notifications.set({ items: p.notifications, unread: p.unread, next: p.next_cursor, loaded: true, failed: false });
  } catch {
    notifications.update((s) => ({ ...s, failed: true }));
  }
}

/** Appends the next older page. */
export async function loadMoreNotifications(): Promise<void> {
  if (!current.next) return;
  try {
    const p = await request<Page>('GET', `/me/notifications?limit=50&cursor=${encodeURIComponent(current.next)}`);
    notifications.update((s) => {
      const seen = new Set(s.items.map((i) => i.id));
      return { ...s, items: [...s.items, ...p.notifications.filter((i) => !seen.has(i.id))], unread: p.unread, next: p.next_cursor };
    });
  } catch {
    notifications.update((s) => ({ ...s, failed: true }));
  }
}

/** A live message of the WebSocket: an entry is merged in, anything else reloads. */
export function onNotificationMessage(m: NotificationMessage): void {
  const e = m.notification as NotificationEntry | undefined;
  if (e && typeof e.id === 'string' && m.unread >= 0) {
    notifications.update((s) => applyEntry(s, e, m.unread));
  } else {
    void loadNotifications();
  }
}

export async function markRead(id: string): Promise<void> {
  await request('POST', `/me/notifications/${encodeURIComponent(id)}/read`);
  await loadNotifications();
}

export async function ack(id: string): Promise<void> {
  await request('POST', `/me/notifications/${encodeURIComponent(id)}/ack`);
  await loadNotifications();
}

export async function markAllRead(): Promise<void> {
  await request('POST', '/me/notifications/read-all');
  await loadNotifications();
}

/** An unacknowledged critical entry cannot be deleted (the server answers 409). */
export const isDeletable = (e: NotificationEntry): boolean => !(e.level === 'critical' && !e.acked_at);

export async function deleteNotification(id: string): Promise<void> {
  await request('DELETE', `/me/notifications/${encodeURIComponent(id)}`);
  await loadNotifications();
}

/** Deletes all read entries that are not pending acknowledgement. */
export async function deleteReadNotifications(): Promise<void> {
  await request('POST', '/me/notifications/delete-read');
  await loadNotifications();
}

/** A member of a recipient group (notify.Member). */
export interface GroupMember {
  kind: 'user' | 'device';
  id: string;
}

/** A recipient group of notifications (not a device group). */
export interface NotifyGroup {
  id: string;
  name: string;
  members: GroupMember[];
}

export const listNotifyGroups = async () => (await request<{ groups: NotifyGroup[] }>('GET', '/admin/notify/groups')).groups;
export const listNotifyChannels = async () => (await request<{ channels: string[] }>('GET', '/admin/notify/channels')).channels;
export const saveNotifyGroup = (g: { id?: string; name: string; members: GroupMember[] }) =>
  g.id
    ? request<NotifyGroup>('PUT', `/admin/notify/groups/${encodeURIComponent(g.id)}`, { name: g.name, members: g.members })
    : request<NotifyGroup>('POST', '/admin/notify/groups', { name: g.name, members: g.members });
export const deleteNotifyGroup = (id: string) => request('DELETE', `/admin/notify/groups/${encodeURIComponent(id)}`);
