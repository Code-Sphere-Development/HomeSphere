import { ApiError, request } from './api';
import { coverCommandLabel } from './coverKinds';
import { t } from './i18n';
import type { Capability, Device } from './devices';
import { displayName } from '$lib/text';

/*
 * Automations (Spec TP4 §5, §9). The Go model (internal/automations/model.go)
 * is the source of truth for the definition JSON.
 *
 * Round trip: the editor never rebuilds a definition from its own idea of the
 * fields. It edits a deep copy of what the core sent, in place, so a field the
 * UI does not render (recipients.admins, all_users, trigger_capability, fields
 * of a newer version) is saved exactly as it was loaded. A built-in default
 * rule edited in the UI must keep its recipients, or every send fails.
 */

// eslint-disable-next-line @typescript-eslint/no-explicit-any
export type Node = { type: string } & Record<string, any>;

export interface Override {
  kind: 'minutes' | 'until_time' | 'until_mode' | 'never';
  value?: number | string;
}

/** A definition document: version 1 of the core's model, plus whatever fields it has. */
// eslint-disable-next-line @typescript-eslint/no-explicit-any
export type Definition = Record<string, any>;

export type RunMode = 'single' | 'restart' | 'queued' | 'parallel';
export type RuleKind = 'event' | 'state';

/** internal/automations Automation, plus the default it was created as. */
export interface Automation {
  id: string;
  name: string;
  description: string;
  kind: RuleKind;
  enabled: boolean;
  owner_user_id: string;
  run_mode: RunMode;
  queue_limit: number;
  allow_security: boolean;
  override: Override;
  definition: Definition;
  origin: string;
  origin_ref: string;
  created_at: string;
  updated_at: string;
  revision: number;
  paused_reason: string;
  paused_capability_id: string;
  /** Set for the built-in default rules (water_leak, …); '' for others. */
  default_id: string;
  /** Start of the newest run (null: never ran) and its result ('' then). */
  last_run_at: string | null;
  last_result: string;
  /** A manual override currently holds the rule off. */
  locked: boolean;
}

/** The selected IDs that are none of the loaded options (deleted, or not visible): kept, shown as unknown. */
export const missingIds = (selected: string[], known: { id: string }[]): string[] => selected.filter((id) => !known.some((k) => k.id === id));

/** The IDs of the rules an open health problem names (detail.automation_ids of the automation_* kinds). */
export function problemRuleIds(problems: { kind: string; detail?: Record<string, unknown> | null }[]): Set<string> {
  const ids = new Set<string>();
  for (const p of problems) {
    if (!p.kind.startsWith('automation_')) continue;
    const list = p.detail?.automation_ids;
    if (Array.isArray(list)) for (const id of list) if (typeof id === 'string') ids.add(id);
  }
  return ids;
}

/** Whether a rule belongs under the "problems" filter: its last run failed or was refused, it is paused, or a health problem names it. */
export const hasProblem = (a: Pick<Automation, 'id' | 'last_result' | 'paused_reason'>, problemIds: Set<string>): boolean =>
  a.last_result === 'error' || a.last_result === 'refused' || a.paused_reason !== '' || problemIds.has(a.id);

/** What the editor changes of a rule (id and revision identify the stored one). */
export interface Draft {
  id: string;
  revision: number;
  name: string;
  description: string;
  kind: RuleKind;
  enabled: boolean;
  owner_user_id: string;
  run_mode: RunMode;
  queue_limit: number;
  allow_security: boolean;
  override: Override;
  definition: Definition;
}

export const RUN_MODES: RunMode[] = ['queued', 'single', 'restart', 'parallel'];
export const OVERRIDE_KINDS: Override['kind'][] = ['minutes', 'until_time', 'until_mode', 'never'];
export const DEFAULT_QUEUE_LIMIT = 10;
export const MAX_QUEUE_LIMIT = 100;
export const MAX_DEPTH = 10;
export const MAX_NODES = 100;
const MAX_SECONDS = 7 * 24 * 3600;
export const WEEKDAYS = ['mon', 'tue', 'wed', 'thu', 'fri', 'sat', 'sun'] as const;
export const COMPARE_OPS = ['eq', 'ne', 'gt', 'lt', 'ge', 'le'] as const;
export const OP_SYMBOL: Record<string, string> = { eq: '=', ne: '≠', gt: '>', lt: '<', ge: '≥', le: '≤' };

export const TRIGGER_TYPES = ['state', 'event', 'time', 'sun', 'interval', 'mode', 'presence', 'health', 'availability', 'task_due', 'task_completed', 'calendar_event', 'timer_finished'] as const;
export const CONDITION_TYPES = ['state', 'mode', 'presence', 'time_window', 'weekday', 'sun', 'and', 'or', 'not', 'script', 'calendar_active', 'trigger', 'automation_active', 'timer'] as const;
export const ACTION_TYPES = ['command', 'set_mode', 'notify', 'delay', 'wait', 'if', 'choose', 'script', 'stop', 'task_create', 'automation', 'timer', 'brightness_step', 'mqtt_publish'] as const;
/** The placeholders of a notify action's title and body (the core fills them in; {state:<capability id>} is the open one). */
export const PLACEHOLDERS = ['device', 'capability', 'area', 'value', 'time', 'date', 'trigger_id'] as const;
const PLACEHOLDER_RE = /\{(device|capability|area|value|time|date|trigger_id|state:[A-Za-z0-9_-]{1,64})\}/g;
/** Limits of the mqtt_publish action, as the core checks them. */
/** Topics of the core itself; the topics of plugins (mqtt_topics) are refused by the core as well. */
export const RESERVED_TOPICS = ['smarthome', 'homesphere'];
export const MQTT_PAYLOAD_MAX = 64 * 1024;
export const MQTT_TOPIC_MAX = 512;
const STATE_PLACEHOLDER_RE = /\{state:([A-Za-z0-9_-]{1,64})\}/g;
/** The capability IDs {state:<id>} placeholders in a text name. */
export const statePlaceholderIds = (text: string): string[] => [...text.matchAll(STATE_PLACEHOLDER_RE)].map((m) => m[1]);

/** Limits of trigger ids, as the core checks them. */
export const TRIGGER_ID_MAX = 64;
export const TRIGGER_IDS_MAX = 50;
/** The most rules one automation node names. */
export const AUTOMATION_IDS_MAX = 50;
/** Task triggers: driven by the task lists, never awaited by a wait action. */
export const TASK_TRIGGER_TYPES = ['task_due', 'task_completed'] as const;
/** Limits of the calendar trigger and condition, as the core checks them. */
export const CALENDAR_OFFSET_MAX = 1440;
export const CALENDAR_MATCH_MAX = 200;
export const CALENDAR_IDS_MAX = 50;
/** Limits of task_create, as the core checks them. */
export const TASK_TITLE_MAX = 200;
export const TASK_NOTES_MAX = 4000;
export const TASK_DUE_DAYS_MAX = 365;
/** The commands of a light: what a command on all lights of a room may be. */
export const LIGHT_COMMANDS = ['turn_on', 'turn_off', 'toggle', 'set_brightness', 'set_color_temp', 'set_color'] as const;
/** The largest brightness step (percentage points) either way. */
export const BRIGHTNESS_STEP_MAX = 100;
/** The actions of the timer action. */
export const TIMER_ACTIONS = ['start', 'pause', 'cancel', 'finish'] as const;
export const TIMER_STATES = ['idle', 'active', 'paused'] as const;
/** Health kinds that are never resolved: a health trigger cannot wait on them (for_seconds). */
export const UNRESOLVED_HEALTH_KINDS = ['mass_outage', 'command_unconfirmed'];
/** Triggers a wait action can await besides the conditions. */
export const AWAIT_TRIGGER_TYPES = ['event', 'availability', 'health'] as const;

/** Health trigger kinds about devices; anything else is administrator information (see validate.go). */
export const DEVICE_HEALTH_KINDS = ['unavailable', 'unresponsive', 'stale', 'battery_low', 'signal_weak', 'device_fault', 'command_unconfirmed'];
export const PLATFORM_HEALTH_KINDS = [
  'mass_outage',
  'plugin_down',
  'plugin_restarting',
  'launcher_gone',
  'bridge_disconnected',
  'disk_low',
  'backup_old',
  'backup_failed',
  'backup_target_failed',
  'backup_remote_failed',
  'events_dropped',
  'admin_without_2fa',
  'plugin_isolation_disabled',
  'insecure_external_access',
  'many_failed_logins',
  'secrets_unreadable',
  'mqtt_broker_down',
  'stream_proxy_crashing',
  'automation_broken_reference',
  'automation_flapping',
  'automation_failing',
  'automation_refused',
  'automation_owner_missing',
  'automation_events_dropped',
  'automation_no_location',
  'automation_override_store_failed',
  'automation_sensor_uncovered',
  'app_unreachable',
  'supervisor_unreachable'
];

/** Whether a health kind reports platform problems (only for rules of administrators). */
export const isPlatformHealthKind = (kind: string): boolean => !DEVICE_HEALTH_KINDS.includes(kind);

/** The health kinds a rule of this owner may react to, device kinds first. */
export function healthKindChoices(ownerIsAdmin: boolean): string[] {
  return ownerIsAdmin ? [...DEVICE_HEALTH_KINDS, ...PLATFORM_HEALTH_KINDS] : [...DEVICE_HEALTH_KINDS];
}

// --- Values of nodes -------------------------------------------------------

export const str = (n: Record<string, unknown> | null | undefined, k: string): string => (typeof n?.[k] === 'string' ? (n[k] as string) : '');
export const num = (n: Record<string, unknown> | null | undefined, k: string): number => (typeof n?.[k] === 'number' ? (n[k] as number) : 0);
export const list = (n: Record<string, unknown> | null | undefined, k: string): Node[] => (Array.isArray(n?.[k]) ? (n![k] as Node[]) : []);
export const strings = (n: Record<string, unknown> | null | undefined, k: string): string[] =>
  Array.isArray(n?.[k]) ? (n![k] as unknown[]).filter((x): x is string => typeof x === 'string') : [];

/** Deep copy of a JSON value. */
export const clone = <T>(v: T): T => JSON.parse(JSON.stringify(v)) as T;

/** The times of day of a time trigger: `at`, or `times` (sorted, as saved). */
export const triggerTimes = (n: Record<string, unknown> | null | undefined): string[] => {
  const times = strings(n, 'times');
  return times.length ? times : typeof n?.at === 'string' ? [n.at] : [''];
};

/**
 * Sets the times of a time trigger: one time stays the plain `at` (older rules
 * and versions read it unchanged), several become `times`, sorted. A duplicate
 * is dropped.
 */
export function setTriggerTimes(n: Node, times: string[]): void {
  const list = times.filter((x, i) => times.indexOf(x) === i).sort();
  if (list.length > 1) {
    n.times = list;
    delete n.at;
  } else {
    n.at = list[0] ?? '';
    delete n.times;
  }
}

/** A time to offer for a new row: an hour after the last one, free of the others. */
export function nextFreeTime(times: string[]): string {
  const last = /^(\d\d):(\d\d)$/.exec([...times].sort().pop() ?? '');
  let mins = last ? Number(last[1]) * 60 + Number(last[2]) : 7 * 60 - 60;
  for (let i = 0; i < 24 * 60; i++) {
    mins = (mins + 60) % (24 * 60);
    const s = `${String(Math.floor(mins / 60)).padStart(2, '0')}:${String(mins % 60).padStart(2, '0')}`;
    if (!times.includes(s)) return s;
  }
  return '';
}

/** A new node of a type with the fields the core needs to accept it as a starting point. */
export function newNode(role: 'trigger' | 'condition' | 'action', type: string): Node {
  switch (type) {
    case 'state':
      return { type };
    case 'event':
      return { type, events: [] };
    case 'time':
      return { type, at: '07:00' };
    case 'sun':
      return role === 'condition' ? { type, event: 'sunset', when: 'after' } : { type, event: 'sunset' };
    case 'interval':
      return { type, minutes: 15 };
    case 'presence':
      return { type, person_id: 'anyone', to: 'present' };
    case 'availability':
      return { type, to: 'unavailable' };
    case 'time_window':
      return { type, from: '22:00', to: '06:00' };
    case 'weekday':
      return { type, weekdays: ['mon', 'tue', 'wed', 'thu', 'fri'] };
    case 'and':
    case 'or':
    case 'not':
      return { type, items: [{ type: 'state' }] };
    case 'script':
      return { type, source: '' };
    case 'notify':
      return { type, level: 'info', title: '', body: '', recipients: { admins: true } };
    case 'delay':
      return { type, seconds: 60 };
    case 'wait':
      return { type, until: { type: 'state' }, timeout_seconds: 300 };
    case 'if':
      return { type, condition: { type: 'state' }, then: [{ type: 'stop' }] };
    case 'choose':
      return { type, options: [{ condition: { type: 'state' }, actions: [{ type: 'stop' }] }] };
    case 'calendar_event':
      return { type, edge: 'start', offset_min: 0 };
    case 'trigger':
      return { type, ids: [] };
    case 'automation':
      return { type, automation_ids: [], enabled: false };
    case 'automation_active':
      return { type, automation_ids: [] };
    case 'brightness_step':
      return { type, capability_id: '', step: 10 };
    case 'mqtt_publish':
      return { type, topic: '', payload: '' };
    case 'timer_finished':
      return { type, timer_id: '' };
    case 'timer':
      return role === 'action' ? { type, timer_id: '', action: 'start' } : { type, timer_id: '', to: 'active' };
    case 'task_create':
      return { type, list_id: '', title: '', due_in_days: 0 };
    default:
      return { type };
  }
}

/** A state rule's targets are commands; the core accepts them without a type, the editor wants it. */
export function normalizeStateTargets(def: Definition): void {
  for (const k of ['target', 'else_target']) {
    const n = def[k] as Node | null | undefined;
    if (n && typeof n === 'object' && !n.type) n.type = 'command';
  }
}

export const emptyEventDefinition = (): Definition => ({ version: 1, triggers: [{ type: 'state' }], conditions: [], actions: [] });
export const emptyStateDefinition = (): Definition => ({
  version: 1,
  condition: { type: 'state' },
  target: { type: 'command' },
  else_target: null,
  delay_seconds: 0
});

/** A draft for a new rule of a kind. */
export function newDraft(kind: RuleKind, owner: string): Draft {
  return {
    id: '',
    revision: 0,
    name: '',
    description: '',
    kind,
    enabled: false,
    owner_user_id: owner,
    run_mode: 'queued',
    queue_limit: DEFAULT_QUEUE_LIMIT,
    allow_security: false,
    override: { kind: 'minutes', value: 60 },
    definition: kind === 'event' ? emptyEventDefinition() : emptyStateDefinition()
  };
}

/** The draft of a stored rule: a deep copy, so editing never touches the loaded rule. */
export function draftOf(a: Automation): Draft {
  return clone({
    id: a.id,
    revision: a.revision,
    name: a.name,
    description: a.description,
    kind: a.kind,
    enabled: a.enabled,
    owner_user_id: a.owner_user_id,
    run_mode: a.run_mode,
    queue_limit: a.queue_limit,
    allow_security: a.allow_security,
    override: a.override,
    definition: a.definition
  });
}

/**
 * The body to save a draft: PATCH for a stored rule (with the revision that was
 * read), the creation body for a new one. allowSecurity is sent only for
 * administrators, who are the only ones to see the switch. The definition is the
 * edited copy as it is, with every field it had.
 */
export function savePayload(d: Draft, opts: { isAdmin: boolean }): Record<string, unknown> {
  const body: Record<string, unknown> = {
    name: d.name.trim(),
    description: d.description,
    owner_user_id: d.owner_user_id,
    run_mode: d.run_mode,
    queue_limit: d.queue_limit,
    override: d.override,
    definition: d.definition
  };
  if (opts.isAdmin) body.allow_security = d.allow_security;
  if (d.id) body.revision = d.revision;
  else {
    body.kind = d.kind;
    body.enabled = d.enabled;
  }
  return body;
}

// --- Capabilities for the pickers -------------------------------------------

/** A capability as the pickers and summaries know it. */
export interface CapRef {
  id: string;
  label: string;
  deviceName: string;
  name: string;
  type: string;
  display_type: string;
  commands: string[];
  attributes: Record<string, unknown>;
  security_relevant: boolean;
  require_pin: boolean;
}

export function capRefs(devices: Device[]): CapRef[] {
  return devices.flatMap((d) =>
    d.capabilities.map((c: Capability) => ({
      id: c.id,
      label: !c.name || c.name === displayName(d.name) ? displayName(d.name) : `${displayName(d.name)} · ${c.name}`,
      deviceName: displayName(d.name),
      name: c.name,
      type: c.type,
      display_type: c.display_type,
      commands: c.commands ?? [],
      attributes: c.attributes ?? {},
      security_relevant: c.security_relevant,
      require_pin: c.require_pin
    }))
  );
}

/** The options of a capability picker: filtered by type and search text, always by name. */
export function pickerOptions(caps: CapRef[], opts: { types?: string[]; query?: string; accept?: (c: CapRef) => boolean; keep?: string } = {}): CapRef[] {
  const q = (opts.query ?? '').trim().toLowerCase();
  return caps
    .filter((c) => c.id === opts.keep || ((!opts.types || opts.types.includes(c.type)) && (!opts.accept || opts.accept(c)) && (!q || c.label.toLowerCase().includes(q))))
    .sort((a, b) => a.label.localeCompare(b.label, undefined, { numeric: true, sensitivity: 'base' }) || a.id.localeCompare(b.id));
}

export type ValueKind = { kind: 'onoff' } | { kind: 'locked' } | { kind: 'options'; options: string[] } | { kind: 'number'; unit: string } | { kind: 'text' };

/** What values a capability's state has (what the state trigger or condition compares). */
export function valueKind(cap: CapRef | undefined): ValueKind {
  if (!cap) return { kind: 'text' };
  const opts = (k: string) => (Array.isArray(cap.attributes[k]) ? (cap.attributes[k] as unknown[]).map(String) : []);
  switch (cap.type) {
    case 'switch':
    case 'light':
    case 'fan':
    case 'binary_sensor':
      return { kind: 'onoff' };
    case 'lock':
      return { kind: 'locked' };
    case 'select':
      return { kind: 'options', options: opts('options') };
    case 'climate':
      return { kind: 'options', options: opts('modes') };
    case 'sensor': {
      // A text sensor (zone, phase of the sun) names its values: choose among them.
      const labels = labelsOf(cap);
      if (labels) return { kind: 'options', options: Object.keys(labels) };
      return { kind: 'number', unit: typeof cap.attributes.unit === 'string' ? cap.attributes.unit : '' };
    }
    case 'number':
    case 'cover':
      return { kind: 'number', unit: typeof cap.attributes.unit === 'string' ? cap.attributes.unit : '' };
    default:
      return { kind: 'text' };
  }
}

/** The value_labels of a capability (raw value -> text), if it has any. */
function labelsOf(cap: CapRef): Record<string, string> | null {
  const l = cap.attributes?.value_labels;
  return l && typeof l === 'object' && !Array.isArray(l) && Object.keys(l).length > 0 ? (l as Record<string, string>) : null;
}

/** A state value in words that fit the capability ("nass" for a water sensor that is on). */
export function valueLabel(cap: CapRef | undefined, v: unknown): string {
  const word = typeof v === 'boolean' ? (v ? 'on' : 'off') : typeof v === 'string' ? v : null;
  if (word === null) return v === undefined || v === null ? '' : String(v);
  const own = cap && labelsOf(cap)?.[word];
  if (typeof own === 'string' && own) return own;
  if (word === 'on' || word === 'off') {
    const specific = `automations.values.${cap?.display_type ?? ''}.${word}`;
    const s = t(specific);
    if (s !== specific) return s;
  }
  const key = `state.${word}`;
  const s = t(key);
  return s === key ? word : s;
}

// --- Commands --------------------------------------------------------------

export interface ParamDef {
  name: string;
  kind: 'number' | 'string' | 'color' | 'bool' | 'text';
  /** The only accepted values (repeat); more may come from the capability's attributes (send_key, select_source). */
  enum?: string[];
  optional?: boolean;
  min?: number;
  max?: number;
}

/** The parameters of the commands (internal/devices captypes.go). */
export const COMMAND_PARAMS: Record<string, ParamDef[]> = {
  set_brightness: [{ name: 'value', kind: 'number', min: 0, max: 100 }],
  set_color_temp: [{ name: 'kelvin', kind: 'number', min: 1500, max: 9000 }],
  set_color: [{ name: 'rgb', kind: 'color' }],
  set_position: [{ name: 'value', kind: 'number', min: 0, max: 100 }],
  set_mode: [{ name: 'mode', kind: 'string' }],
  set_target_temperature: [{ name: 'value', kind: 'number' }],
  set_percentage: [{ name: 'value', kind: 'number', min: 0, max: 100 }],
  set_value: [{ name: 'value', kind: 'number' }],
  select_option: [{ name: 'option', kind: 'string' }],
  set_volume: [{ name: 'value', kind: 'number', min: 0, max: 100 }],
  mute: [{ name: 'muted', kind: 'bool' }],
  select_source: [{ name: 'source', kind: 'string' }],
  shuffle: [{ name: 'shuffle', kind: 'bool' }],
  repeat: [{ name: 'mode', kind: 'string', enum: ['off', 'all', 'one'] }],
  play_media: [
    { name: 'id', kind: 'string' },
    { name: 'kind', kind: 'string', optional: true }
  ],
  send_key: [{ name: 'key', kind: 'string' }]
};

/** The parameters of a command on a capability of the given type: set_value is a number, but free text on a text capability. */
export function paramsFor(command: string, capType?: string): ParamDef[] {
  if (command === 'set_value' && capType === 'text') return [{ name: 'value', kind: 'text' }];
  return COMMAND_PARAMS[command] ?? [];
}

export const commandLabel = (name: string, cap?: { type: string; display_type?: string }): string => {
  if (cap?.type === 'cover' && ['open', 'close', 'stop'].includes(name)) return coverCommandLabel(t, cap.display_type, name);
  const key = `commands.${name}`;
  const s = t(key);
  return s === key ? name : s;
};

// --- Durations -------------------------------------------------------------

export type DurationUnit = 'seconds' | 'minutes' | 'hours' | 'days';
const UNIT_SECONDS: Record<DurationUnit, number> = { seconds: 1, minutes: 60, hours: 3600, days: 86400 };

/** The largest unit that divides the seconds evenly (90 s → 90 seconds, 7200 → 2 hours). */
export function splitDuration(seconds: number): { amount: number; unit: DurationUnit } {
  if (!Number.isFinite(seconds) || seconds <= 0) return { amount: 0, unit: 'minutes' };
  for (const unit of ['days', 'hours', 'minutes'] as const) {
    if (seconds % UNIT_SECONDS[unit] === 0) return { amount: seconds / UNIT_SECONDS[unit], unit };
  }
  return { amount: seconds, unit: 'seconds' };
}

export const joinDuration = (amount: number, unit: DurationUnit): number => Math.round(amount * UNIT_SECONDS[unit]);

/** "1 h 30 min" for a number of seconds. */
export function formatDuration(seconds: number): string {
  let rest = Math.max(0, Math.round(seconds));
  if (rest === 0) return `0 ${t('automations.dur.s')}`;
  const parts: string[] = [];
  for (const [unit, size] of [['d', 86400], ['h', 3600], ['min', 60], ['s', 1]] as const) {
    const n = Math.floor(rest / size);
    rest -= n * size;
    if (n > 0) parts.push(`${n} ${t(`automations.dur.${unit}`)}`);
  }
  return parts.join(' ');
}

// --- Validation (mirror of internal/automations/validate.go) ---------------

export type IssueCode =
  | 'unknown_type'
  | 'missing_field'
  | 'unknown_ref'
  | 'invalid_value'
  | 'too_deep'
  | 'too_many'
  | 'security_not_allowed'
  | 'pin_protected'
  | 'owner_not_admin'
  | 'owner_no_right';

export const ISSUE_CODES: IssueCode[] = [
  'unknown_type',
  'missing_field',
  'unknown_ref',
  'invalid_value',
  'too_deep',
  'too_many',
  'security_not_allowed',
  'pin_protected',
  'owner_not_admin',
  'owner_no_right'
];

/** A validation finding: the core's code, the path of the node ("actions[2].then[0].name") and an optional detail (the core's own text). */
export interface Issue {
  code: IssueCode;
  path: string;
  detail?: string;
  /** The core would accept it: shown as a hint, never blocks saving (the core is authoritative). */
  warning?: boolean;
}

export interface RefLookup {
  capability?: (id: string) => { security_relevant: boolean; require_pin: boolean } | undefined;
  modeExists?: (id: string) => boolean;
  personExists?: (id: string) => boolean;
  /** Whether a user exists (task nodes name users; a helper person id of an older rule stays valid). */
  userExists?: (id: string) => boolean;
  /** Whether a task list exists (the owner's level on it is the core's to judge). */
  taskListExists?: (id: string) => boolean;
  /** Whether a calendar exists (the owner's level on it is the core's to judge). */
  calendarExists?: (id: string) => boolean;
  /** Whether a rule exists (for the automation action and condition). */
  automationExists?: (id: string) => boolean;
  /** Whether a timer helper exists. */
  timerExists?: (id: string) => boolean;
  /** Whether a room (area) exists. */
  areaExists?: (id: string) => boolean;
}

export interface ValidateOpts {
  refs?: RefLookup;
  /** Whether the rule's owner is an administrator (platform health triggers need one). */
  ownerIsAdmin?: boolean;
}

/** The most times of day one time trigger lists (as in the core). */
export const MAX_TIMES = 48;
const TIME_RE = /^([01][0-9]|2[0-3]):[0-5][0-9]$/;
const isNode = (v: unknown): v is Node => typeof v === 'object' && v !== null && !Array.isArray(v) && typeof (v as Node).type === 'string';
const blank = (v: unknown) => v === undefined || v === null || v === '';
/** Missing as the core reads a JSON value: absent or null ("" and false are values). */
const missing = (v: unknown) => v === undefined || v === null;

/** Reads a capability state (so a wait on it is re-checked on changes). */
function readsCapability(n: Node): boolean {
  if (n.type === 'state' || n.type === 'mode' || n.type === 'presence' || n.type === 'timer') return true;
  return ['and', 'or', 'not'].includes(n.type) && list(n, 'items').some(readsCapability);
}

/** Checks a draft the way the core does on saving; all findings, not only the first. */
export function validateDraft(d: Draft, o: ValidateOpts = {}): Issue[] {
  const out: Issue[] = [];
  const bad = (code: IssueCode, path: string, detail?: string) => out.push({ code, path, detail });
  const warn = (code: IssueCode, path: string) => out.push({ code, path, warning: true });
  const refs = o.refs ?? {};
  const ownerIsAdmin = o.ownerIsAdmin ?? true;
  let nodes = 0;
  // The ids of the event rule's triggers (null in a state rule, which has none).
  let triggerIds: Set<string> | null = null;

  const name = d.name.trim();
  if (!name) bad('missing_field', 'name');
  else if ([...name].length > 100) bad('invalid_value', 'name');
  if ([...d.description].length > 2000) bad('invalid_value', 'description');
  if (!d.owner_user_id) bad('missing_field', 'owner_user_id');
  if (!['single', 'restart', 'queued', 'parallel'].includes(d.run_mode)) bad('invalid_value', 'run_mode');
  if (!Number.isInteger(d.queue_limit) || d.queue_limit < 1 || d.queue_limit > MAX_QUEUE_LIMIT) bad('invalid_value', 'queue_limit');
  override(d.override);

  function override(ov: Override) {
    switch (ov.kind) {
      case 'never':
        if (ov.value !== undefined && ov.value !== null) bad('invalid_value', 'override.value');
        break;
      case 'minutes': {
        const n = ov.value;
        if (typeof n !== 'number' || !Number.isInteger(n) || n < 1 || n > MAX_SECONDS / 60) bad('invalid_value', 'override.value');
        break;
      }
      case 'until_time':
        if (typeof ov.value !== 'string' || !TIME_RE.test(ov.value)) bad('invalid_value', 'override.value');
        break;
      case 'until_mode':
        if (typeof ov.value !== 'string' || ov.value === '') bad('missing_field', 'override.value');
        else if (refs.modeExists && !refs.modeExists(ov.value)) bad('unknown_ref', 'override.value');
        break;
      default:
        bad(blank(ov.kind) ? 'missing_field' : 'invalid_value', 'override.kind');
    }
  }

  const count = (path: string, depth: number): boolean => {
    if (depth > MAX_DEPTH) {
      bad('too_deep', path);
      return false;
    }
    if (++nodes > MAX_NODES) {
      if (nodes === MAX_NODES + 1) bad('too_many', path);
      return false;
    }
    return true;
  };

  const capRef = (id: unknown, path: string) => {
    if (blank(id)) return bad('missing_field', path);
    if (typeof id === 'string' && refs.capability && !refs.capability(id)) bad('unknown_ref', path);
  };
  const modeRef = (id: unknown, path: string) => {
    if (blank(id)) return bad('missing_field', path);
    if (typeof id === 'string' && refs.modeExists && !refs.modeExists(id)) bad('unknown_ref', path);
  };
  const adminOwner = (path: string) => {
    if (!ownerIsAdmin) bad('owner_not_admin', path);
  };
  const weekdayList = (n: Node, path: string) =>
    strings(n, 'weekdays').forEach((w, i) => {
      if (!(WEEKDAYS as readonly string[]).includes(w)) bad('invalid_value', `${path}.weekdays[${i}]`);
    });

  function leaf(n: Node, path: string, trigger: boolean) {
    switch (n.type) {
      case 'state': {
        capRef(n.capability_id, `${path}.capability_id`);
        const op = str(n, 'op');
        if (op) {
          if (!(COMPARE_OPS as readonly string[]).includes(op)) bad('invalid_value', `${path}.op`);
          if (missing(n.value)) bad('missing_field', `${path}.value`);
        }
        if (!op && str(n, 'key') && missing(n.value) && missing(n.to)) bad('missing_field', `${path}.value`);
        const f = num(n, 'for_seconds');
        if (f < 0 || f > MAX_SECONDS) bad('invalid_value', `${path}.for_seconds`);
        break;
      }
      case 'event':
        capRef(n.capability_id, `${path}.capability_id`);
        if (strings(n, 'events').length === 0) bad('missing_field', `${path}.events`);
        strings(n, 'events').forEach((e, i) => {
          if (e === '') bad('invalid_value', `${path}.events[${i}]`);
        });
        break;
      case 'time': {
        const times = strings(n, 'times');
        if (str(n, 'at') && times.length) bad('invalid_value', `${path}.times`);
        else if (!str(n, 'at') && !times.length) bad('missing_field', `${path}.at`);
        else if (str(n, 'at') && !TIME_RE.test(str(n, 'at'))) bad('invalid_value', `${path}.at`);
        if (times.length > MAX_TIMES) bad('invalid_value', `${path}.times`);
        times.forEach((x, i) => {
          if (!TIME_RE.test(x) || times.indexOf(x) !== i) bad('invalid_value', `${path}.times[${i}]`);
        });
        weekdayList(n, path);
        break;
      }
      case 'sun':
        if (!['sunrise', 'sunset'].includes(str(n, 'event'))) bad('invalid_value', `${path}.event`);
        if (num(n, 'offset_minutes') < -720 || num(n, 'offset_minutes') > 720) bad('invalid_value', `${path}.offset_minutes`);
        if (!trigger && !['before', 'after'].includes(str(n, 'when'))) bad('invalid_value', `${path}.when`);
        break;
      case 'interval': {
        const m = num(n, 'minutes');
        if (m < 1 || m > MAX_SECONDS / 60) bad('invalid_value', `${path}.minutes`);
        break;
      }
      case 'mode':
        modeRef(n.mode_id, `${path}.mode_id`);
        break;
      case 'presence': {
        const p = str(n, 'person_id');
        if (!p) bad('missing_field', `${path}.person_id`);
        else if (p !== 'anyone' && refs.personExists && !refs.personExists(p)) bad('unknown_ref', `${path}.person_id`);
        if (!['present', 'absent'].includes(str(n, 'to'))) bad('invalid_value', `${path}.to`);
        break;
      }
      case 'health':
        if (!str(n, 'kind')) bad('missing_field', `${path}.kind`);
        else if (isPlatformHealthKind(str(n, 'kind'))) adminOwner(`${path}.kind`);
        if (str(n, 'plugin_id')) adminOwner(`${path}.plugin_id`);
        if (str(n, 'capability_id')) capRef(n.capability_id, `${path}.capability_id`);
        forSeconds(n, path);
        if (num(n, 'for_seconds') > 0 && UNRESOLVED_HEALTH_KINDS.includes(str(n, 'kind'))) bad('invalid_value', `${path}.for_seconds`);
        break;
      case 'availability':
        capRef(n.capability_id, `${path}.capability_id`);
        if (!['available', 'unavailable'].includes(str(n, 'to'))) bad('invalid_value', `${path}.to`);
        forSeconds(n, path);
        break;
      case 'timer_finished':
        timerRef(n.timer_id, `${path}.timer_id`);
        break;
      case 'timer':
        timerRef(n.timer_id, `${path}.timer_id`);
        if (blank(n.to)) bad('missing_field', `${path}.to`);
        else if (!(TIMER_STATES as readonly string[]).includes(str(n, 'to'))) bad('invalid_value', `${path}.to`);
        break;
      case 'time_window': {
        const from = str(n, 'from');
        const to = str(n, 'to');
        if (!from || !to) bad('missing_field', path);
        else if (!TIME_RE.test(from) || !TIME_RE.test(to)) bad('invalid_value', path);
        break;
      }
      case 'weekday':
        if (strings(n, 'weekdays').length === 0) bad('missing_field', `${path}.weekdays`);
        weekdayList(n, path);
        break;
      case 'script':
        script(n, path);
        break;
      case 'calendar_event': {
        if (!['start', 'end'].includes(str(n, 'edge'))) bad('invalid_value', `${path}.edge`);
        const off = n.offset_min;
        if (!missing(off) && (typeof off !== 'number' || !Number.isInteger(off) || Math.abs(off) > CALENDAR_OFFSET_MAX)) bad('invalid_value', `${path}.offset_min`);
        calendarFilter(n, path);
        break;
      }
      case 'calendar_active':
        calendarFilter(n, path);
        break;
      case 'trigger': {
        const ids = strings(n, 'ids');
        if (triggerIds === null) bad('invalid_value', path);
        else if (ids.length === 0) bad('missing_field', `${path}.ids`);
        else if (ids.length > TRIGGER_IDS_MAX) bad('invalid_value', `${path}.ids`);
        else
          ids.forEach((id, i) => {
            if (!triggerIds!.has(id)) bad('unknown_ref', `${path}.ids[${i}]`);
          });
        break;
      }
      case 'automation_active':
        if (n.toggle) bad('invalid_value', `${path}.toggle`);
        automationTargets(n, path, false);
        break;
      case 'task_due':
      case 'task_completed':
        if (str(n, 'list_id')) taskListRef(str(n, 'list_id'), `${path}.list_id`);
        personRef(str(n, 'person_id'), `${path}.person_id`);
        break;
    }
  }

  /** The rules a switching node names: they exist, an action never names the rule itself, and the owner is an administrator. */
  function automationTargets(n: Node, path: string, isAction: boolean) {
    const ids = strings(n, 'automation_ids');
    if (ids.length === 0) return bad('missing_field', `${path}.automation_ids`);
    if (ids.length > AUTOMATION_IDS_MAX) return bad('invalid_value', `${path}.automation_ids`);
    ids.forEach((id, i) => {
      const p = `${path}.automation_ids[${i}]`;
      if (!id || ids.indexOf(id) !== i || (isAction && id === d.id)) bad('invalid_value', p);
      else if (refs.automationExists && !refs.automationExists(id)) bad('unknown_ref', p);
    });
    adminOwner(path);
  }

  function forSeconds(n: Node, path: string) {
    const f = num(n, 'for_seconds');
    if (f < 0 || f > MAX_SECONDS) bad('invalid_value', `${path}.for_seconds`);
  }

  function timerRef(id: unknown, path: string) {
    if (blank(id)) return bad('missing_field', path);
    if (typeof id === 'string' && refs.timerExists && !refs.timerExists(id)) bad('unknown_ref', path);
  }

  function taskListRef(id: string, path: string) {
    if (!id) return bad('missing_field', path);
    if (refs.taskListExists && !refs.taskListExists(id)) bad('unknown_ref', path);
  }

  function calendarFilter(n: Node, path: string) {
    if ([...str(n, 'match')].length > CALENDAR_MATCH_MAX) bad('invalid_value', `${path}.match`);
    const ids = strings(n, 'calendar_ids');
    if (ids.length > CALENDAR_IDS_MAX) return bad('invalid_value', `${path}.calendar_ids`);
    ids.forEach((id, i) => {
      if (refs.calendarExists && !refs.calendarExists(id)) bad('unknown_ref', `${path}.calendar_ids[${i}]`);
    });
  }

  function personRef(id: string, path: string) {
    if (!id || refs.userExists?.(id)) return;
    if (refs.personExists && !refs.personExists(id)) bad('unknown_ref', path);
  }

  function taskCreate(n: Node, path: string) {
    taskListRef(str(n, 'list_id'), `${path}.list_id`);
    const title = str(n, 'title').trim();
    if (!title) bad('missing_field', `${path}.title`);
    else if ([...title].length > TASK_TITLE_MAX) bad('invalid_value', `${path}.title`);
    if ([...str(n, 'notes')].length > TASK_NOTES_MAX) bad('invalid_value', `${path}.notes`);
    const days = n.due_in_days;
    if (!missing(days) && (typeof days !== 'number' || !Number.isInteger(days) || days < 0 || days > TASK_DUE_DAYS_MAX)) bad('invalid_value', `${path}.due_in_days`);
    personRef(str(n, 'person_id'), `${path}.person_id`);
  }

  function script(n: Node, path: string) {
    if (!str(n, 'source').trim()) bad('missing_field', `${path}.source`);
    else if (new TextEncoder().encode(str(n, 'source')).length > 20000) bad('invalid_value', `${path}.source`);
  }

  function trigger(n: unknown, path: string, depth: number) {
    if (!count(path, depth)) return;
    if (!isNode(n) || !(TRIGGER_TYPES as readonly string[]).includes(n.type)) return bad('unknown_type', path);
    leaf(n, path, true);
  }

  function condition(n: unknown, path: string, depth: number) {
    if (!count(path, depth)) return;
    if (!isNode(n) || !(CONDITION_TYPES as readonly string[]).includes(n.type)) return bad('unknown_type', path);
    if (['and', 'or', 'not'].includes(n.type)) {
      const items = list(n, 'items');
      if (items.length === 0) bad('missing_field', `${path}.items`);
      if (n.type === 'not' && items.length !== 1) bad('invalid_value', `${path}.items`);
      items.forEach((it, i) => condition(it, `${path}.items[${i}]`, depth + 1));
    } else leaf(n, path, false);
  }

  function areaRef(id: unknown, path: string) {
    if (blank(id)) return bad('missing_field', path);
    if (typeof id === 'string' && refs.areaExists && !refs.areaExists(id)) bad('unknown_ref', path);
  }

  function command(n: Node, path: string) {
    if (!missing(n.area_id)) {
      // All lights of a room: no capability, a light command.
      if (!blank(n.capability_id)) bad('invalid_value', `${path}.area_id`);
      if (!str(n, 'name')) bad('missing_field', `${path}.name`);
      else if (!(LIGHT_COMMANDS as readonly string[]).includes(str(n, 'name'))) bad('invalid_value', `${path}.name`);
      if (n.args !== undefined && n.args !== null && (typeof n.args !== 'object' || Array.isArray(n.args))) bad('invalid_value', `${path}.args`);
      areaRef(n.area_id, `${path}.area_id`);
      return;
    }
    if (!str(n, 'capability_id')) return bad('missing_field', `${path}.capability_id`);
    if (!str(n, 'name')) bad('missing_field', `${path}.name`);
    if (n.args !== undefined && n.args !== null && (typeof n.args !== 'object' || Array.isArray(n.args))) bad('invalid_value', `${path}.args`);
    for (const p of COMMAND_PARAMS[str(n, 'name')] ?? []) {
      const v = (n.args as Record<string, unknown> | undefined)?.[p.name];
      const argPath = `${path}.args.${p.name}`;
      // The core only requires args to be an object; a missing or out-of-range value fails at run time, so it is a hint.
      if (blank(v)) warn('missing_field', argPath);
      else if (p.kind === 'number' && (typeof v !== 'number' || !Number.isFinite(v) || (p.min !== undefined && v < p.min) || (p.max !== undefined && v > p.max)))
        warn('invalid_value', argPath);
    }
    const info = refs.capability?.(str(n, 'capability_id'));
    if (refs.capability && !info) return bad('unknown_ref', `${path}.capability_id`);
    if (info?.require_pin) bad('pin_protected', `${path}.capability_id`);
    else if (info?.security_relevant && !d.allow_security) bad('security_not_allowed', `${path}.capability_id`);
  }

  function target(n: unknown, path: string) {
    if (!isNode(n)) return bad('missing_field', path);
    count(path, 1);
    if (!missing(n.area_id)) return bad('invalid_value', `${path}.area_id`);
    // A target is a command whose type may be left out.
    command(n, path);
  }

  function actions(l: Node[], path: string, depth: number) {
    l.forEach((a, i) => action(a, `${path}[${i}]`, depth));
  }

  function action(n: unknown, path: string, depth: number) {
    if (!count(path, depth)) return;
    if (!isNode(n) || !(ACTION_TYPES as readonly string[]).includes(n.type)) return bad('unknown_type', path);
    if (n.continue_on_error && !['command', 'set_mode', 'automation', 'timer', 'brightness_step', 'mqtt_publish'].includes(n.type)) bad('invalid_value', `${path}.continue_on_error`);
    if (!missing(n.continue_on_timeout) && n.type !== 'wait') bad('invalid_value', `${path}.continue_on_timeout`);
    switch (n.type) {
      case 'command':
        command(n, path);
        break;
      case 'set_mode':
        modeRef(n.mode_id, `${path}.mode_id`);
        if (missing(n.value)) bad('missing_field', `${path}.value`);
        break;
      case 'notify':
        // {state:<id>} in the text must name an existing capability.
        for (const f of ['title', 'body'] as const) {
          const unknown = refs.capability ? statePlaceholderIds(str(n, f)).some((id) => !refs.capability!(id)) : false;
          if (unknown) bad('unknown_ref', `${path}.${f}`);
        }
        break;
      case 'delay': {
        const s = num(n, 'seconds');
        if (s < 1 || s > MAX_SECONDS) bad('invalid_value', `${path}.seconds`);
        break;
      }
      case 'wait': {
        const to = num(n, 'timeout_seconds');
        if (to < 0 || to > MAX_SECONDS) bad('invalid_value', `${path}.timeout_seconds`);
        if (!isNode(n.until)) return bad('missing_field', `${path}.until`);
        const isCondition = (CONDITION_TYPES as readonly string[]).includes(n.until.type);
        if (to === 0 && isCondition && !readsCapability(n.until)) bad('invalid_value', `${path}.timeout_seconds`);
        if (isCondition) condition(n.until, `${path}.until`, depth + 1);
        else if ((TASK_TRIGGER_TYPES as readonly string[]).includes(n.until.type) || n.until.type === 'calendar_event' || n.until.type === 'timer_finished') bad('invalid_value', `${path}.until`);
        else if (num(n.until, 'for_seconds') !== 0) bad('invalid_value', `${path}.until.for_seconds`);
        else trigger(n.until, `${path}.until`, depth + 1);
        break;
      }
      case 'if':
        if (!n.condition) bad('missing_field', `${path}.condition`);
        else condition(n.condition, `${path}.condition`, depth + 1);
        if (list(n, 'then').length === 0) bad('missing_field', `${path}.then`);
        actions(list(n, 'then'), `${path}.then`, depth + 1);
        actions(list(n, 'else'), `${path}.else`, depth + 1);
        break;
      case 'choose': {
        const opts = list(n, 'options') as unknown as { condition?: Node; actions?: Node[] }[];
        if (opts.length === 0) bad('missing_field', `${path}.options`);
        opts.forEach((op, i) => {
          const p = `${path}.options[${i}]`;
          if (!op.condition) bad('missing_field', `${p}.condition`);
          else condition(op.condition, `${p}.condition`, depth + 1);
          if (!op.actions?.length) bad('missing_field', `${p}.actions`);
          actions(op.actions ?? [], `${p}.actions`, depth + 1);
        });
        actions(list(n, 'default'), `${path}.default`, depth + 1);
        break;
      }
      case 'script':
        script(n, path);
        break;
      case 'task_create':
        taskCreate(n, path);
        break;
      case 'mqtt_publish': {
        adminOwner(path);
        // Like a security relevant command: a message can steer a device behind a plugin.
        if (!d.allow_security) bad('security_not_allowed', path);
        const topic = str(n, 'topic');
        const bytes = new TextEncoder().encode(topic).length;
        if (!topic) bad('missing_field', `${path}.topic`);
        else if (bytes > MQTT_TOPIC_MAX || /[#+\u0000]/.test(topic) || topic.startsWith('$') || RESERVED_TOPICS.some((p) => topic === p || topic.startsWith(`${p}/`))) bad('invalid_value', `${path}.topic`);
        const payload = str(n, 'payload');
        if (new TextEncoder().encode(payload).length > MQTT_PAYLOAD_MAX) bad('invalid_value', `${path}.payload`);
        const qos = n.qos;
        if (!missing(qos) && (typeof qos !== 'number' || !Number.isInteger(qos) || qos < 0 || qos > 2)) bad('invalid_value', `${path}.qos`);
        if (!blank(n.format) && !['text', 'json'].includes(str(n, 'format'))) bad('invalid_value', `${path}.format`);
        if (refs.capability && statePlaceholderIds(payload).some((id) => !refs.capability!(id))) bad('unknown_ref', `${path}.payload`);
        if (str(n, 'format') === 'json') {
          try {
            JSON.parse(payload.replace(PLACEHOLDER_RE, 'x'));
          } catch {
            bad('invalid_value', `${path}.payload`);
          }
        }
        break;
      }
      case 'brightness_step': {
        const step = n.step;
        if (typeof step !== 'number' || !Number.isInteger(step) || step === 0 || Math.abs(step) > BRIGHTNESS_STEP_MAX) bad('invalid_value', `${path}.step`);
        if (!missing(n.area_id)) {
          if (!blank(n.capability_id)) bad('invalid_value', `${path}.area_id`);
          areaRef(n.area_id, `${path}.area_id`);
        } else {
          capRef(n.capability_id, `${path}.capability_id`);
          const info = refs.capability?.(str(n, 'capability_id'));
          if (info?.require_pin) bad('pin_protected', `${path}.capability_id`);
          else if (info?.security_relevant && !d.allow_security) bad('security_not_allowed', `${path}.capability_id`);
        }
        break;
      }
      case 'timer': {
        timerRef(n.timer_id, `${path}.timer_id`);
        const a = str(n, 'action');
        const secs = num(n, 'seconds');
        if (!a) bad('missing_field', `${path}.action`);
        else if (!(TIMER_ACTIONS as readonly string[]).includes(a)) bad('invalid_value', `${path}.action`);
        else if (a === 'start' ? secs < 0 || secs > MAX_SECONDS : secs !== 0) bad('invalid_value', `${path}.seconds`);
        break;
      }
      case 'automation':
        if (n.toggle === true && !missing(n.enabled)) bad('invalid_value', `${path}.toggle`);
        else if (n.toggle !== true && typeof n.enabled !== 'boolean') bad('missing_field', `${path}.enabled`);
        automationTargets(n, path, true);
        break;
    }
  }

  const def = d.definition;
  if (def.version !== 1) bad('invalid_value', 'version');
  if (d.kind === 'event') {
    const triggers = list(def, 'triggers');
    const acts = list(def, 'actions');
    if (triggers.length === 0) bad('missing_field', 'triggers');
    if (acts.length === 0) bad('missing_field', 'actions');
    triggerIds = new Set();
    triggers.forEach((n, i) => {
      trigger(n, `triggers[${i}]`, 1);
      const id = str(n, 'id');
      if (!id) return;
      if (id !== id.trim() || [...id].some((c) => c.charCodeAt(0) < 0x20 || (c.charCodeAt(0) >= 0x7f && c.charCodeAt(0) <= 0x9f)) || [...id].length > TRIGGER_ID_MAX || triggerIds!.has(id)) bad('invalid_value', `triggers[${i}].id`);
      else triggerIds!.add(id);
    });
    list(def, 'conditions').forEach((n, i) => condition(n, `conditions[${i}]`, 1));
    actions(acts, 'actions', 1);
  } else {
    if (!def.condition) bad('missing_field', 'condition');
    if (!def.target) bad('missing_field', 'target');
    const delay = num(def, 'delay_seconds');
    if (delay < 0 || delay > MAX_SECONDS) bad('invalid_value', 'delay_seconds');
    if (def.condition) condition(def.condition, 'condition', 1);
    if (def.target) target(def.target, 'target');
    if (def.else_target) target(def.else_target, 'else_target');
  }
  return out;
}

/** The findings that block saving: the ones the core would also reject. */
export const blockingIssues = (issues: Issue[]): Issue[] => issues.filter((i) => !i.warning);

/** Whether the draft differs from the baseline (the JSON of the draft as loaded or saved). */
export const isDirty = (d: Draft | null, baseline: string): boolean => !!d && JSON.stringify(d) !== baseline;

/** The baseline after switching the rule on or off: only `enabled` changes, pending edits stay pending. */
export function baselineWithEnabled(baseline: string, enabled: boolean): string {
  return JSON.stringify({ ...JSON.parse(baseline), enabled });
}

/** The issues at a node's own field ("actions[0]" + "name") or at the node itself (field ''). */
export function issuesAt(issues: Issue[], path: string, field = ''): Issue[] {
  const p = field ? `${path}.${field}` : path;
  return issues.filter((i) => i.path === p);
}

/** Whether any issue lies inside a node (for marking a collapsed block). */
export const hasIssueIn = (issues: Issue[], path: string): boolean =>
  issues.some((i) => !i.warning && (i.path === path || i.path.startsWith(`${path}.`) || i.path.startsWith(`${path}[`)));

/** The translated message of an issue. */
export function issueMessage(i: Issue): string {
  const field = i.path.split('.').pop()!.replace(/\[\d+\]/g, '');
  const fieldKey = `automations.fields.${field}`;
  const label = t(fieldKey) === fieldKey ? field : t(fieldKey);
  const key = `automations.errors.${i.code}`;
  const msg = t(key, { field: label });
  const base = msg === key ? i.code : msg;
  return i.detail ? `${base} (${i.detail})` : base;
}

/**
 * The issue the core reported for a refused save ("path: message", the code of
 * the error); null if the error is no validation failure.
 */
export function serverIssue(e: unknown): Issue | null {
  if (!(e instanceof ApiError) || !(ISSUE_CODES as string[]).includes(e.code)) return null;
  const m = e.message.match(/^([A-Za-z_\[\]0-9.]+): (.*)$/s);
  const path = m ? m[1] : '';
  // Script errors name the line; everything else is written out by the code.
  const detail = path.endsWith('.source') && e.code === 'invalid_value' ? (m ? m[2] : e.message) : undefined;
  return { code: e.code as IssueCode, path, detail };
}

// --- Summaries --------------------------------------------------------------

export interface SummaryRefs {
  cap(id: string): CapRef | undefined;
  mode(id: string): string | undefined;
  person(id: string): string | undefined;
  /** Name of the user (or, for an older rule, the helper person) a task node names. */
  taskUser?(id: string): string | undefined;
  user(id: string): string | undefined;
  role(id: string): string | undefined;
  /** Names of task lists and tasks, where known. */
  taskList?(id: string): string | undefined;
  /** Name of a calendar, where known. */
  calendar?(id: string): string | undefined;
  task?(id: string): string | undefined;
  /** Name of a rule, where known. */
  automation?(id: string): string | undefined;
  /** Name of a timer helper, where known. */
  timer?(id: string): string | undefined;
  /** Name of a room, where known. */
  area?(id: string): string | undefined;
}

const capText = (r: SummaryRefs, id: unknown): string => {
  const c = typeof id === 'string' ? r.cap(id) : undefined;
  return c ? c.label : typeof id === 'string' && id ? t('automations.sum.unknown_cap') : t('automations.sum.no_cap');
};

/** "08:00", "08:00 und 20:00", "08:00, 12:00 und 20:00". */
const timesText = (times: string[]): string =>
  times.length < 2 ? (times[0] ?? '') : `${times.slice(0, -1).join(', ')} ${t('automations.sum.and')} ${times[times.length - 1]}`;

export const dayList = (days: string[]): string =>
  days.length === 0 || days.length === 7 ? t('automations.sum.every_day') : WEEKDAYS.filter((d) => days.includes(d)).map((d) => t(`automations.days_short.${d}`)).join(', ');

const eventName = (e: string): string => {
  const key = `events.names.${e}`;
  const s = t(key);
  return s === key ? e : s;
};

export function healthKindLabel(kind: string): string {
  const key = `health.kinds.${kind}`;
  const s = t(key);
  return s === key ? kind : s;
}

function stateText(r: SummaryRefs, n: Node, trigger: boolean): string {
  const cap = typeof n.capability_id === 'string' ? r.cap(n.capability_id) : undefined;
  const name = capText(r, n.capability_id);
  const holding = num(n, 'for_seconds') > 0 ? ` ${t(trigger ? 'automations.sum.for' : 'automations.sum.for_cond', { duration: formatDuration(num(n, 'for_seconds')) })}` : '';
  if (str(n, 'op')) {
    const key = str(n, 'key');
    return `${name}${key ? ` ${key}` : ''} ${OP_SYMBOL[str(n, 'op')] ?? str(n, 'op')} ${valueLabel(cap, n.value)}${holding}`;
  }
  if (!blank(n.to)) {
    if (!trigger) return t('automations.sum.state_is', { cap: name, value: valueLabel(cap, n.to) }) + holding;
    if (!blank(n.from)) return t('automations.sum.state_becomes_from', { cap: name, from: valueLabel(cap, n.from), to: valueLabel(cap, n.to) }) + holding;
    return t('automations.sum.state_becomes', { cap: name, value: valueLabel(cap, n.to) }) + holding;
  }
  return trigger ? t('automations.sum.state_changes', { cap: name }) + holding : name;
}

/** " für 30 min" after a trigger that waits (availability, health). */
const holdingText = (n: Node): string => (num(n, 'for_seconds') > 0 ? ` ${t('automations.sum.for', { duration: formatDuration(num(n, 'for_seconds')) })}` : '');

const timerName = (r: SummaryRefs, n: Node): string => (str(n, 'timer_id') ? (r.timer?.(str(n, 'timer_id')) ?? t('automations.sum.unknown_timer')) : '…');

/** A trigger as a phrase ("Wassersensor Küche wird nass"). */
export function describeTrigger(r: SummaryRefs, n: Node): string {
  switch (n.type) {
    case 'state':
      return stateText(r, n, true);
    case 'event':
      return t('automations.sum.event', { cap: capText(r, n.capability_id), events: strings(n, 'events').map(eventName).join(` ${t('automations.sum.or')} `) || '…' });
    case 'time':
      return t('automations.sum.at_time', { time: timesText(triggerTimes(n)) }) + (strings(n, 'weekdays').length ? ` (${dayList(strings(n, 'weekdays'))})` : '');
    case 'sun':
      return sunText(n, true);
    case 'interval':
      return t('automations.sum.every', { minutes: num(n, 'minutes') });
    case 'mode':
      return t(blank(n.to) ? 'automations.sum.mode_changes' : 'automations.sum.mode_changes_to', { mode: r.mode(str(n, 'mode_id')) ?? t('automations.sum.unknown_mode'), value: modeValue(n.to) });
    case 'presence':
      return presenceText(r, n, true);
    case 'health':
      return t('automations.sum.health', { kind: healthKindLabel(str(n, 'kind')) }) + (typeof n.capability_id === 'string' && n.capability_id ? ` (${capText(r, n.capability_id)})` : '') + holdingText(n);
    case 'availability':
      return t(str(n, 'to') === 'available' ? 'automations.sum.available' : 'automations.sum.unavailable', { cap: capText(r, n.capability_id) }) + holdingText(n);
    case 'timer_finished':
      return t('automations.sum.timer_finished', { timer: timerName(r, n) });
    case 'task_due':
    case 'task_completed':
      return taskTriggerText(r, n);
    case 'calendar_event':
      return calendarEventText(r, n);
  }
  return n.type;
}

const calendarName = (r: SummaryRefs, id: string): string => r.calendar?.(id) ?? t('automations.sum.unknown_calendar');

/** "Familie, Arbeit" or "allen Kalendern" (no filter). */
function calendarsText(r: SummaryRefs, n: Node): string {
  const ids = strings(n, 'calendar_ids');
  return ids.length ? ids.map((id) => calendarName(r, id)).join(', ') : t('automations.sum.all_calendars');
}

/** The minutes of a calendar trigger as words ("30 Minuten vorher", "2 Stunden nachher", "" at 0). */
export function offsetText(min: number): string {
  if (!min) return '';
  const abs = Math.abs(min);
  const hours = abs % 60 === 0;
  const unit = hours ? abs / 60 : abs;
  const key = `automations.sum.offset_${hours ? 'hours' : 'minutes'}${unit === 1 ? '_one' : ''}_${min < 0 ? 'before' : 'after'}`;
  return t(key, { n: unit });
}

/** The offset of a calendar trigger after its text (", 30 Minuten vorher"; nothing at 0). */
const withOffset = (s: string, n: Node): string => {
  const off = offsetText(num(n, 'offset_min'));
  return off ? `${s}, ${off}` : s;
};

/** The rule summary phrase: "ein Termin mit „Urlaub“ in Familie beginnt, 30 Minuten vorher". */
function calendarEventText(r: SummaryRefs, n: Node): string {
  const match = str(n, 'match').trim();
  const edge = str(n, 'edge') === 'end' ? 'end' : 'start';
  return withOffset(t(`automations.sum.calendar_${edge}${match ? '_match' : ''}`, { match, calendars: calendarsText(r, n) }), n);
}

/** The editor's preview: "Beginn von Terminen mit ‚Urlaub‘ in Familie, 30 Minuten vorher". */
export function calendarEventPreview(r: SummaryRefs, n: Node): string {
  const match = str(n, 'match').trim();
  const edge = str(n, 'edge') === 'end' ? 'end' : 'start';
  return withOffset(t(`automations.sum.preview_${edge}${match ? '_match' : ''}`, { match, calendars: calendarsText(r, n) }), n);
}

const listName = (r: SummaryRefs, id: string): string => r.taskList?.(id) ?? t('automations.sum.unknown_list');

/** "eine Aufgabe in „Bad“ fällig wird (Anna ist dran)". */
function taskTriggerText(r: SummaryRefs, n: Node): string {
  const kind = n.type === 'task_due' ? 'due' : 'completed';
  const task = str(n, 'task_id');
  const list = str(n, 'list_id');
  let s: string;
  const taskName = task ? r.task?.(task) : undefined;
  if (taskName) s = t(`automations.sum.task_${kind}_task`, { task: taskName });
  else if (task) s = t(`automations.sum.task_${kind}_some`);
  else if (list) s = t(`automations.sum.task_${kind}_list`, { list: listName(r, list) });
  else s = t(`automations.sum.task_${kind}`);
  const person = str(n, 'person_id');
  return person ? `${s} (${t('automations.sum.task_person', { name: (r.taskUser ?? r.person)(person) ?? t('automations.sum.unknown_person') })})` : s;
}

/** When a created task is due ("fällig heute", "fällig in 3 Tagen", "ohne Fälligkeit"). */
export function dueInDaysText(days: unknown): string {
  if (typeof days !== 'number') return t('automations.sum.task_undated');
  if (days === 0) return t('automations.sum.task_due_today');
  return t(days === 1 ? 'automations.sum.task_due_in_one' : 'automations.sum.task_due_in', { days });
}

const modeValue = (v: unknown): string => (v === true ? t('state.on') : v === false ? t('state.off') : String(v ?? ''));

function sunText(n: Node, trigger: boolean): string {
  const ev = t(`automations.sun.${str(n, 'event') || 'sunset'}`);
  const off = num(n, 'offset_minutes');
  if (!trigger) return t(str(n, 'when') === 'before' ? 'automations.sum.before_sun' : 'automations.sum.after_sun', { event: ev, offset: off ? ` ${off > 0 ? '+' : ''}${off} min` : '' });
  if (off === 0) return t('automations.sum.at_sun', { event: ev });
  return t(off < 0 ? 'automations.sum.before_event' : 'automations.sum.after_event', { minutes: Math.abs(off), event: ev });
}

function presenceText(r: SummaryRefs, n: Node, trigger: boolean): string {
  const anyone = str(n, 'person_id') === 'anyone';
  const who = anyone ? '' : (r.person(str(n, 'person_id')) ?? t('automations.sum.unknown_person'));
  const present = str(n, 'to') === 'present';
  if (anyone) return t(`automations.sum.${trigger ? 'anyone_arrives' : 'anyone_home'}_${present ? 'present' : 'absent'}`);
  return t(`automations.sum.${trigger ? 'person_arrives' : 'person_home'}_${present ? 'present' : 'absent'}`, { name: who });
}

/** The rules of an automation node by name ("Anwesenheit Küche, Nachtmodus"). */
const automationNames = (r: SummaryRefs, n: Node): string =>
  strings(n, 'automation_ids')
    .map((id) => r.automation?.(id) ?? t('automations.sum.unknown_automation'))
    .join(', ') || '…';

/** "alle Lichter in Küche" (a room target). */
const roomLights = (r: SummaryRefs, n: Node): string =>
  t('automations.sum.room_lights', { room: str(n, 'area_id') ? (r.area?.(str(n, 'area_id')) ?? t('automations.sum.unknown_room')) : '…' });

/** A condition as a phrase. */
export function describeCondition(r: SummaryRefs, n: Node | null | undefined): string {
  if (!n) return '…';
  switch (n.type) {
    case 'state':
      return stateText(r, n, false);
    case 'mode':
      return t('automations.sum.mode_is', { mode: r.mode(str(n, 'mode_id')) ?? t('automations.sum.unknown_mode'), value: modeValue(blank(n.to) ? true : n.to) });
    case 'presence':
      return presenceText(r, n, false);
    case 'time_window':
      return t('automations.sum.between', { from: str(n, 'from'), to: str(n, 'to') });
    case 'weekday':
      return t('automations.sum.on_days', { days: dayList(strings(n, 'weekdays')) });
    case 'sun':
      return sunText(n, false);
    case 'script':
      return t('automations.sum.script_condition');
    case 'trigger':
      return t('automations.sum.trigger_is', { ids: strings(n, 'ids').join(', ') || '…' });
    case 'timer':
      return t('automations.sum.timer_is', { timer: timerName(r, n), state: t(`automations.timer_states.${str(n, 'to')}`) });
    case 'automation_active':
      return t(n.enabled === false ? 'automations.sum.automation_off' : 'automations.sum.automation_on', { names: automationNames(r, n) });
    case 'calendar_active': {
      const match = str(n, 'match').trim();
      return t(match ? 'automations.sum.calendar_active_match' : 'automations.sum.calendar_active', { match, calendars: calendarsText(r, n) });
    }
    case 'and':
    case 'or': {
      const parts = list(n, 'items').map((i) => describeCondition(r, i));
      return parts.length > 1 ? `(${parts.join(` ${t(`automations.sum.${n.type}`)} `)})` : (parts[0] ?? '…');
    }
    case 'not':
      return t('automations.sum.not', { condition: describeCondition(r, list(n, 'items')[0]) });
  }
  return n.type;
}

export const levelWord = (level: string): string => {
  const key = `automations.sum.level.${level}`;
  const s = t(key);
  return s === key ? t('automations.sum.level.info') : s;
};

/** Who a notify action is for ("Administratoren", "Anna, Rolle Gäste"). */
export function describeRecipients(r: SummaryRefs, rec: Record<string, unknown> | undefined | null): string {
  if (!rec) return t('automations.sum.nobody');
  if (rec.all_users === true) return t('automations.sum.all_users');
  const parts: string[] = [];
  if (rec.admins === true) parts.push(t('automations.sum.admins'));
  for (const u of strings(rec, 'user_ids')) parts.push(r.user(u) ?? t('automations.sum.unknown_user'));
  for (const ro of strings(rec, 'role_ids')) parts.push(t('automations.sum.role', { name: r.role(ro) ?? '?' }));
  const groups = strings(rec, 'group_ids').length;
  if (groups) parts.push(t(groups === 1 ? 'automations.sum.group_one' : 'automations.sum.groups', { n: groups }));
  return parts.join(', ') || t('automations.sum.nobody');
}

/** An action as a phrase ("Kritische Meldung an Administratoren"). */
export function describeAction(r: SummaryRefs, n: Node): string {
  switch (n.type) {
    case 'command': {
      const args = n.args && typeof n.args === 'object' ? Object.values(n.args as Record<string, unknown>) : [];
      const target = typeof n.capability_id === 'string' && typeof n.area_id !== 'string' ? r.cap(n.capability_id) : undefined;
      return `${commandLabel(str(n, 'name'), target)}${args.length ? ` (${args.join(', ')})` : ''}: ${typeof n.area_id === 'string' ? roomLights(r, n) : capText(r, n.capability_id)}`;
    }
    case 'mqtt_publish':
      return t('automations.sum.mqtt_publish', { topic: str(n, 'topic') || '…' });
    case 'brightness_step': {
      const step = num(n, 'step');
      return t('automations.sum.brightness_step', { delta: `${step > 0 ? '+' : '−'}${Math.abs(step)} %`, target: typeof n.area_id === 'string' ? roomLights(r, n) : capText(r, n.capability_id) });
    }
    case 'set_mode':
      return t('automations.sum.set_mode', { mode: r.mode(str(n, 'mode_id')) ?? t('automations.sum.unknown_mode'), value: modeValue(n.value) });
    case 'notify':
      return t('automations.sum.notify', { level: levelWord(str(n, 'level')), recipients: describeRecipients(r, n.recipients as Record<string, unknown> | undefined) });
    case 'delay':
      return t('automations.sum.delay', { duration: formatDuration(num(n, 'seconds')) });
    case 'wait': {
      const u = n.until as Node | undefined;
      const what = !u ? '…' : (CONDITION_TYPES as readonly string[]).includes(u.type) ? describeCondition(r, u) : describeTrigger(r, u);
      return t('automations.sum.wait', { what }) + (num(n, 'timeout_seconds') ? ` (${t('automations.sum.max', { duration: formatDuration(num(n, 'timeout_seconds')) })})` : '');
    }
    case 'if':
      return t('automations.sum.if', { condition: describeCondition(r, n.condition as Node | undefined) });
    case 'choose':
      return t('automations.sum.choose', { count: list(n, 'options').length });
    case 'script':
      return t('automations.sum.script');
    case 'stop':
      return t('automations.sum.stop');
    case 'timer': {
      const a = (TIMER_ACTIONS as readonly string[]).includes(str(n, 'action')) ? str(n, 'action') : 'start';
      return t(`automations.sum.timer_${a}`, { timer: timerName(r, n), duration: num(n, 'seconds') > 0 ? ` (${formatDuration(num(n, 'seconds'))})` : '' });
    }
    case 'automation':
      return t(n.toggle === true ? 'automations.sum.switch_toggle' : n.enabled === true ? 'automations.sum.switch_on' : 'automations.sum.switch_off', { names: automationNames(r, n) });
    case 'task_create':
      return t('automations.sum.task_create', { title: str(n, 'title') || '…', list: listName(r, str(n, 'list_id')), due: dueInDaysText(n.due_in_days) });
  }
  return n.type;
}

const join = (parts: string[], word: string) => parts.join(` ${t(word)} `);

/** The whole rule as one sentence, for the list and the top of the editor. */
export function summarizeRule(r: SummaryRefs, kind: RuleKind, def: Record<string, unknown>): string {
  if (kind === 'state') {
    const target = def.target as Node | null | undefined;
    const els = def.else_target as Node | null | undefined;
    const delay = num(def, 'delay_seconds');
    let s = t('automations.sum.while', { condition: describeCondition(r, def.condition as Node | undefined) });
    s += ` → ${target ? describeAction(r, { ...target, type: 'command' }) : '…'}`;
    if (els) s += `; ${t('automations.sum.otherwise')}: ${describeAction(r, { ...els, type: 'command' })}`;
    if (delay > 0) s += ` (${t('automations.sum.after', { duration: formatDuration(delay) })})`;
    return s;
  }
  const triggers = list(def, 'triggers').map((n) => describeTrigger(r, n));
  const conds = list(def, 'conditions').map((n) => describeCondition(r, n));
  const acts = list(def, 'actions').map((n) => describeAction(r, n));
  let s = t('automations.sum.when', { triggers: triggers.length ? join(triggers, 'automations.sum.or') : '…' });
  if (conds.length) s += `, ${t('automations.sum.only_if', { conditions: join(conds, 'automations.sum.and') })}`;
  return `${s} → ${acts.length ? acts.join('; ') : '…'}`;
}

// --- Traces ---------------------------------------------------------------

export interface TraceStep {
  path: string;
  type: string;
  result: string;
  reason?: string;
  capability_id?: string;
  command?: string;
  value?: unknown;
  pending?: boolean;
  skipped?: string[];
  skipped_hidden?: number;
  error?: string;
  at: string;
}

export interface TriggerInfo {
  type: string;
  index: number;
  /** The id the trigger has in the rule (if any). */
  id?: string;
  capability_id?: string;
  device_id?: string;
  plugin_id?: string;
  from?: unknown;
  to?: unknown;
  event?: string;
  seq?: number;
  kind?: string;
  detail?: Record<string, unknown>;
  at?: string;
  simulated?: boolean;
}

export interface Trace {
  id: string;
  automation_id: string;
  started_at: string;
  finished_at: string | null;
  trigger: TriggerInfo | null;
  steps: TraceStep[] | null;
  result: string;
  error: string;
}

/** A translated label, or the fallback (never the raw key). */
function label(key: string, fallbackKey: string, raw: string): string {
  const s = t(key);
  return s === key ? t(fallbackKey, { value: raw }) : s;
}

/** The label of a run result; unknown results get "Unbekanntes Ergebnis (x)". */
export const resultLabel = (result: string): string => label(`automations.trace.result.${result}`, 'automations.trace.unknown_result', result);

/** The label of a step result (condition and action results alike). */
export const stepResultLabel = (result: string): string => label(`automations.trace.step.${result}`, 'automations.trace.unknown_result', result);

/** The label of a reason code (several reasons come joined by a comma). */
export const reasonLabel = (reason: string): string =>
  reason
    .split(',')
    .filter(Boolean)
    .map((r) => label(`automations.trace.reason.${r}`, 'automations.trace.unknown_reason', r))
    .join(', ');

/**
 * The parts of a trace's error text ("path: reason[,error]" for a step,
 * "path: reason (capability)" for an undetermined condition, or a bare
 * reason): path ('' without), the reason code and the remaining detail.
 */
export function splitTraceError(text: string): { path: string; reason: string; detail: string } {
  let path = '';
  let rest = text.trim();
  const m = /^([A-Za-z_]+(?:\[\d+\])?(?:\.[A-Za-z_]+(?:\[\d+\])?)*): (.*)$/s.exec(rest);
  if (m) {
    path = m[1];
    rest = m[2];
  }
  let reason = rest;
  let detail = '';
  const comma = rest.indexOf(',');
  const paren = /^([a-z_]+) \((.*)\)$/.exec(rest);
  if (paren) {
    reason = paren[1];
    detail = paren[2];
  } else if (comma >= 0) {
    reason = rest.slice(0, comma);
    detail = rest.slice(comma + 1).trim();
  }
  return { path, reason, detail };
}

export const stepTypeLabel = (type: string): string => {
  const key = `automations.trace.type.${type}`;
  const s = t(key);
  return s === key ? type : s;
};

/** How bad a result is, for the colour next to its text. */
export function resultTone(result: string): 'ok' | 'warn' | 'problem' | 'neutral' {
  switch (result) {
    case 'ok':
    case 'true':
    case 'satisfied':
    case 'would_run':
    case 'then':
    case 'else':
      return 'ok';
    case 'error':
    case 'refused':
    case 'unavailable':
    case 'timeout':
      return 'problem';
    case 'undetermined':
    case 'dropped':
    case 'cancelled':
    case 'stopped':
      return 'warn';
    default:
      return 'neutral';
  }
}

/** The trigger of a run as a phrase. */
export function describeTraceTrigger(r: SummaryRefs, tr: TriggerInfo | null): string {
  if (!tr) return '';
  const cap = tr.capability_id ? r.cap(tr.capability_id) : undefined;
  const name = tr.capability_id ? capText(r, tr.capability_id) : '';
  let s: string;
  switch (tr.type) {
    case 'state':
      s = tr.to === undefined ? name : tr.from === undefined ? `${name}: ${valueLabel(cap, tr.to)}` : `${name}: ${valueLabel(cap, tr.from)} → ${valueLabel(cap, tr.to)}`;
      break;
    case 'event':
      s = `${name}: ${tr.event ? eventName(tr.event) : ''}`;
      break;
    case 'health':
      s = t('automations.sum.health', { kind: healthKindLabel(tr.kind ?? '') }) + (name ? ` (${name})` : '');
      break;
    case 'availability':
      s = `${name}: ${String(tr.from ?? '')} → ${String(tr.to ?? '')}`;
      break;
    case 'task_due':
    case 'task_completed': {
      const title = typeof tr.detail?.title === 'string' ? tr.detail.title : '';
      s = stepTypeLabel(tr.type) + (title ? `: ${title}` : '');
      break;
    }
    default:
      s = stepTypeLabel(tr.type) + (name ? `: ${name}` : '');
  }
  if (tr.id) s += ` [${tr.id}]`;
  return tr.simulated ? `${s} (${t('automations.trace.simulated')})` : s;
}

/** The trigger a dry run simulates for trigger n at an index. */
export function simulatedTrigger(n: Node, index: number): TriggerInfo {
  const info: TriggerInfo = { type: n.type, index };
  if (typeof n.id === 'string' && n.id) info.id = n.id;
  if (typeof n.capability_id === 'string' && n.capability_id) info.capability_id = n.capability_id;
  if (typeof n.device_id === 'string' && n.device_id) info.device_id = n.device_id;
  if (typeof n.plugin_id === 'string' && n.plugin_id) info.plugin_id = n.plugin_id;
  if (n.to !== undefined && n.to !== null) info.to = n.to;
  if (n.from !== undefined && n.from !== null) info.from = n.from;
  if (n.type === 'state' && info.to === undefined && n.value !== undefined) info.to = n.value;
  const events = strings(n, 'events');
  if (events.length) info.event = events[0];
  if (n.type === 'health') info.kind = str(n, 'kind');
  return info;
}

// --- API -------------------------------------------------------------------

const base = '/admin/automations';
const enc = encodeURIComponent;

export const listAutomations = async () => (await request<{ automations: Automation[] }>('GET', base)).automations;
export const getAutomation = (id: string) => request<Automation>('GET', `${base}/${enc(id)}`);
export const createAutomation = (body: Record<string, unknown>) => request<Automation>('POST', base, body);
export const patchAutomation = (id: string, body: Record<string, unknown>) => request<Automation>('PATCH', `${base}/${enc(id)}`, body);
export const deleteAutomation = (id: string) => request<void>('DELETE', `${base}/${enc(id)}`);
export const setAutomationEnabled = (id: string, enabled: boolean) => request<Automation>('POST', `${base}/${enc(id)}/${enabled ? 'enable' : 'disable'}`);
export const resumeAutomation = (id: string) => request<Automation>('POST', `${base}/${enc(id)}/resume`);
export const listTraces = async (id: string, limit = 50) => (await request<{ traces: Trace[] }>('GET', `${base}/${enc(id)}/traces?limit=${limit}`)).traces;

/** Dry run of the editor's copy (nothing is saved, sent or stored). */
export function dryRun(d: Draft, trigger: TriggerInfo | null): Promise<Trace> {
  return request<Trace>('POST', `${base}/dry-run`, {
    name: d.name.trim() || 'dry-run',
    kind: d.kind,
    owner_user_id: d.owner_user_id,
    run_mode: d.run_mode,
    queue_limit: d.queue_limit,
    allow_security: d.allow_security,
    override: d.override,
    definition: d.definition,
    ...(trigger ? { trigger } : {})
  });
}

/** Traces newest first (the core sends them so; this keeps the list right if it ever does not). */
export const newestFirst = (traces: Trace[]): Trace[] =>
  [...traces].sort((a, b) => b.started_at.localeCompare(a.started_at) || b.id.localeCompare(a.id));

/**
 * A built-in default rule that was never switched on (it never ran): shown as
 * a template, not as an automation. Once adopted (switched on) or run, it is
 * an automation like any other.
 */
export const isTemplateRule = (a: Pick<Automation, 'default_id' | 'enabled' | 'last_run_at'>): boolean =>
  a.default_id !== '' && !a.enabled && a.last_run_at === null;
