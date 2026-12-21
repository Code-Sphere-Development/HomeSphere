import { writable } from 'svelte/store';
import { mdiAlertOctagon, mdiAlertOutline, mdiInformationOutline } from '@mdi/js';
import { request } from './api';
import { formatDate, locale, t } from './i18n';
import { get } from 'svelte/store';
import { isTaskNotification, taskDashboardPath } from './tasks';
import { loadDevices } from './devices';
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

/** Newest first, grouped by local calendar day (Heute, Gestern, else the date). */
export interface DayGroup {
  /** yyyy-mm-dd of the local day; also the key of the group. */
  key: string;
  label: string;
  items: NotificationEntry[];
}

const dayKey = (d: Date): string => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;

export function groupByDay(items: NotificationEntry[], now: Date = new Date()): DayGroup[] {
  const today = dayKey(now);
  const y = new Date(now);
  y.setDate(y.getDate() - 1);
  const yesterday = dayKey(y);
  const groups: DayGroup[] = [];
  for (const e of sortEntries(items)) {
    const d = new Date(e.last_at);
    const key = dayKey(d);
    let g = groups[groups.length - 1];
    if (!g || g.key !== key) {
      const label =
        key === today
          ? t('notify.today')
          : key === yesterday
            ? t('notify.yesterday')
            : formatDate(d, { weekday: 'long', day: 'numeric', month: 'long', ...(d.getFullYear() !== now.getFullYear() ? { year: 'numeric' } : {}) });
      g = { key, label, items: [] };
      groups.push(g);
    }
    g.items.push(e);
  }
  return groups;
}

/** "vor 12 Min." within the last hour, else the time of day. */
export function entryTime(e: NotificationEntry, now: Date = new Date()): string {
  const at = new Date(e.last_at);
  const mins = Math.floor((now.getTime() - at.getTime()) / 60000);
  if (mins >= 0 && mins < 60) {
    return new Intl.RelativeTimeFormat(get(locale), { numeric: 'auto', style: 'short' }).format(-mins, 'minute');
  }
  return formatDate(at, { timeStyle: 'short' });
}

/** Where an entry leads; only what the core really provides, no guesses. */
export type Target = 'tasks' | 'device' | 'health';

const HEALTH_KEYS = new Set(['default:device_stale', 'default:mass_outage']);

export function notificationTarget(e: NotificationEntry, isAdmin: boolean): Target | null {
  if (isTaskNotification(e.key)) return 'tasks';
  // The management pages are for administrators only.
  if (!isAdmin) return null;
  // An entry without a device may arrive as null from an older core.
  if ((e.capability_ids ?? []).length > 0) return 'device';
  if (HEALTH_KEYS.has(e.key.replace(/#flapping$/, ''))) return 'health';
  return null;
}

/** The path of a target; null if it cannot be resolved (the caller then just expands the entry). */
export async function targetPath(e: NotificationEntry, target: Target): Promise<string | null> {
  try {
    if (target === 'tasks') return await taskDashboardPath();
    if (target === 'device') {
      const ids = new Set(e.capability_ids ?? []);
      const d = (await loadDevices()).find((x) => x.capabilities.some((c) => ids.has(c.id)));
      return d ? `/admin/devices/${encodeURIComponent(d.id)}` : null;
    }
    const { dashboards } = await request<{ dashboards: { slug: string; template: string }[] }>('GET', '/dashboards');
    const h = dashboards.find((x) => x.template === 'health');
    return h ? `/d/${encodeURIComponent(h.slug)}` : '/admin/health';
  } catch {
    return null;
  }
}
