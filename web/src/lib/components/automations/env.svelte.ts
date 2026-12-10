import { getContext, setContext } from 'svelte';
import { listRoles, listUsers, type Role } from '$lib/admin/types';
import { request } from '$lib/api';
import { loadDevices } from '$lib/devices';
import { capRefs, listAutomations, type CapRef, type Issue, type SummaryRefs } from '$lib/automations';

export interface ModeRef {
  id: string;
  name: string;
  kind: 'switch' | 'select';
  options: string[];
}
export interface PersonRef {
  id: string;
  name: string;
}
export interface TaskListRef {
  id: string;
  name: string;
}
export interface CalendarRef {
  id: string;
  name: string;
}
export interface TimerRef {
  id: string;
  name: string;
}
export interface AreaRef {
  id: string;
  name: string;
  /** "Erdgeschoss · Küche": the floor first, as rooms are ordered (by floor, then by name). */
  label: string;
}
export interface AutomationRef {
  id: string;
  name: string;
}
export interface TaskRef {
  id: string;
  title: string;
}

/** Sorted by name, as people read it ("Liste 2" before "Liste 10"). */
export const byName = <T>(list: T[], name: (x: T) => string): T[] =>
  [...list].sort((a, b) => name(a).localeCompare(name(b), undefined, { numeric: true, sensitivity: 'base' }));

export interface UserRef {
  id: string;
  display_name: string;
  is_admin: boolean;
  disabled: boolean;
}

/** What the editors of one rule share: the things a rule can refer to, who is editing and the findings of validation. */
export class EditorEnv {
  caps = $state<CapRef[]>([]);
  modes = $state<ModeRef[]>([]);
  persons = $state<PersonRef[]>([]);
  users = $state<UserRef[]>([]);
  roles = $state<Role[]>([]);
  /** Task lists by name; the open tasks per list, loaded on demand (loadTasks), by title. */
  taskLists = $state<TaskListRef[]>([]);
  tasks = $state<Record<string, TaskRef[]>>({});
  /** Calendars by name (all sources). */
  calendars = $state<CalendarRef[]>([]);
  /** Recipient groups by name and the notification channels (optional: a failure leaves them empty). */
  notifyGroups = $state<{ id: string; name: string }[]>([]);
  notifyChannels = $state<string[]>([]);
  issues = $state<Issue[]>([]);
  /** The person editing is an administrator (allow_security, platform health kinds). */
  isAdmin = $state(false);
  /** The rule's owner is an administrator: only then may it react to platform problems. */
  ownerIsAdmin = $state(true);
  /** The rule may command security relevant capabilities. */
  allowSecurity = $state(false);
  /** The rule's kind and, for an event rule, the ids of its triggers (what a trigger condition can name). */
  ruleKind = $state<'event' | 'state'>('event');
  /** The rule being edited ('' while it is new) and all rules by name: what the switching action and condition can name. */
  ruleId = $state('');
  automations = $state<AutomationRef[]>([]);
  /** The rooms by floor and name. */
  areas = $state<AreaRef[]>([]);
  /** The timer helpers by name. */
  timers = $state<TimerRef[]>([]);
  triggerIds = $state<string[]>([]);

  /** Loads what rules refer to (devices, modes, persons, users, roles); throws on a failed request. */
  /** Which reference lists could be loaded; a list that failed is not used to judge references or owners. */
  loaded = $state({ caps: false, modes: false, persons: false, users: false, roles: false, taskLists: false, calendars: false, automations: false, timers: false, areas: false });

  /**
   * Loads what rules refer to (devices, modes, persons, users, roles, task lists).
   * One failed request does not discard the others; the first error is thrown afterwards.
   */
  async load(): Promise<void> {
    const [devices, modes, persons, users, roles, taskLists, calendars, rules, timers, areas] = await Promise.allSettled([
      loadDevices(),
      request<{ modes: ModeRef[] }>('GET', '/admin/modes'),
      request<{ persons: PersonRef[] }>('GET', '/admin/persons'),
      listUsers(),
      listRoles(),
      request<{ lists: TaskListRef[] }>('GET', '/admin/tasks/lists'),
      request<{ sources: { calendars: CalendarRef[] }[] }>('GET', '/admin/calendars/sources'),
      listAutomations(),
      request<{ timers: TimerRef[] }>('GET', '/admin/timers'),
      request<{ areas: { id: string; name: string; floor_id: string | null }[]; floors: { id: string; name: string; level: number }[] }>('GET', '/admin/areas')
    ]);
    if (devices.status === 'fulfilled') this.caps = capRefs(devices.value);
    if (modes.status === 'fulfilled') this.modes = modes.value.modes;
    if (persons.status === 'fulfilled') this.persons = byName(persons.value.persons, (p) => p.name);
    if (users.status === 'fulfilled') this.users = users.value;
    if (roles.status === 'fulfilled') this.roles = roles.value;
    if (taskLists.status === 'fulfilled') this.taskLists = byName(taskLists.value.lists.map(({ id, name }) => ({ id, name })), (l) => l.name);
    if (calendars.status === 'fulfilled') this.calendars = byName(calendars.value.sources.flatMap((x) => x.calendars.map(({ id, name }) => ({ id, name }))), (c) => c.name);
    if (rules.status === 'fulfilled') this.automations = byName(rules.value.map(({ id, name }) => ({ id, name })), (a) => a.name);
    if (timers.status === 'fulfilled') this.timers = byName(timers.value.timers.map(({ id, name }) => ({ id, name })), (x) => x.name);
    if (areas.status === 'fulfilled') {
      const floors = new Map(areas.value.floors.map((f) => [f.id, f]));
      this.areas = areas.value.areas
        .map((a) => {
          const floor = a.floor_id ? floors.get(a.floor_id) : undefined;
          return { id: a.id, name: a.name, label: floor ? `${floor.name} · ${a.name}` : a.name, level: floor?.level ?? Number.MAX_SAFE_INTEGER };
        })
        .sort((x, y) => x.level - y.level || x.name.localeCompare(y.name, undefined, { numeric: true, sensitivity: 'base' }))
        .map(({ id, name, label }) => ({ id, name, label }));
    }
    this.loaded = {
      caps: devices.status === 'fulfilled',
      modes: modes.status === 'fulfilled',
      persons: persons.status === 'fulfilled',
      users: users.status === 'fulfilled',
      roles: roles.status === 'fulfilled',
      taskLists: taskLists.status === 'fulfilled',
      calendars: calendars.status === 'fulfilled',
      automations: rules.status === 'fulfilled',
      timers: timers.status === 'fulfilled',
      areas: areas.status === 'fulfilled'
    };
    // Groups and channels only enrich the notify editor: not loading them is no error.
    const [groups, channels] = await Promise.allSettled([
      request<{ groups?: { id: string; name: string }[] }>('GET', '/admin/notify/groups'),
      request<{ channels?: string[] }>('GET', '/admin/notify/channels')
    ]);
    if (groups.status === 'fulfilled') this.notifyGroups = byName((groups.value.groups ?? []).map(({ id, name }) => ({ id, name })), (g) => g.name);
    if (channels.status === 'fulfilled') this.notifyChannels = [...(channels.value.channels ?? [])].sort();
    const failed = [devices, modes, persons, users, roles, taskLists, calendars, rules, timers, areas].find((r) => r.status === 'rejected');
    if (failed) throw (failed as PromiseRejectedResult).reason;
  }

  /** The users a task can be assigned to (enabled), by display name. */
  get assignableUsers(): UserRef[] {
    return byName(this.users.filter((u) => !u.disabled), (u) => u.display_name);
  }

  /**
   * Whether a user is an enabled administrator, as the core counts it; undefined
   * while the users could not be loaded (then the core decides).
   */
  isEnabledAdmin(id: string | undefined): boolean | undefined {
    if (!this.loaded.users) return undefined;
    const u = this.users.find((x) => x.id === id);
    return !!u && u.is_admin && !u.disabled;
  }

  /** Loads the open tasks of a list once (for the task filter); a failure leaves the list without tasks. */
  async loadTasks(listId: string): Promise<void> {
    if (!listId || this.tasks[listId]) return;
    try {
      const res = await request<{ tasks: TaskRef[] }>('GET', `/tasks/lists/${encodeURIComponent(listId)}`);
      this.tasks[listId] = byName(res.tasks.map(({ id, title }) => ({ id, title })), (x) => x.title);
    } catch {
      this.tasks[listId] = [];
    }
  }

  cap = (id: unknown): CapRef | undefined => (typeof id === 'string' ? this.caps.find((c) => c.id === id) : undefined);

  get refs(): SummaryRefs {
    return {
      cap: (id) => this.cap(id),
      mode: (id) => this.modes.find((m) => m.id === id)?.name,
      person: (id) => this.persons.find((p) => p.id === id)?.name,
      taskUser: (id) => this.users.find((u) => u.id === id)?.display_name ?? this.persons.find((p) => p.id === id)?.name,
      user: (id) => this.users.find((u) => u.id === id)?.display_name,
      role: (id) => this.roles.find((r) => r.id === id)?.name,
      taskList: (id) => this.taskLists.find((l) => l.id === id)?.name,
      calendar: (id) => this.calendars.find((c) => c.id === id)?.name,
      task: (id) => Object.values(this.tasks).flat().find((x) => x.id === id)?.title,
      automation: (id) => this.automations.find((a) => a.id === id)?.name,
      timer: (id) => this.timers.find((x) => x.id === id)?.name,
      area: (id) => this.areas.find((a) => a.id === id)?.label
    };
  }
}

const KEY = Symbol('automation-editor');
export const setEnv = (e: EditorEnv) => setContext(KEY, e);
export const getEnv = (): EditorEnv => getContext<EditorEnv>(KEY) ?? new EditorEnv();
