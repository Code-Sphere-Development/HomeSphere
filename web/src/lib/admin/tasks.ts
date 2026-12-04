import { request } from '$lib/api';
import { compareNames } from '$lib/floors';
import { t } from '$lib/i18n';
import type { Level, TaskList } from '$lib/tasks';
import { accessSubjectName } from './access';
import type { AdminUser, Role } from './types';

/** The levels on a list, ascending (spec §6). */
export const LEVELS: Level[] = ['view', 'complete', 'edit'];

/** An entry of a list's access list: a user or a role with a level. */
export interface TaskAccessEntry {
  user_id?: string;
  role_id?: string;
  level: Level;
}

/** An item of GET /admin/tasks/lists: the list with its counts and access list. */
export interface AdminTaskList extends TaskList {
  access: TaskAccessEntry[];
}

/** What an admin sets on a list (PATCH sends only the given fields). */
export interface TaskListSettings {
  name: string;
  icon: string;
  area_id: string;
  person_id: string;
  notify_due: boolean;
  /** HH:MM of the daily overdue digest; "" turns it off. */
  notify_overdue_time: string;
}

const enc = encodeURIComponent;

/** GET /admin/tasks/lists: all lists by name. */
export const listAdminTaskLists = async () => (await request<{ lists: AdminTaskList[] }>('GET', '/admin/tasks/lists')).lists;

export const createTaskList = (name: string) => request<TaskList>('POST', '/admin/tasks/lists', { name });

export const updateTaskList = (id: string, patch: Partial<TaskListSettings>) => request<TaskList>('PATCH', `/admin/tasks/lists/${enc(id)}`, patch);

export const deleteTaskList = (id: string) => request<void>('DELETE', `/admin/tasks/lists/${enc(id)}`);

/** PUT /admin/tasks/lists/{id}/access: replaces the whole access list (a bare array); answers the stored one. */
export async function saveTaskListAccess(id: string, entries: TaskAccessEntry[]): Promise<TaskAccessEntry[]> {
  const body = entries.map((e) => (e.user_id ? { user_id: e.user_id, level: e.level } : { role_id: e.role_id, level: e.level }));
  return (await request<{ access: TaskAccessEntry[] }>('PUT', `/admin/tasks/lists/${enc(id)}/access`, body)).access;
}

/** The same subject (user or role) as e. */
export const sameSubject = (a: TaskAccessEntry, b: TaskAccessEntry) => (a.user_id ?? '') === (b.user_id ?? '') && (a.role_id ?? '') === (b.role_id ?? '');

/** The translated name of a level. */
export const levelLabel = (l: string) => t(`admin.tasks.levels.${l}`);

/** Users first, then roles, each by name (natural, case-insensitive). */
export function sortAccess(entries: TaskAccessEntry[], users: AdminUser[], roles: Role[]): TaskAccessEntry[] {
  return [...entries].sort(
    (a, b) => (a.user_id ? 0 : 1) - (b.user_id ? 0 : 1) || compareNames(accessSubjectName(a, users, roles), accessSubjectName(b, users, roles))
  );
}

/** The access list in one line ("Anna: Bearbeiten, Rolle Familie: Abhaken"); without entries only admins see the list. */
export function accessSummary(entries: TaskAccessEntry[], users: AdminUser[], roles: Role[]): string {
  if (entries.length === 0) return t('admin.tasks.admins_only');
  return sortAccess(entries, users, roles)
    .map((e) => `${accessSubjectName(e, users, roles)}: ${levelLabel(e.level)}`)
    .join(', ');
}

/** A list of a plugin (GET /admin/tasks/plugins); list_id is the task list it was adopted as ("": not adopted). */
export interface TaskPluginList {
  id: string;
  name: string;
  has_due_dates: boolean;
  list_id: string;
}

/** A plugin that provides task lists; error is "unavailable" or "failed" when its lists could not be fetched. */
export interface TaskPlugin {
  id: string;
  name: string;
  available: boolean;
  lists: TaskPluginList[];
  error: string;
}

/** GET /admin/tasks/plugins: the plugins that provide tasks, by name, with their lists. */
export const listTaskPlugins = async () => (await request<{ plugins: TaskPlugin[] }>('GET', '/admin/tasks/plugins')).plugins;

/** POST /admin/tasks/plugins/{id}/adopt: adopts lists of a plugin (visible to admins only until access is granted). */
export const adoptTaskLists = async (pluginId: string, lists: string[]) =>
  (await request<{ lists: TaskList[] }>('POST', `/admin/tasks/plugins/${enc(pluginId)}/adopt`, { lists })).lists;

/** POST /admin/tasks/lists/{id}/sync: reconciles a plugin list with its plugin now. */
export const syncTaskList = (id: string) => request<TaskList>('POST', `/admin/tasks/lists/${enc(id)}/sync`);

/** The source of a list in words: "Lokal", "Plugin xyz" or "Quelle nicht erreichbar". */
export function sourceLabel(l: TaskList): string {
  if (l.source !== 'plugin') return t('admin.tasks.source_local');
  if (l.source_unavailable || l.source_error) return t('admin.tasks.source_unreachable', { plugin: l.plugin_id });
  return t('admin.tasks.source_plugin', { plugin: l.plugin_id });
}

/** The users a task or list can be assigned to (enabled people, no service accounts), by display name. */
export const assignees = (users: AdminUser[]): { id: string; name: string }[] =>
  users
    .filter((u) => u.kind !== 'service' && !u.disabled)
    .map((u) => ({ id: u.id, name: u.display_name }))
    .sort((a, b) => compareNames(a.name, b.name));
