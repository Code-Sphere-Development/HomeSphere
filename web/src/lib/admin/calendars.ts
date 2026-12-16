import { ApiError, request } from '$lib/api';
import { errorMessage } from '$lib/errors';
import { compareNames } from '$lib/floors';
import { locale, t } from '$lib/i18n';
import { get } from 'svelte/store';
import { accessSubjectName } from './access';
import type { AdminUser, Role } from './types';

/** The levels on a calendar, ascending (spec §8). */
export const CALENDAR_LEVELS = ['view', 'edit'] as const;
export type CalendarLevel = (typeof CALENDAR_LEVELS)[number];

/** An entry of a calendar's access list: a user or a role with a level. */
export interface CalendarAccessEntry {
  user_id?: string;
  role_id?: string;
  level: CalendarLevel;
}

/** adminCalendarView of internal/api/calendar_handlers.go. */
export interface AdminCalendar {
  id: string;
  source_id: string;
  url: string;
  name: string;
  /** "#rrggbb" or "" (the palette colour). */
  color: string;
  writable: boolean;
  /** Problems found while reading its events (rrule_unsupported, tz_unknown, truncated); left out when there are none. */
  problems?: string[];
}

/** calendarSourceView: a source with its calendars; the password is only writable. */
export interface CalendarSource {
  id: string;
  kind: 'caldav' | 'ics' | 'plugin';
  name: string;
  url: string;
  /** The plugin of a source of kind "plugin" (its calendars' url is the plugin's calendar id). */
  plugin_id: string;
  username: string;
  has_secret: boolean;
  interval_min: number;
  last_sync_at: string | null;
  /** An error class (auth, not_found, …) or "". */
  last_error: string;
  calendars: AdminCalendar[];
}

/** A calendar a discovery found (remoteCalendarView). */
export interface RemoteCalendar {
  url: string;
  name: string;
  color: string;
  writable: boolean;
}

/** The kinds the add flow offers; iCloud is a preset of caldav. */
export type SourceChoice = 'icloud' | 'caldav' | 'ics' | 'plugin';
export const ICLOUD_URL = 'https://caldav.icloud.com';

const enc = encodeURIComponent;
const base = '/admin/calendars';

/** A plugin that provides calendars (GET /admin/calendars/plugins). */
export interface CalendarPlugin {
  id: string;
  name: string;
  available: boolean;
}

/** GET /admin/calendars/plugins: the enabled plugins that provide calendars, by name. */
export const listCalendarPlugins = async () => (await request<{ plugins: CalendarPlugin[] }>('GET', `${base}/plugins`)).plugins;

/** GET /admin/calendars/sources: all sources (by name) with their calendars. */
export const listCalendarSources = async () => (await request<{ sources: CalendarSource[] }>('GET', `${base}/sources`)).sources;

export interface NewSource {
  kind: 'caldav' | 'ics' | 'plugin';
  name: string;
  url: string;
  /** Only for kind "plugin". */
  plugin_id?: string;
  username: string;
  password?: string;
  interval_min: number;
  calendars: RemoteCalendar[];
}
export const createCalendarSource = (body: NewSource) => request<CalendarSource>('POST', `${base}/sources`, body);

/** What a source's settings change (PATCH sends only the given fields; password "" removes it). */
export interface SourcePatch {
  name?: string;
  url?: string;
  username?: string;
  password?: string;
  interval_min?: number;
}
export const updateCalendarSource = (id: string, patch: SourcePatch) => request<CalendarSource>('PATCH', `${base}/sources/${enc(id)}`, patch);
export const deleteCalendarSource = (id: string) => request<void>('DELETE', `${base}/sources/${enc(id)}`);
export const syncCalendarSource = (id: string) => request<CalendarSource>('POST', `${base}/sources/${enc(id)}/sync`);

/**
 * POST /admin/calendars/sources/discover: checks a connection and lists what it offers, storing nothing.
 * With sourceId the stored password is used (another url, username or kind needs a password).
 */
export const discoverCalendars = (req: { kind: 'caldav' | 'ics' | 'plugin'; url?: string; pluginId?: string; username?: string; password?: string; sourceId?: string }) =>
  request<{ calendars: RemoteCalendar[]; event_count: number }>('POST', `${base}/sources/discover`, {
    kind: req.kind,
    ...(req.pluginId ? { plugin_id: req.pluginId } : {}),
    ...(req.url !== undefined ? { url: req.url } : {}),
    ...(req.username !== undefined ? { username: req.username } : {}),
    ...(req.password !== undefined ? { password: req.password } : {}),
    ...(req.sourceId ? { source_id: req.sourceId } : {})
  });

/** PATCH /admin/calendars/sources/{id}/calendars: the calendars of the source become exactly these (urls a discovery returned). */
export const setSourceCalendars = (id: string, calendars: RemoteCalendar[]) => request<CalendarSource>('PATCH', `${base}/sources/${enc(id)}/calendars`, { calendars });

export const updateCalendar = (id: string, patch: { name?: string; color?: string }) => request<AdminCalendar>('PATCH', `${base}/${enc(id)}`, patch);

export const loadCalendarAccess = async (id: string) => (await request<{ access: CalendarAccessEntry[] }>('GET', `${base}/${enc(id)}/access`)).access;

/** PUT /admin/calendars/{id}/access: replaces the whole access list (a bare array); answers the stored one. */
export async function saveCalendarAccess(id: string, entries: CalendarAccessEntry[]): Promise<CalendarAccessEntry[]> {
  const body = entries.map((e) => (e.user_id ? { user_id: e.user_id, level: e.level } : { role_id: e.role_id, level: e.level }));
  return (await request<{ access: CalendarAccessEntry[] }>('PUT', `${base}/${enc(id)}/access`, body)).access;
}

/** The same subject (user or role) as b. */
export const sameSubject = (a: CalendarAccessEntry, b: CalendarAccessEntry) => (a.user_id ?? '') === (b.user_id ?? '') && (a.role_id ?? '') === (b.role_id ?? '');

/** The translated name of a level. */
export const levelLabel = (l: string) => t(`admin.calendars.levels.${l}`);

/** Users first, then roles, each by name (natural, case-insensitive). */
export function sortAccess(entries: CalendarAccessEntry[], users: AdminUser[], roles: Role[]): CalendarAccessEntry[] {
  return [...entries].sort(
    (a, b) => (a.user_id ? 0 : 1) - (b.user_id ? 0 : 1) || compareNames(accessSubjectName(a, users, roles), accessSubjectName(b, users, roles))
  );
}

/** The kind of a source as shown: iCloud (a CalDAV source on icloud.com), CalDAV or ICS-Abo. */
export function kindLabel(s: Pick<CalendarSource, 'kind' | 'url'>): string {
  if (s.kind === 'ics') return t('admin.calendars.kinds.ics');
  if (s.kind === 'plugin') return t('admin.calendars.kinds.plugin');
  return t(`admin.calendars.kinds.${isICloud(s.url) ? 'icloud' : 'caldav'}`);
}

/** Whether the address is iCloud's (host icloud.com or below). */
export function isICloud(url: string): boolean {
  try {
    const host = new URL(url).hostname.toLowerCase();
    return host === 'icloud.com' || host.endsWith('.icloud.com');
  } catch {
    return false;
  }
}

/** The text of an error class of a calendar server (never server text). */
export function errorClassText(cls: string): string {
  const key = `admin.calendars.errors.${cls}`;
  const s = t(key);
  return s === key ? t('admin.calendars.errors.unknown') : s;
}

/** Error classes of a plugin source: its page in the administration helps (reconnect, logs). */
export const PLUGIN_ERROR_CLASSES = ['plugin_auth', 'plugin_error', 'plugin_unavailable'];

/** The administration page of the plugin behind a source (null for other kinds). */
export const pluginPageHref = (s: Pick<CalendarSource, 'kind' | 'plugin_id'>): string | null =>
  s.kind === 'plugin' && s.plugin_id ? `/admin/plugins/${encodeURIComponent(s.plugin_id)}` : null;

/** A failed request as text: the class of a failing calendar server in words, else the usual message. */
export function calendarErrorMessage(e: unknown): string {
  if (e instanceof ApiError && e.code === 'calendar_remote') return errorClassText(e.errorClass);
  return errorMessage(e);
}

/** The text of a problem of a calendar (rrule_unsupported, tz_unknown, truncated); unknown codes are not shown. */
export function problemText(code: string): string {
  const key = `admin.calendars.problem.${code}`;
  const s = t(key);
  return s === key ? '' : s;
}

/** The last sync as date and time ("noch nie" without one). */
export function syncText(iso: string | null): string {
  if (!iso) return t('admin.calendars.never');
  return new Intl.DateTimeFormat(get(locale), { dateStyle: 'medium', timeStyle: 'short' }).format(new Date(iso));
}

/** The status of a source in words: the error class, waiting for the first sync, or fine. */
export function statusText(s: Pick<CalendarSource, 'last_error' | 'last_sync_at'>): string {
  if (s.last_error) {
    // The list wants a short text; the source's page and the notices have the full one.
    const short = t(`admin.calendars.status_short.${s.last_error}`);
    return short === `admin.calendars.status_short.${s.last_error}` ? errorClassText(s.last_error) : short;
  }
  return s.last_sync_at ? t('admin.calendars.status_ok') : t('admin.calendars.status_pending');
}
