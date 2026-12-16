import { readdirSync, readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { beforeEach, describe, expect, test } from 'vitest';
import {
  baselineWithEnabled,
  blockingIssues,
  isDirty,
  clone,
  describeAction,
  describeCondition,
  describeTraceTrigger,
  describeTrigger,
  dayList,
  draftOf,
  formatDuration,
  hasProblem,
  healthKindChoices,
  isPlatformHealthKind,
  isTemplateRule,
  issueMessage,
  joinDuration,
  missingIds,
  newDraft,
  newNode,
  type Node,
  normalizeStateTargets,
  pickerOptions,
  problemRuleIds,
  reasonLabel,
  resultLabel,
  savePayload,
  serverIssue,
  simulatedTrigger,
  splitDuration,
  splitTraceError,
  stepResultLabel,
  summarizeRule,
  setTriggerTimes,
  triggerTimes,
  nextFreeTime,
  validateDraft,
  valueKind,
  valueLabel,
  type Automation,
  type CapRef,
  type Draft,
  type SummaryRefs
} from './automations';
import { ApiError } from './api';
import de from './i18n/de.json';
import en from './i18n/en.json';
import { setLocale } from './i18n';

beforeEach(() => setLocale('de'));

const cap = (id: string, label: string, type: string, extra: Partial<CapRef> = {}): CapRef => ({
  id,
  label,
  deviceName: label,
  name: label,
  type,
  display_type: type,
  commands: [],
  attributes: {},
  security_relevant: false,
  require_pin: false,
  ...extra
});
const CAPS = [
  cap('c-water', 'Wassersensor Küche', 'binary_sensor', { display_type: 'water' }),
  cap('c-lamp', 'Lampe Flur', 'light', { commands: ['turn_on', 'turn_off', 'set_brightness'] }),
  cap('c-btn', 'Taster Bad', 'event'),
  cap('c-lock', 'Haustür', 'lock', { commands: ['lock', 'unlock'], security_relevant: true }),
  cap('c-temp', 'Temperatur Wohnzimmer', 'sensor', { attributes: { unit: '°C' } })
];
const refs: SummaryRefs = {
  cap: (id) => CAPS.find((c) => c.id === id),
  mode: (id) => (id === 'm-night' ? 'Nacht' : undefined),
  person: (id) => (id === 'p-anna' ? 'Anna' : undefined),
  user: (id) => (id === 'u-anna' ? 'Anna' : undefined),
  role: () => undefined
};
const lookup = {
  capability: (id: string) => CAPS.find((c) => c.id === id),
  modeExists: (id: string) => id === 'm-night',
  personExists: (id: string) => id === 'p-anna'
};

/** What the core's EnsureDefaults stores for the water leak default (internal/automations/defaults.go). */
const waterLeakDefault = (): Automation => ({
  id: 'r1',
  name: 'Wasserleck',
  description: 'Kritische Meldung an Administratoren, sobald ein Wassermelder nass meldet.',
  kind: 'event',
  enabled: false,
  owner_user_id: 'u-admin',
  run_mode: 'queued',
  queue_limit: 10,
  allow_security: false,
  override: { kind: 'minutes', value: 60 },
  definition: {
    version: 1,
    triggers: [{ type: 'state', capability_id: 'c-water', to: 'on' }],
    conditions: [],
    actions: [
      {
        type: 'notify',
        level: 'critical',
        key: 'default:water_leak',
        title: 'Wasserleck',
        body: 'Wassermelder meldet nass.',
        trigger_capability: true,
        recipients: { admins: true, all_users: false, future_field: { keep: [1, 2] } },
        future_node_field: 'x'
      }
    ],
    future_definition_field: { a: 1 }
  },
  origin: 'manual',
  origin_ref: '',
  created_at: '2026-11-21T10:00:00Z',
  updated_at: '2026-11-21T10:00:00Z',
  revision: 3,
  paused_reason: '',
  paused_capability_id: '',
  default_id: 'water_leak',
  last_run_at: null,
  last_result: '',
  locked: false
});

describe('round trip (CARRY 1)', () => {
  test('editing the name of a default rule keeps every other field of the definition', () => {
    const rule = waterLeakDefault();
    const original = clone(rule.definition);
    const draft = draftOf(rule);
    draft.name = 'Wasserleck Keller';
    const body = savePayload(draft, { isAdmin: true });
    expect(body.name).toBe('Wasserleck Keller');
    expect(body.definition).toEqual(original);
    const notify = (body.definition as typeof original).actions[0];
    expect(notify.recipients).toEqual({ admins: true, all_users: false, future_field: { keep: [1, 2] } });
    expect(notify.trigger_capability).toBe(true);
    expect(notify.future_node_field).toBe('x');
    expect(body.revision).toBe(3);
    // Nothing of the loaded rule was touched by editing the copy.
    expect(rule.name).toBe('Wasserleck');
    expect(rule.definition).toEqual(original);
  });

  test('creating sends kind and enabled, patching only the revision', () => {
    const d = newDraft('event', 'u1');
    d.name = ' Neu ';
    const body = savePayload(d, { isAdmin: false });
    expect(body).toMatchObject({ name: 'Neu', kind: 'event', enabled: false, owner_user_id: 'u1' });
    expect(body).not.toHaveProperty('revision');
    expect(body).not.toHaveProperty('allow_security'); // only administrators see the switch
    expect(savePayload(draftOf(waterLeakDefault()), { isAdmin: true })).toMatchObject({ allow_security: false, revision: 3 });
    expect(savePayload(draftOf(waterLeakDefault()), { isAdmin: true })).not.toHaveProperty('kind');
  });

  test('state rule targets without a type get one, nothing else changes', () => {
    const def = { version: 1, condition: { type: 'mode', mode_id: 'm' }, target: { capability_id: 'c-lamp', name: 'turn_on', x: 1 }, else_target: null, delay_seconds: 5 };
    normalizeStateTargets(def);
    expect(def.target).toEqual({ type: 'command', capability_id: 'c-lamp', name: 'turn_on', x: 1 });
    expect(def.else_target).toBeNull();
  });
});

describe('validation mirrors the core', () => {
  const draftWith = (triggers: unknown[], actions: unknown[] = [{ type: 'stop' }], conditions: unknown[] = []): Draft => {
    const d = newDraft('event', 'u1');
    d.name = 'Regel';
    d.definition = { version: 1, triggers, conditions, actions };
    return d;
  };
  const codes = (d: Draft, o = {}) => validateDraft(d, { refs: lookup, ...o }).map((i) => `${i.code}@${i.path}`);

  test('a valid rule has no issues', () => {
    const d = draftWith([{ type: 'state', capability_id: 'c-water', to: 'on' }], [{ type: 'command', capability_id: 'c-lamp', name: 'turn_on' }]);
    expect(validateDraft(d, { refs: lookup })).toEqual([]);
  });

  test('the default rule definition is valid', () => {
    expect(validateDraft(draftOf(waterLeakDefault()), { refs: lookup })).toEqual([]);
  });

  test('missing fields name their path', () => {
    const d = draftWith([{ type: 'state' }], [{ type: 'command' }]);
    d.name = '  ';
    expect(codes(d)).toEqual([
      'missing_field@name',
      'missing_field@triggers[0].capability_id',
      'missing_field@actions[0].capability_id'
    ]);
    const msgs = validateDraft(d).map(issueMessage);
    expect(msgs[0]).toBe('Name fehlt.');
    expect(msgs[1]).toBe('Gerät / Fähigkeit fehlt.');
  });

  test('like the core, only absent or null values are missing ("" and false are values)', () => {
    const d = draftWith(
      [
        { type: 'state', capability_id: 'c-temp', op: 'eq', value: '' },
        { type: 'state', capability_id: 'c-temp', key: 'mode', to: '' }
      ],
      [{ type: 'stop', continue_on_timeout: null }]
    );
    expect(codes(d)).toEqual([]);
    const bad = draftWith([{ type: 'state', capability_id: 'c-temp', op: 'eq', value: null }], [{ type: 'stop', continue_on_timeout: false }]);
    expect(codes(bad)).toEqual(['missing_field@triggers[0].value', 'invalid_value@actions[0].continue_on_timeout']);
  });

  test('empty rule needs a trigger and an action', () => {
    expect(codes(draftWith([], []))).toEqual(['missing_field@triggers', 'missing_field@actions']);
  });

  test('value checks', () => {
    const d = draftWith([
      { type: 'time', at: '25:00', weekdays: ['monday'] },
      { type: 'sun', event: 'noon', offset_minutes: 900 },
      { type: 'interval', minutes: 0 },
      { type: 'presence', person_id: 'ghost', to: 'home' },
      { type: 'state', capability_id: 'c-temp', op: 'approx', value: 1 },
      { type: 'event', capability_id: 'c-btn', events: [] },
      { type: 'telepathy' }
    ]);
    expect(codes(d)).toEqual([
      'invalid_value@triggers[0].at',
      'invalid_value@triggers[0].weekdays[0]',
      'invalid_value@triggers[1].event',
      'invalid_value@triggers[1].offset_minutes',
      'invalid_value@triggers[2].minutes',
      'unknown_ref@triggers[3].person_id',
      'invalid_value@triggers[3].to',
      'invalid_value@triggers[4].op',
      'missing_field@triggers[5].events',
      'unknown_type@triggers[6]'
    ]);
  });

  test('unknown references', () => {
    expect(codes(draftWith([{ type: 'state', capability_id: 'ghost', to: 'on' }, { type: 'mode', mode_id: 'ghost' }]))).toEqual([
      'unknown_ref@triggers[0].capability_id',
      'unknown_ref@triggers[1].mode_id'
    ]);
  });

  test('security relevant and PIN protected commands', () => {
    const lock = [{ type: 'command', capability_id: 'c-lock', name: 'unlock' }];
    const d = draftWith([{ type: 'state', capability_id: 'c-water' }], lock);
    expect(codes(d)).toEqual(['security_not_allowed@actions[0].capability_id']);
    d.allow_security = true;
    expect(codes(d)).toEqual([]);
    const pin = { ...lookup, capability: (id: string) => (id === 'c-lock' ? { security_relevant: true, require_pin: true } : lookup.capability(id)) };
    expect(validateDraft(d, { refs: pin }).map((i) => i.code)).toEqual(['pin_protected']);
  });

  test('wait without a device condition needs a timeout', () => {
    const d = draftWith([{ type: 'state', capability_id: 'c-water' }], [{ type: 'wait', until: { type: 'time_window', from: '10:00', to: '11:00' }, timeout_seconds: 0 }]);
    expect(codes(d)).toEqual(['invalid_value@actions[0].timeout_seconds']);
  });

  test('command parameters are checked against their range', () => {
    const d = draftWith([{ type: 'state', capability_id: 'c-water' }], [
      { type: 'command', capability_id: 'c-lamp', name: 'set_brightness' },
      { type: 'command', capability_id: 'c-lamp', name: 'set_brightness', args: { value: 140 } }
    ]);
    expect(codes(d)).toEqual(['missing_field@actions[0].args.value', 'invalid_value@actions[1].args.value']);
  });

  test('parameter findings are hints: the core accepts such rules, so they never block saving', () => {
    const d = draftWith([{ type: 'state', capability_id: 'c-water' }], [{ type: 'command', capability_id: 'c-lamp', name: 'set_brightness' }]);
    const issues = validateDraft(d, { refs: lookup });
    expect(issues).toHaveLength(1);
    expect(issues[0].warning).toBe(true);
    expect(blockingIssues(issues)).toEqual([]);
    // A rule from the API or an import that the core stores can be renamed.
    d.name = 'Umbenannt';
    expect(blockingIssues(validateDraft(d, { refs: lookup }))).toEqual([]);
  });

  test('unknown owner status (users not loaded) does not block', () => {
    const d = draftWith([{ type: 'health', kind: 'plugin_down' }]);
    expect(validateDraft(d, {}).map((i) => i.code)).toEqual([]);
  });

  test('toggling enabled keeps pending edits pending', () => {
    const rule = waterLeakDefault();
    const d = draftOf(rule);
    let baseline = JSON.stringify(d);
    expect(isDirty(d, baseline)).toBe(false);
    d.name = 'Geändert';
    expect(isDirty(d, baseline)).toBe(true);
    // The page switches the rule on: draft and baseline both take the new flag.
    d.enabled = true;
    baseline = baselineWithEnabled(baseline, true);
    expect(isDirty(d, baseline)).toBe(true);
    d.name = rule.name;
    expect(isDirty(d, baseline)).toBe(false);
  });

  test('rule settings', () => {
    const d = draftWith([{ type: 'state', capability_id: 'c-water' }]);
    d.run_mode = 'sometimes' as never;
    d.queue_limit = 0;
    d.override = { kind: 'minutes', value: 0 };
    d.owner_user_id = '';
    expect(codes(d)).toEqual(['missing_field@owner_user_id', 'invalid_value@run_mode', 'invalid_value@queue_limit', 'invalid_value@override.value']);
    d.override = { kind: 'until_time', value: '24:00' };
    expect(codes(d)).toContain('invalid_value@override.value');
    d.override = { kind: 'never' };
    expect(codes(d)).not.toContain('invalid_value@override.value');
  });

  test('state rules', () => {
    const d = newDraft('state', 'u1');
    d.name = 'Zustand';
    expect(codes(d)).toEqual(['missing_field@condition.capability_id', 'missing_field@target.capability_id']);
    d.definition = { version: 1, condition: { type: 'mode', mode_id: 'm-night' }, target: { type: 'command', capability_id: 'c-lamp', name: 'turn_off' }, delay_seconds: -1 };
    expect(codes(d)).toEqual(['invalid_value@delay_seconds']);
  });

  test('nesting limits', () => {
    let cond: Record<string, unknown> = { type: 'state', capability_id: 'c-water' };
    for (let i = 0; i < 10; i++) cond = { type: 'not', items: [cond] };
    const d = draftWith([{ type: 'state', capability_id: 'c-water' }], [{ type: 'stop' }], [cond]);
    expect(validateDraft(d, { refs: lookup }).map((i) => i.code)).toContain('too_deep');
  });
});

describe('calendar trigger and condition', () => {
  const rule = (triggers: unknown[], conditions: unknown[] = []): Draft => {
    const d = newDraft('event', 'u1');
    d.name = 'Kalender';
    d.definition = { version: 1, triggers, conditions, actions: [{ type: 'stop' }] };
    return d;
  };
  const cal = { ...lookup, calendarExists: (id: string) => id === 'c-familie' };
  const codes = (d: Draft) => validateDraft(d, { refs: cal }).map((i) => `${i.code}@${i.path}`);

  test('valid and invalid fields', () => {
    expect(codes(rule([newNode('trigger', 'calendar_event'), { type: 'calendar_event', edge: 'end', offset_min: -1440, calendar_ids: ['c-familie'], match: 'Urlaub' }], [{ type: 'calendar_active' }]))).toEqual([]);
    expect(codes(rule([{ type: 'calendar_event', edge: 'middle', offset_min: 1441, calendar_ids: ['c-ghost'] }], [{ type: 'calendar_active', match: 'x'.repeat(201) }]))).toEqual([
      'invalid_value@triggers[0].edge',
      'invalid_value@triggers[0].offset_min',
      'unknown_ref@triggers[0].calendar_ids[0]',
      'invalid_value@conditions[0].match'
    ]);
    expect(codes(rule([{ type: 'calendar_event', edge: 'start', offset_min: 1.5 }]))).toEqual(['invalid_value@triggers[0].offset_min']);
  });

  test('a time trigger takes at or several times, never both, no duplicates', () => {
    const t = (n: Record<string, unknown>) => codes(rule([{ type: 'time', ...n }]));
    expect(t({ at: '08:00' })).toEqual([]);
    expect(t({ times: ['08:00', '20:00'], weekdays: ['mon'] })).toEqual([]);
    expect(t({})).toEqual(['missing_field@triggers[0].at']);
    expect(t({ at: '08:00', times: ['20:00'] })).toEqual(['invalid_value@triggers[0].times']);
    expect(t({ times: ['08:00', '8:00', '08:00'] })).toEqual(['invalid_value@triggers[0].times[1]', 'invalid_value@triggers[0].times[2]']);
  });

  test('time helpers: one time stays at, several are sorted into times', () => {
    const n: Node = { type: 'time', at: '07:00', weekdays: ['mon'] };
    setTriggerTimes(n, ['20:00', '08:00']);
    expect(n).toEqual({ type: 'time', times: ['08:00', '20:00'], weekdays: ['mon'] });
    expect(triggerTimes(n)).toEqual(['08:00', '20:00']);
    setTriggerTimes(n, ['08:00', '08:00']);
    expect(n).toEqual({ type: 'time', at: '08:00', weekdays: ['mon'] });
    expect(nextFreeTime(['08:00', '20:00'])).toBe('21:00');
    expect(nextFreeTime(['23:30'])).toBe('00:30');
    expect(triggerTimes({ type: 'time' })).toEqual(['']);
  });

  test('the summary lists the times', () => {
    const r: SummaryRefs = { ...refs };
    expect(describeTrigger(r, { type: 'time', at: '08:00' })).toBe('es 08:00 Uhr ist');
    expect(describeTrigger(r, { type: 'time', times: ['08:00', '20:00'] })).toBe('es 08:00 und 20:00 Uhr ist');
    expect(describeTrigger(r, { type: 'time', times: ['06:00', '12:00', '20:00'], weekdays: ['mon', 'fri'] })).toBe('es 06:00, 12:00 und 20:00 Uhr ist (Mo, Fr)');
  });

  test('a wait cannot await it', () => {
    const d = rule([{ type: 'interval', minutes: 5 }]);
    d.definition = { ...d.definition, actions: [{ type: 'wait', until: { type: 'calendar_event', edge: 'start' }, timeout_seconds: 60 }] };
    expect(codes(d)).toEqual(['invalid_value@actions[0].until']);
  });

  test('summaries read as sentences with the offset', () => {
    const r: SummaryRefs = { ...refs, calendar: (id) => (id === 'c-familie' ? 'Familie' : undefined) };
    expect(describeTrigger(r, { type: 'calendar_event', edge: 'start', offset_min: -30, calendar_ids: ['c-familie'], match: 'Urlaub' })).toBe('ein Termin mit „Urlaub“ in Familie beginnt, 30 Minuten vorher');
    expect(describeTrigger(r, { type: 'calendar_event', edge: 'end', offset_min: 120 })).toBe('ein Termin in allen Kalendern endet, 2 Stunden nachher');
    expect(describeCondition(r, { type: 'calendar_active', calendar_ids: ['c-ghost'] })).toBe('ein Termin in (unbekannter Kalender) läuft');
  });
});

describe('task triggers and the task action', () => {
  const rule = (triggers: unknown[], actions: unknown[] = [{ type: 'stop' }]): Draft => {
    const d = newDraft('event', 'u1');
    d.name = 'Aufgaben';
    d.definition = { version: 1, triggers, conditions: [], actions };
    return d;
  };
  const taskLookup = { ...lookup, taskListExists: (id: string) => id === 'l-bad' };
  const codes = (d: Draft) => validateDraft(d, { refs: taskLookup }).map((i) => `${i.code}@${i.path}`);

  test('valid task triggers and actions', () => {
    expect(
      codes(
        rule(
          [{ type: 'task_due' }, { type: 'task_due', list_id: 'l-bad', task_id: 't1' }, { type: 'task_completed', person_id: 'p-anna' }],
          [newNode('action', 'task_create'), { type: 'task_create', list_id: 'l-bad', title: 'Müll', notes: 'blau', due_in_days: 365, person_id: 'p-anna' }].map((n, i) =>
            i === 0 ? { ...n, list_id: 'l-bad', title: 'Bad putzen' } : n
          )
        )
      )
    ).toEqual([]);
    // Undated: no due_in_days at all.
    expect(codes(rule([{ type: 'task_due' }], [{ type: 'task_create', list_id: 'l-bad', title: 'x' }]))).toEqual([]);
  });

  test('missing and invalid fields, unknown references', () => {
    expect(codes(rule([{ type: 'task_due', list_id: 'l-ghost' }, { type: 'task_completed', person_id: 'p-ghost' }], [newNode('action', 'task_create')]))).toEqual([
      'unknown_ref@triggers[0].list_id',
      'unknown_ref@triggers[1].person_id',
      'missing_field@actions[0].list_id',
      'missing_field@actions[0].title'
    ]);
    const long = 'x'.repeat(201);
    expect(
      codes(rule([{ type: 'task_due' }], [{ type: 'task_create', list_id: 'l-bad', title: long, notes: 'n'.repeat(4001), due_in_days: 366, person_id: 'p-ghost' }]))
    ).toEqual(['invalid_value@actions[0].title', 'invalid_value@actions[0].notes', 'invalid_value@actions[0].due_in_days', 'unknown_ref@actions[0].person_id']);
    expect(codes(rule([{ type: 'task_due' }], [{ type: 'task_create', list_id: 'l-bad', title: 'x', due_in_days: 1.5 }]))).toEqual(['invalid_value@actions[0].due_in_days']);
    expect(codes(rule([{ type: 'task_due' }], [{ type: 'task_create', list_id: 'l-bad', title: 'x', due_in_days: -1 }]))).toEqual(['invalid_value@actions[0].due_in_days']);
  });

  test('a wait cannot await a task trigger', () => {
    expect(codes(rule([{ type: 'task_due' }], [{ type: 'wait', until: { type: 'task_completed' }, timeout_seconds: 60 }]))).toEqual(['invalid_value@actions[0].until']);
  });

  test('task lists that could not be loaded do not make references look unknown', () => {
    expect(validateDraft(rule([{ type: 'task_due', list_id: 'l-ghost' }]), { refs: lookup })).toEqual([]);
  });

  test('the owner lacking the level on the list comes back from the core as an issue', () => {
    const e = new ApiError('owner_no_right', 400, "actions[0].list_id: the rule's owner needs edit on task list \"l1\"");
    expect(serverIssue(e)).toEqual({ code: 'owner_no_right', path: 'actions[0].list_id', detail: undefined });
  });

  test('summaries', () => {
    const r: SummaryRefs = { ...refs, taskList: (id) => (id === 'l-bad' ? 'Bad' : undefined), task: (id) => (id === 't1' ? 'Waschbecken' : undefined) };
    const def = {
      version: 1,
      triggers: [{ type: 'task_due' }, { type: 'task_due', list_id: 'l-bad' }, { type: 'task_completed', list_id: 'l-bad', task_id: 't1', person_id: 'p-anna' }],
      conditions: [],
      actions: [
        { type: 'task_create', list_id: 'l-bad', title: 'Spiegel', due_in_days: 0 },
        { type: 'task_create', list_id: 'l-x', title: 'Fenster', due_in_days: 3 },
        { type: 'task_create', list_id: 'l-bad', title: 'Notiz' }
      ]
    };
    expect(summarizeRule(r, 'event', def)).toBe(
      'Wenn eine Aufgabe fällig wird oder eine Aufgabe in „Bad“ fällig wird oder „Waschbecken“ erledigt wird (Anna ist dran) → ' +
        'Aufgabe „Spiegel“ in „Bad“ anlegen (fällig heute); Aufgabe „Fenster“ in „(unbekannte Liste)“ anlegen (fällig in 3 Tagen); Aufgabe „Notiz“ in „Bad“ anlegen (ohne Fälligkeit)'
    );
    // Without names (tasks not loaded): no crash, a neutral word.
    expect(describeTrigger(refs, { type: 'task_completed', task_id: 't1' })).toBe('eine bestimmte Aufgabe erledigt wird');
    setLocale('en');
    expect(describeTrigger(r, { type: 'task_due', list_id: 'l-bad' })).toBe('a task in "Bad" becomes due');
    expect(describeAction(r, { type: 'task_create', list_id: 'l-bad', title: 'Mop', due_in_days: 1 })).toBe('create task "Mop" in "Bad" (due tomorrow)');
  });

  test('the trace names the task of the occurrence', () => {
    expect(describeTraceTrigger(refs, { type: 'task_completed', index: 0, detail: { title: 'Waschbecken', task_id: 't1' } })).toBe('Aufgabe erledigt: Waschbecken');
    expect(describeTraceTrigger(refs, { type: 'task_due', index: 0, simulated: true })).toBe('Aufgabe fällig (Probelauf)');
  });
});

describe('platform health triggers (CARRY 3)', () => {
  const rule = (trigger: Record<string, unknown>): Draft => {
    const d = newDraft('event', 'u-anna');
    d.name = 'Gesundheit';
    d.definition = { version: 1, triggers: [trigger], conditions: [], actions: [{ type: 'stop' }] };
    return d;
  };

  test('platform kinds and plugin filters need an administrator as owner', () => {
    for (const kind of ['plugin_down', 'mass_outage', 'disk_low', 'automation_failing']) {
      expect(isPlatformHealthKind(kind)).toBe(true);
      expect(validateDraft(rule({ type: 'health', kind }), { ownerIsAdmin: false }).map((i) => i.code)).toEqual(['owner_not_admin']);
      expect(validateDraft(rule({ type: 'health', kind }), { ownerIsAdmin: true })).toEqual([]);
    }
    expect(validateDraft(rule({ type: 'health', kind: 'battery_low', plugin_id: 'hue' }), { ownerIsAdmin: false }).map((i) => `${i.code}@${i.path}`)).toEqual([
      'owner_not_admin@triggers[0].plugin_id'
    ]);
  });

  test('device kinds are open to everyone', () => {
    for (const kind of ['unavailable', 'unresponsive', 'stale', 'battery_low', 'signal_weak', 'command_unconfirmed']) {
      expect(isPlatformHealthKind(kind)).toBe(false);
      expect(validateDraft(rule({ type: 'health', kind }), { ownerIsAdmin: false })).toEqual([]);
    }
  });

  test('the choices offered depend on the owner', () => {
    expect(healthKindChoices(false).some(isPlatformHealthKind)).toBe(false);
    expect(healthKindChoices(true)).toContain('plugin_down');
    expect(healthKindChoices(true)).toContain('battery_low');
  });

  test('a rejected save by the core comes back as an issue', () => {
    const i = serverIssue(new ApiError('owner_not_admin', 400, 'triggers[0].kind: health kind "plugin_down" reports platform problems'));
    expect(i).toEqual({ code: 'owner_not_admin', path: 'triggers[0].kind', detail: undefined });
    expect(serverIssue(new ApiError('conflict', 409))).toBeNull();
  });
});

describe('server issues', () => {
  test('script errors keep the core text with its line', () => {
    const i = serverIssue(new ApiError('invalid_value', 400, 'actions[1].source: SyntaxError: Unexpected token (line 3:7)'))!;
    expect(i.path).toBe('actions[1].source');
    expect(issueMessage(i)).toContain('line 3:7');
  });
  test('other invalid values are written out by code', () => {
    const i = serverIssue(new ApiError('invalid_value', 400, 'triggers[0].at: at must be a time as HH:MM'))!;
    expect(i.detail).toBeUndefined();
    expect(issueMessage(i)).toBe('Uhrzeit ist ungültig.');
  });
});

describe('capability picker options', () => {
  test('sorted by name, not by input order', () => {
    expect(pickerOptions(CAPS).map((c) => c.label)).toEqual(['Haustür', 'Lampe Flur', 'Taster Bad', 'Temperatur Wohnzimmer', 'Wassersensor Küche']);
  });
  test('filtered by type and search text', () => {
    expect(pickerOptions(CAPS, { types: ['event'] }).map((c) => c.id)).toEqual(['c-btn']);
    expect(pickerOptions(CAPS, { query: ' LAMPE' }).map((c) => c.id)).toEqual(['c-lamp']);
    expect(pickerOptions(CAPS, { accept: (c) => c.commands.length > 0 }).map((c) => c.id)).toEqual(['c-lock', 'c-lamp']);
  });
  test('the current value stays in the list even if filtered out', () => {
    expect(pickerOptions(CAPS, { types: ['event'], keep: 'c-lamp' }).map((c) => c.id)).toEqual(['c-lamp', 'c-btn']);
  });
  test('value kinds by capability type', () => {
    expect(valueKind(CAPS[0])).toEqual({ kind: 'onoff' });
    expect(valueKind(CAPS[3])).toEqual({ kind: 'locked' });
    expect(valueKind(CAPS[4])).toEqual({ kind: 'number', unit: '°C' });
    expect(valueKind(cap('s', 'S', 'select', { attributes: { options: ['a', 'b'] } }))).toEqual({ kind: 'options', options: ['a', 'b'] });
    // A text sensor with value_labels (the zone of a phone): choose among its values, shown by their labels.
    const zone = cap('z', 'Zone', 'sensor', { attributes: { value_labels: { home: 'Zuhause', away: 'Unterwegs' } } });
    expect(valueKind(zone)).toEqual({ kind: 'options', options: ['home', 'away'] });
    expect(valueLabel(zone, 'home')).toBe('Zuhause');
    expect(valueKind(cap('t', 'T', 'sensor', { attributes: { unit: '%' } }))).toEqual({ kind: 'number', unit: '%' });
  });
});

describe('summaries', () => {
  test('the water leak default reads as a sentence', () => {
    const r = waterLeakDefault();
    expect(summarizeRule(refs, r.kind, r.definition)).toBe('Wenn Wassersensor Küche nass wird → kritische Meldung an Administratoren');
  });

  test('conditions, several triggers and english', () => {
    const def = {
      version: 1,
      triggers: [
        { type: 'event', capability_id: 'c-btn', events: ['press'] },
        { type: 'time', at: '07:30', weekdays: ['mon', 'tue'] }
      ],
      conditions: [{ type: 'presence', person_id: 'anyone', to: 'absent' }],
      actions: [{ type: 'command', capability_id: 'c-lamp', name: 'set_brightness', args: { value: 40 } }, { type: 'delay', seconds: 90 }]
    };
    expect(summarizeRule(refs, 'event', def)).toBe(
      'Wenn Taster Bad „Gedrückt“ meldet oder es 07:30 Uhr ist (Mo, Di), und nur wenn niemand zu Hause ist → Helligkeit setzen (40): Lampe Flur; 1 min 30 s warten'
    );
    setLocale('en');
    expect(summarizeRule(refs, 'event', def)).toBe(
      'When Taster Bad reports "Pressed" or it is 07:30 (Mon, Tue), and only if nobody is home → Set brightness (40): Lampe Flur; wait 1 min 30 s'
    );
  });

  test('state rules', () => {
    const def = { version: 1, condition: { type: 'mode', mode_id: 'm-night', to: true }, target: { capability_id: 'c-lamp', name: 'turn_off' }, else_target: null, delay_seconds: 300 };
    expect(summarizeRule(refs, 'state', def)).toBe('Solange Modus „Nacht“ an ist → Ausschalten: Lampe Flur (nach 5 min)');
  });

  test('notify recipients: users, all users, unknown parts', () => {
    expect(describeAction(refs, { type: 'notify', level: 'warning', recipients: { user_ids: ['u-anna'], all_users: false, admins: true } })).toBe('Warnung an Administratoren, Anna');
    expect(describeAction(refs, { type: 'notify', level: 'info', recipients: { all_users: true } })).toBe('Meldung an alle Benutzer');
    expect(describeAction(refs, { type: 'notify', level: 'info', recipients: { group_ids: ['g1', 'g2'] } })).toBe('Meldung an 2 Empfängergruppen');
    expect(describeAction(refs, { type: 'notify', level: 'info' })).toBe('Meldung an niemanden');
  });

  test('missing references are named, not crashed on', () => {
    expect(summarizeRule(refs, 'event', { version: 1, triggers: [{ type: 'state', capability_id: 'gone', to: 'on' }], actions: [] })).toContain('(unbekanntes Gerät)');
  });

  test('values read like the device (door, temperature compare)', () => {
    const d = [cap('d', 'Terrassentür', 'binary_sensor', { display_type: 'door' }), ...CAPS];
    const r2 = { ...refs, cap: (id: string) => d.find((c) => c.id === id) };
    expect(summarizeRule(r2, 'event', { version: 1, triggers: [{ type: 'state', capability_id: 'd', to: 'on' }, { type: 'state', capability_id: 'c-temp', op: 'gt', value: 25 }], actions: [] })).toBe(
      'Wenn Terrassentür offen wird oder Temperatur Wohnzimmer > 25 → …'
    );
  });

  test('durations and days', () => {
    expect(formatDuration(3600)).toBe('1 h');
    expect(formatDuration(93784)).toBe('1 d 2 h 3 min 4 s');
    expect(splitDuration(7200)).toEqual({ amount: 2, unit: 'hours' });
    expect(splitDuration(90)).toEqual({ amount: 90, unit: 'seconds' });
    expect(joinDuration(2, 'hours')).toBe(7200);
    expect(dayList([])).toBe('jeder Tag');
  });
});

describe('trace labels (CARRY 2)', () => {
  test('unknown results get a fallback label, never the raw key', () => {
    expect(resultLabel('brand_new')).toBe('Unbekanntes Ergebnis (brand_new)');
    expect(stepResultLabel('brand_new')).toBe('Unbekanntes Ergebnis (brand_new)');
    expect(reasonLabel('mystery')).toBe('Unbekannter Grund (mystery)');
    expect(resultLabel('brand_new')).not.toContain('automations.');
    setLocale('en');
    expect(resultLabel('brand_new')).toBe('Unknown result (brand_new)');
  });

  test('several reasons are labelled one by one', () => {
    expect(reasonLabel('unavailable,on_undetermined')).toBe('Gerät nicht verfügbar, als unbestimmt gewertet laut Einstellung');
  });

  // The labels follow the core's constants: a new result without a label fails here.
  const goDir = resolve(process.cwd(), '../internal/automations');
  const goSource = readdirSync(goDir)
    .filter((f) => f.endsWith('.go') && !f.endsWith('_test.go'))
    .map((f) => readFileSync(resolve(goDir, f), 'utf8'))
    .join('\n');
  const constants = (prefix: string): string[] => [...goSource.matchAll(new RegExp(`^\\s*(?:const\\s+)?${prefix}\\w*\\s*=\\s*"([a-z_]+)"`, 'gm'))].map((m) => m[1]);

  test.each([
    ['en', 'en'],
    ['de', 'de']
  ])('every result, step result and reason of the core has a %s label', (loc) => {
    setLocale(loc);
    const results = constants('Result');
    const steps = [...constants('Step'), ...constants('Cond')];
    const reasons = constants('Reason');
    expect(results).toContain('skipped');
    expect(results.length).toBeGreaterThanOrEqual(9);
    expect(reasons).toContain('manual_override');
    for (const r of results) expect(resultLabel(r), `result ${r}`).not.toMatch(/^(Unbekanntes|Unknown) /);
    for (const s of steps) expect(stepResultLabel(s), `step ${s}`).not.toMatch(/^(Unbekanntes|Unknown) /);
    for (const r of reasons) expect(reasonLabel(r), `reason ${r}`).not.toMatch(/^(Unbekannter|Unknown) /);
  });

  test('every validation code of the core has a message in both languages', () => {
    const codes = [...readFileSync(resolve(goDir, 'model.go'), 'utf8').matchAll(/^\s*(?:const\s+)?Code\w+\s*=\s*"([a-z_]+)"/gm)].map((m) => m[1]);
    expect(codes).toContain('owner_not_admin');
    for (const c of codes) {
      expect((de.automations.errors as Record<string, string>)[c], c).toBeTruthy();
      expect((en.automations.errors as Record<string, string>)[c], c).toBeTruthy();
    }
  });
});

test('simulated trigger of a trigger node', () => {
  expect(simulatedTrigger({ type: 'state', capability_id: 'c-water', to: 'on' }, 2)).toEqual({ type: 'state', index: 2, capability_id: 'c-water', to: 'on' });
  expect(simulatedTrigger({ type: 'event', capability_id: 'c-btn', events: ['press', 'long_press'] }, 0)).toEqual({ type: 'event', index: 0, capability_id: 'c-btn', event: 'press' });
  expect(simulatedTrigger({ type: 'health', kind: 'battery_low' }, 1).kind).toBe('battery_low');
});

test('new nodes pass the core validation as a starting point where a field is not needed', () => {
  expect(newNode('trigger', 'time')).toEqual({ type: 'time', at: '07:00' });
  expect(newNode('condition', 'sun')).toMatchObject({ event: 'sunset', when: 'after' });
  expect(newNode('action', 'notify')).toMatchObject({ level: 'info', recipients: { admins: true } });
});


test('every static translation key used by the automations UI exists in both languages', () => {
  const dirs = [resolve(process.cwd(), 'src/lib/components/automations'), resolve(process.cwd(), 'src/routes/admin/automations'), resolve(process.cwd(), 'src/routes/admin/notifications')];
  const files: string[] = [resolve(process.cwd(), 'src/lib/automations.ts')];
  const walk = (d: string) => {
    for (const e of readdirSync(d, { withFileTypes: true })) {
      if (e.isDirectory()) walk(resolve(d, e.name));
      else if (/\.(svelte|ts)$/.test(e.name) && !e.name.includes('.test.')) files.push(resolve(d, e.name));
    }
  };
  dirs.forEach(walk);
  const has = (cat: unknown, key: string) => typeof key.split('.').reduce<unknown>((o, k) => (o && typeof o === 'object' ? (o as Record<string, unknown>)[k] : undefined), cat) === 'string';
  const missing: string[] = [];
  for (const f of files) {
    for (const m of readFileSync(f, 'utf8').matchAll(/\bt\(\s*'([a-z_]+(?:\.[a-z_]+)+)'/g)) {
      for (const [name, cat] of [['de', de], ['en', en]] as const) if (!has(cat, m[1])) missing.push(`${name}: ${m[1]} (${f.split('/').pop()})`);
    }
  }
  expect(missing).toEqual([]);
});

describe('list status and the problems filter (U1)', () => {
  const problems = [
    { kind: 'automation_failing', detail: { automation_ids: ['a1', 'a2'], runs: { a1: 3 } } },
    { kind: 'automation_refused', detail: { automation_ids: ['a3'] } },
    { kind: 'plugin_down', detail: { automation_ids: ['x'] } },
    { kind: 'automation_events_dropped', detail: { dropped: 4 } },
    { kind: 'automation_owner_missing', detail: null }
  ];
  test('problem rule IDs come from the automation health kinds only', () => {
    expect([...problemRuleIds(problems)].sort()).toEqual(['a1', 'a2', 'a3']);
  });
  test('a rule is a problem when its last run failed or was refused, it is paused, or health names it', () => {
    const ids = problemRuleIds(problems);
    const rule = (id: string, last_result: string, paused_reason = '') => ({ id, last_result, paused_reason });
    expect(hasProblem(rule('r', 'error'), ids)).toBe(true);
    expect(hasProblem(rule('r', 'refused'), ids)).toBe(true);
    expect(hasProblem(rule('r', 'ok', 'flapping'), ids)).toBe(true);
    expect(hasProblem(rule('a3', 'ok'), ids)).toBe(true);
    expect(hasProblem(rule('r', 'ok'), ids)).toBe(false);
    expect(hasProblem(rule('r', ''), ids)).toBe(false);
    expect(hasProblem(rule('r', 'condition_false'), ids)).toBe(false);
  });
});

test('a trace error is split into path, reason code and detail', () => {
  expect(splitTraceError('actions[0]: no_right')).toEqual({ path: 'actions[0]', reason: 'no_right', detail: '' });
  expect(splitTraceError('actions[0].then[1]: error,dial tcp: refused')).toEqual({ path: 'actions[0].then[1]', reason: 'error', detail: 'dial tcp: refused' });
  expect(splitTraceError('conditions[0]: unavailable (cap1)')).toEqual({ path: 'conditions[0]', reason: 'unavailable', detail: 'cap1' });
  expect(splitTraceError('owner_missing')).toEqual({ path: '', reason: 'owner_missing', detail: '' });
  setLocale('de');
  const { reason } = splitTraceError('actions[0]: no_right');
  expect(reasonLabel(reason)).not.toContain('Unbekannt');
});

test('selected IDs outside the loaded options are kept (shown as unknown)', () => {
  expect(missingIds(['u1', 'gone', 'u2'], [{ id: 'u1' }, { id: 'u2' }])).toEqual(['gone']);
  expect(missingIds([], [{ id: 'u1' }])).toEqual([]);
});

describe('isTemplateRule', () => {
  test('a default that is off and never ran is a template', () => {
    expect(isTemplateRule(waterLeakDefault())).toBe(true);
  });
  test('adopted (on), run or user-created rules are automations', () => {
    expect(isTemplateRule({ ...waterLeakDefault(), enabled: true })).toBe(false);
    expect(isTemplateRule({ ...waterLeakDefault(), last_run_at: '2026-11-22T10:00:00Z' })).toBe(false);
    expect(isTemplateRule({ ...waterLeakDefault(), default_id: '' })).toBe(false);
  });
});
