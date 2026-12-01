import { writable, type Readable } from 'svelte/store';
import { ApiError, request } from './api';
import type { Dashboard } from './dashboards';
import { addDays, daysBetween, weekdayOffset, type Rule } from './recur';
import { session } from './stores/session';
import { onAccessChanged, onReconnected, onTasksChanged } from './ws';

/** A level on a list, ascending (spec §6). */
export type Level = 'view' | 'complete' | 'edit';

const rank: Record<string, number> = { view: 1, complete: 2, edit: 3 };

/** Whether level allows need (none/unknown allows nothing). */
export function atLeast(level: string | undefined, need: Level): boolean {
  return (rank[level ?? ''] ?? 0) >= rank[need];
}

/** taskListView of internal/api/task_handlers.go. */
export interface TaskList {
  id: string;
  name: string;
  icon: string;
  area_id: string;
  person_id: string;
  notify_due: boolean;
  notify_overdue_time: string;
  /** The viewer's own level. */
  level: Level;
  open_count: number;
  overdue_count: number;
  /** "local" or "plugin": a plugin list mirrors the list of a plugin (the plugin stays the truth). */
  source: 'local' | 'plugin';
  plugin_id: string;
  /** false: a plugin checklist (no due dates). */
  has_due_dates: boolean;
  /** The plugin cannot be reached: the list is read-only meanwhile. */
  source_unavailable: boolean;
  /** Class of the last failed reconciliation ("" = fine). */
  source_error: string;
}

/** taskView: optional strings are "" when unset. */
export interface Task {
  id: string;
  list_id: string;
  title: string;
  notes: string;
  due_date: string;
  due_time: string;
  assignee_id: string;
  /** The assignee's name ("" without one). */
  assignee_name: string;
  recurrence: Rule | null;
  rotation: string[];
  done_at: string | null;
  done_by: string;
  overdue: boolean;
  recurring: boolean;
  /** The task is a mirror of a plugin's item (its recurrence is edited in the source). */
  external: boolean;
  last_done_at: string | null;
  last_done_by: string;
  /** The version an edit sends back as expected_updated_at. */
  updated_at: string;
}

/** What a task is created or changed with (PATCH sends only the given fields). */
export interface TaskInput {
  title: string;
  notes: string;
  due_date: string;
  due_time: string;
  assignee_id: string;
  recurrence: Rule | null;
  rotation: string[];
}

export interface WeekCell {
  date: string;
  person_id: string;
  person_name: string;
  done: boolean;
  done_by: string;
}

export interface WeekRow {
  task_id: string;
  title: string;
  list_id: string;
  /** The current due date (overdue_since) lies before today. */
  overdue: boolean;
  overdue_since: string;
  cells: WeekCell[];
}

/** The cleaning plan of seven days: rows by list name, then title. */
export interface WeekView extends PlatformDay {
  days: string[];
  rows: WeekRow[];
}

/**
 * The platform's date (its time zone, not the browser's) with the instant
 * it ends: views compare due dates with it, sources reload then.
 */
export interface PlatformDay {
  today: string;
  next_day_at: string;
  /** The ms until next_day_at by the core's clock (independent of the browser's clock). */
  next_day_in_ms?: number;
}

/** A helper person (who can be assigned or take turns). */
export interface Person {
  id: string;
  name: string;
}

export interface ListWithTasks extends PlatformDay {
  list: TaskList;
  tasks: Task[];
}

const enc = encodeURIComponent;

/** GET /tasks/lists: the lists the viewer may see, by name. */
export async function loadTaskLists(): Promise<TaskList[]> {
  return (await request<{ lists: TaskList[] }>('GET', '/tasks/lists')).lists;
}

/** GET /tasks/lists/{id}: open tasks in the standard order; includeDone adds the recently completed ones (404 without view). */
export async function loadTaskList(id: string, includeDone = false): Promise<ListWithTasks> {
  return request<ListWithTasks>('GET', `/tasks/lists/${enc(id)}${includeDone ? '?include=done' : ''}`);
}

export async function createTask(listId: string, input: TaskInput): Promise<Task> {
  return request<Task>('POST', `/tasks/lists/${enc(listId)}/tasks`, input);
}

/**
 * PATCH /tasks/{id} with only the changed fields: recurrence null removes
 * the rule. With expectedUpdatedAt (the updated_at of the task the edit
 * is based on) a task changed meanwhile is 409 conflict.
 */
export async function updateTask(id: string, patch: Partial<TaskInput>, expectedUpdatedAt?: string): Promise<Task> {
  return request<Task>('PATCH', `/tasks/${enc(id)}`, expectedUpdatedAt ? { ...patch, expected_updated_at: expectedUpdatedAt } : patch);
}

export async function deleteTask(id: string): Promise<void> {
  await request<void>('DELETE', `/tasks/${enc(id)}`);
}

/** Completes the task due on expectedDue ("" for an undated one); 409 already_done when it moved on meanwhile. */
export async function completeTask(id: string, expectedDue: string): Promise<Task> {
  return request<Task>('POST', `/tasks/${enc(id)}/complete`, { expected_due: expectedDue });
}

/** Undoes the newest completion (within 10 minutes; 409 undo_expired after). */
export async function undoTask(id: string): Promise<Task> {
  return request<Task>('POST', `/tasks/${enc(id)}/undo`, {});
}

export async function reopenTask(id: string): Promise<Task> {
  return request<Task>('POST', `/tasks/${enc(id)}/reopen`, {});
}

/** GET /tasks/week: the cleaning plan from start (a Monday; "": this week on the platform) over listIds (none: all visible lists). */
export async function loadWeek(listIds: string[], start: string): Promise<WeekView> {
  const q = new URLSearchParams();
  if (listIds.length > 0) q.set('lists', listIds.join(','));
  if (start) q.set('start', start);
  return request<WeekView>('GET', `/tasks/week?${q}`);
}

/** GET /tasks/persons: helper persons by name to choose from (all for editors of a list, else those the viewer's tasks name). */
export async function loadTaskPersons(): Promise<Person[]> {
  return (await request<{ persons: Person[] }>('GET', '/tasks/persons')).persons;
}

/**
 * The Aufgaben dashboard (template "todo") the viewer may open, as a path;
 * "/" when there is none.
 */
export async function taskDashboardPath(): Promise<string> {
  try {
    const { dashboards } = await request<{ dashboards: Dashboard[] }>('GET', '/dashboards');
    const d = dashboards.find((x) => x.template === 'todo');
    return d ? `/d/${enc(d.slug)}` : '/';
  } catch {
    return '/';
  }
}

/** Whether a notification key belongs to a task reminder or the overdue digest (internal/tasks/remind.go). */
export function isTaskNotification(key: string): boolean {
  return key.startsWith('task:') || key.startsWith('tasks-overdue:');
}

// Data in the browser.

/**
 * What a widget shows: loading until the first answer, then ready (data),
 * denied (404: the viewer may not see it; nothing about it is shown) or
 * failed (nothing known). A failed reload keeps the data it had.
 */
export interface FeedState<T> {
  status: 'loading' | 'ready' | 'denied' | 'failed';
  data: T | null;
}

export interface Feed<T> extends Readable<FeedState<T>> {
  /** Loads again now (after an own change, before the WebSocket tells). */
  reload(): void;
}

export interface FeedDeps {
  /** Registers the reload trigger: list ids of tasks_changed, or null for access changes and reconnects. Returns its removal. */
  onChange: (reload: (listIds: string[] | null) => void) => () => void;
  /** Registers the trigger for another signed-in user (the data of the former one must not show). Returns its removal. */
  onSessionChange?: (reset: () => void) => () => void;
}

const feedDeps: FeedDeps = {
  onChange(reload) {
    const offs = [onTasksChanged((ids) => reload(ids)), onAccessChanged(() => reload(null)), onReconnected(() => reload(null))];
    return () => offs.forEach((off) => off());
  },
  onSessionChange: onUserChange
};

/** Calls reset when another user signs in (or the user signs out) after the first known session; returns its removal. */
export function onUserChange(reset: () => void): () => void {
  let user: string | undefined | null = null; // null: not seen yet
  return session.subscribe((s) => {
    if (!s.loaded) return;
    const id = s.state?.authenticated ? s.state.user?.id : undefined;
    if (user !== null && id !== user) reset();
    user = id;
  });
}

/** Longest wait for a day change (timers misbehave beyond ~24 days; a day is plenty). */
const MAX_DAY_WAIT = 86400000;

/** First and longest wait when a reload at the day change brought no new day. */
const DAY_RETRY_MIN = 30000;
const DAY_RETRY_MAX = 300000;

function platformDay(data: unknown): Partial<PlatformDay> {
  return data && typeof data === 'object' ? (data as Partial<PlatformDay>) : {};
}

/**
 * The ms until data's platform day ends (+1 s), or null when it carries
 * none: next_day_in_ms (the core's clock) when given, else next_day_at
 * against the browser's clock.
 */
function untilNextDay(data: unknown): number | null {
  const { next_day_at: at, next_day_in_ms: inMs } = platformDay(data);
  let ms: number;
  if (typeof inMs === 'number') ms = inMs + 1000;
  else if (typeof at === 'string') ms = Date.parse(at) - Date.now() + 1000;
  else return null;
  return Number.isFinite(ms) ? Math.min(MAX_DAY_WAIT, Math.max(1000, ms)) : null;
}

/**
 * A data source of the task widgets, after the pattern of the health
 * source: loaded while subscribed, reloaded when tasks_changed names a
 * list it concerns, when the viewer's rights change, after a reconnect
 * and when the platform's day ends (data carrying next_day_at), so
 * "heute"/"überfällig" follow the date. A reload at the day change that
 * brings the same day again (clocks apart, a failed load) waits longer
 * each time (30 s doubling to 5 min) instead of reloading every second.
 * The data is dropped when the last subscriber leaves and when another
 * user signs in. The core answers with the viewer's own rights, so
 * nothing foreign is revealed.
 */
export function createFeed<T>(load: () => Promise<T>, concerns: (listIds: string[]) => boolean, deps: FeedDeps = feedDeps): Feed<T> {
  let seq = 0;
  let active = false;
  const initial: FeedState<T> = { status: 'loading', data: null };
  let current = initial;
  let runNow = () => {};
  const store = writable<FeedState<T>>(current, (set) => {
    active = true;
    let dayTimer: ReturnType<typeof setTimeout> | undefined;
    let lastDay: string | undefined;
    let retry = 0;
    const run = async (atDayChange = false) => {
      const my = ++seq;
      let next: FeedState<T>;
      try {
        next = { status: 'ready', data: await load() };
      } catch (e) {
        if (e instanceof ApiError && e.status === 404) next = { status: 'denied', data: null };
        else next = current.data !== null ? current : { status: 'failed', data: null };
      }
      if (my !== seq) return;
      current = next;
      set(current);
      clearTimeout(dayTimer);
      const day = platformDay(current.data).next_day_at;
      let wait = untilNextDay(current.data);
      if (atDayChange && wait !== null && day === lastDay) {
        retry = retry ? Math.min(DAY_RETRY_MAX, retry * 2) : DAY_RETRY_MIN;
        wait = retry;
      } else if (day !== lastDay) retry = 0;
      lastDay = day;
      if (wait !== null) dayTimer = setTimeout(() => void run(true), wait);
    };
    runNow = () => void run();
    void run();
    const off = deps.onChange((ids) => {
      if (ids === null || concerns(ids)) void run();
    });
    const offSession = deps.onSessionChange?.(() => {
      current = initial;
      set(current);
      void run();
    });
    return () => {
      active = false;
      seq++;
      clearTimeout(dayTimer);
      off();
      offSession?.();
      // The next subscriber (perhaps another user) starts from nothing.
      current = initial;
      set(current);
    };
  });
  return {
    subscribe: store.subscribe,
    reload: () => {
      if (active) runNow();
    }
  };
}

/** The lists the viewer may see (with level and counts), reloaded on every change of any list. */
export const taskLists = createFeed(loadTaskLists, () => true);

/** What the info chip `info_tasks` shows: open tasks due today and overdue over the visible lists. */
export interface DueCounts extends PlatformDay {
  /** The number of lists the viewer may see. */
  lists: number;
  due_today: number;
  overdue: number;
}

/**
 * The due counts over every list the viewer may see: overdue from the list
 * counts of the core, due today from the open tasks of each list (whose
 * answers also carry the platform's date).
 */
export async function loadDueCounts(): Promise<DueCounts> {
  const lists = await loadTaskLists();
  const details = await Promise.all(lists.map((l) => loadTaskList(l.id)));
  const day: PlatformDay = details[0] ?? { today: '', next_day_at: '' };
  return {
    today: day.today,
    next_day_at: day.next_day_at,
    ...(day.next_day_in_ms !== undefined ? { next_day_in_ms: day.next_day_in_ms } : {}),
    lists: lists.length,
    due_today: details.reduce((n, d) => n + d.tasks.filter((x) => !x.done_at && x.due_date === d.today).length, 0),
    overdue: lists.reduce((n, l) => n + l.overdue_count, 0)
  };
}

/** The due counts of info_tasks, reloaded on every change of any list and at the platform's day change. */
export const taskDue = createFeed(loadDueCounts, () => true);

/** The helper persons (names of assignees and rotations). */
export const taskPersons = createFeed(loadTaskPersons, () => false);

// Display.

type Tr = (key: string, params?: Record<string, string | number>) => string;

/**
 * The due date as text, never only as colour: "heute", "morgen",
 * "überfällig seit 3 Tagen", "in 4 Tagen", or the date further out; with
 * the time when one is set. today is the viewer's local date.
 */
export function dueText(t: Tr, due: string, time: string, today: string, overdue: boolean, formatDay: (d: string) => string): string {
  if (!due) return '';
  const days = daysBetween(today, due);
  let text: string;
  if (overdue || days < 0) {
    const since = Math.max(1, -days);
    text = since === 1 ? t('tasks.due.overdue_one') : t('tasks.due.overdue_other', { n: since });
  } else if (days === 0) text = t('tasks.due.today');
  else if (days === 1) text = t('tasks.due.tomorrow');
  else if (days < 7) text = t('tasks.due.in_days', { n: days });
  else text = t('tasks.due.on', { date: formatDay(due) });
  return time ? `${text}, ${time}` : text;
}

/** Short form of a person's name for narrow cells: the first word, at most 10 characters. */
export function shortName(name: string): string {
  const first = name.trim().split(/\s+/)[0] ?? '';
  return first.length > 10 ? `${first.slice(0, 9)}…` : first;
}

/** Monday of the week of d. */
export function mondayOf(d: string): string {
  return addDays(d, -weekdayOffset(d));
}
