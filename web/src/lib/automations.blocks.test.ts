import { beforeEach, describe, expect, test } from 'vitest';
import {
  describeAction,
  describeCondition,
  describeTrigger,
  newDraft,
  newNode,
  PLACEHOLDERS,
  simulatedTrigger,
  statePlaceholderIds,
  validateDraft,
  type CapRef,
  type Draft,
  type SummaryRefs
} from './automations';
import { setLocale, t } from './i18n';

/*
 * The automation building blocks added for the Home Assistant migration:
 * trigger ids, switching rules, message placeholders, number and timer
 * helpers, relative brightness, MQTT publish.
 */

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
const CAPS = [cap('c-btn', 'Taster Bad', 'event'), cap('c-lamp', 'Lampe Flur', 'light', { commands: ['turn_on', 'turn_off', 'set_brightness', 'brightness_step'] })];
const refs: SummaryRefs = {
  cap: (id) => CAPS.find((c) => c.id === id),
  mode: () => undefined,
  person: () => undefined,
  user: () => undefined,
  role: () => undefined
};
const lookup = { capability: (id: string) => CAPS.find((c) => c.id === id), modeExists: () => true, personExists: () => true };

const rule = (triggers: unknown[], conditions: unknown[] = [], actions: unknown[] = [{ type: 'stop' }]): Draft => {
  const d = newDraft('event', 'u1');
  d.name = 'Baustein';
  d.definition = { version: 1, triggers, conditions, actions };
  return d;
};
const codes = (d: Draft, extra: Record<string, unknown> = {}) => validateDraft(d, { refs: { ...lookup, ...extra } }).map((i) => `${i.code}@${i.path}`);

describe('trigger ids and the trigger condition', () => {
  const press = (id?: string) => ({ type: 'event', capability_id: 'c-btn', events: ['press'], ...(id === undefined ? {} : { id }) });

  test('valid ids and conditions on them', () => {
    expect(codes(rule([press('oben'), press('unten'), press()], [{ type: 'trigger', ids: ['oben', 'unten'] }]))).toEqual([]);
    expect(newNode('condition', 'trigger')).toEqual({ type: 'trigger', ids: [] });
  });

  test('duplicate, blank, control and too long ids', () => {
    expect(codes(rule([press('a'), press('a')]))).toEqual(['invalid_value@triggers[1].id']);
    expect(codes(rule([press(' a')]))).toEqual(['invalid_value@triggers[0].id']);
    expect(codes(rule([press('a\nb')]))).toEqual(['invalid_value@triggers[0].id']);
    expect(codes(rule([press('x'.repeat(65))]))).toEqual(['invalid_value@triggers[0].id']);
    expect(codes(rule([press('x'.repeat(64))]))).toEqual([]);
  });

  test('a condition may only name existing ids, and needs at least one', () => {
    expect(codes(rule([press('a')], [{ type: 'trigger', ids: ['a', 'b'] }]))).toEqual(['unknown_ref@conditions[0].ids[1]']);
    expect(codes(rule([press('a')], [{ type: 'trigger', ids: [] }]))).toEqual(['missing_field@conditions[0].ids']);
    expect(codes(rule([press('a')], [], [{ type: 'if', condition: { type: 'not', items: [{ type: 'trigger', ids: ['zz'] }] }, then: [{ type: 'stop' }] }]))).toEqual([
      'unknown_ref@actions[0].condition.items[0].ids[0]'
    ]);
  });

  test('a state rule has no triggers to ask for', () => {
    const d = newDraft('state', 'u1');
    d.name = 'Zustand';
    d.definition = { version: 1, condition: { type: 'trigger', ids: ['a'] }, target: { type: 'command', capability_id: 'c-lamp', name: 'turn_off' }, else_target: null, delay_seconds: 0 };
    expect(codes(d)).toEqual(['invalid_value@condition']);
  });

  test('summary and a simulated trigger carry the id', () => {
    expect(describeCondition(refs, { type: 'trigger', ids: ['oben', 'unten'] })).toBe('ausgelöst durch oben, unten');
    expect(simulatedTrigger({ type: 'event', capability_id: 'c-btn', events: ['press'], id: 'oben' }, 1)).toMatchObject({ index: 1, id: 'oben' });
  });
});

describe('switching automations', () => {
  const known = { automationExists: (id: string) => id === 'r1' || id === 'r2' };
  const sw = (extra: Record<string, unknown>) => ({ type: 'automation', automation_ids: ['r1'], ...extra });
  const stop = [{ type: 'stop' }];

  test('valid actions and conditions', () => {
    const d = rule([{ type: 'interval', minutes: 5 }], [{ type: 'automation_active', automation_ids: ['r1', 'r2'], enabled: false }], [sw({ enabled: true }), sw({ toggle: true }), sw({ enabled: false, continue_on_error: true })]);
    expect(codes(d, known)).toEqual([]);
    expect(newNode('action', 'automation')).toEqual({ type: 'automation', automation_ids: [], enabled: false });
    expect(newNode('condition', 'automation_active')).toEqual({ type: 'automation_active', automation_ids: [] });
  });

  test('findings', () => {
    const at = (a: unknown) => codes(rule([{ type: 'interval', minutes: 5 }], [], [a]), known);
    expect(at(sw({ automation_ids: [], enabled: true }))).toEqual(['missing_field@actions[0].automation_ids']);
    expect(at(sw({ automation_ids: ['zz'], enabled: true }))).toEqual(['unknown_ref@actions[0].automation_ids[0]']);
    expect(at(sw({ automation_ids: ['r1', 'r1'], enabled: true }))).toEqual(['invalid_value@actions[0].automation_ids[1]']);
    expect(at(sw({}))).toEqual(['missing_field@actions[0].enabled']);
    expect(at(sw({ enabled: true, toggle: true }))).toEqual(['invalid_value@actions[0].toggle']);
    expect(codes(rule([{ type: 'interval', minutes: 5 }], [{ type: 'automation_active', automation_ids: ['r1'], toggle: true }], stop), known)).toEqual(['invalid_value@conditions[0].toggle']);
  });

  test('an action never names the rule itself, a condition may', () => {
    const d = rule([{ type: 'interval', minutes: 5 }], [{ type: 'automation_active', automation_ids: ['r1'] }], [sw({ enabled: false })]);
    d.id = 'r1';
    expect(codes(d, known)).toEqual(['invalid_value@actions[0].automation_ids[0]']);
  });

  test('only for rules of administrators', () => {
    const d = rule([{ type: 'interval', minutes: 5 }], [{ type: 'automation_active', automation_ids: ['r1'] }], [sw({ enabled: false })]);
    const issues = validateDraft(d, { refs: { ...lookup, ...known }, ownerIsAdmin: false }).map((i) => `${i.code}@${i.path}`);
    expect(issues).toEqual(['owner_not_admin@conditions[0]', 'owner_not_admin@actions[0]']);
  });

  test('summaries name the rules', () => {
    const r: SummaryRefs = { ...refs, automation: (id) => (id === 'r1' ? 'Anwesenheit Küche' : undefined) };
    expect(describeAction(r, sw({ enabled: false }) as never)).toBe('Automation Anwesenheit Küche ausschalten');
    expect(describeAction(r, sw({ enabled: true }) as never)).toBe('Automation Anwesenheit Küche einschalten');
    expect(describeAction(r, sw({ toggle: true, automation_ids: ['r1', 'zz'] }) as never)).toBe('Automation Anwesenheit Küche, (unbekannte Automation) umschalten');
    expect(describeCondition(r, { type: 'automation_active', automation_ids: ['r1'] })).toBe('Automation Anwesenheit Küche ist an');
    expect(describeCondition(r, { type: 'automation_active', automation_ids: ['r1'], enabled: false })).toBe('Automation Anwesenheit Küche ist aus');
  });
});

describe('message placeholders', () => {
  const notify = (title: string, body: string) => ({ type: 'notify', level: 'info', title, body, recipients: { admins: true } });

  test('{state:<id>} must name an existing capability; the other placeholders are free', () => {
    const d = (title: string, body: string) => rule([{ type: 'interval', minutes: 5 }], [], [notify(title, body)]);
    expect(codes(d('{device}: {value}', '{capability} {area} {time} {date} {trigger_id} {state:c-lamp} {unknown}'))).toEqual([]);
    expect(codes(d('x', '{state:c-ghost}'))).toEqual(['unknown_ref@actions[0].body']);
    expect(codes(d('{state:c-ghost} {state:c-lamp}', 'x'))).toEqual(['unknown_ref@actions[0].title']);
    // Without the capability list (not loaded) nothing is judged.
    expect(validateDraft(d('x', '{state:c-ghost}'), { refs: {} })).toEqual([]);
  });

  test('statePlaceholderIds reads the capabilities a text shows', () => {
    expect(statePlaceholderIds('{state:a1} und {state:b_2}, {state:} {device} {state:x y}')).toEqual(['a1', 'b_2']);
  });

  test('the placeholders have a description in both languages', () => {
    for (const loc of ['de', 'en'] as const) {
      setLocale(loc);
      for (const p of [...PLACEHOLDERS, 'state']) expect(t(`automations.placeholder.${p}`), `${loc} ${p}`).not.toBe(`automations.placeholder.${p}`);
    }
  });
});

describe('timers and waiting triggers', () => {
  const known = { timerExists: (id: string) => id === 't1' };
  const trig = [{ type: 'interval', minutes: 5 }];
  const act = (extra: Record<string, unknown>) => ({ type: 'timer', timer_id: 't1', action: 'start', ...extra });

  test('valid timer nodes', () => {
    const d = rule([...trig, { type: 'timer_finished', timer_id: 't1' }], [{ type: 'timer', timer_id: 't1', to: 'active' }], [act({}), act({ seconds: 90 }), act({ action: 'pause' }), act({ action: 'cancel', continue_on_error: true }), act({ action: 'finish' })]);
    expect(codes(d, known)).toEqual([]);
    expect(newNode('action', 'timer')).toEqual({ type: 'timer', timer_id: '', action: 'start' });
    expect(newNode('condition', 'timer')).toEqual({ type: 'timer', timer_id: '', to: 'active' });
    expect(newNode('trigger', 'timer_finished')).toEqual({ type: 'timer_finished', timer_id: '' });
  });

  test('findings', () => {
    const at = (a: unknown) => codes(rule(trig, [], [a]), known);
    expect(at(act({ timer_id: 'zz' }))).toEqual(['unknown_ref@actions[0].timer_id']);
    expect(at(act({ timer_id: '' }))).toEqual(['missing_field@actions[0].timer_id']);
    expect(at(act({ action: '' }))).toEqual(['missing_field@actions[0].action']);
    expect(at(act({ action: 'reset' }))).toEqual(['invalid_value@actions[0].action']);
    expect(at(act({ action: 'pause', seconds: 5 }))).toEqual(['invalid_value@actions[0].seconds']);
    expect(at(act({ seconds: -1 }))).toEqual(['invalid_value@actions[0].seconds']);
    expect(codes(rule([{ type: 'timer_finished', timer_id: 'zz' }]), known)).toEqual(['unknown_ref@triggers[0].timer_id']);
    expect(codes(rule(trig, [{ type: 'timer', timer_id: 't1', to: 'done' }]), known)).toEqual(['invalid_value@conditions[0].to']);
    expect(codes(rule(trig, [{ type: 'timer', timer_id: 't1' }]), known)).toEqual(['missing_field@conditions[0].to']);
    // Without the timer list (not loaded) nothing is judged unknown.
    expect(codes(rule(trig, [], [act({ timer_id: 'zz' })]))).toEqual([]);
  });

  test('a wait cannot await a timer or a duration; a wait on a timer state needs no timeout', () => {
    const wait = (until: unknown, extra: Record<string, unknown> = {}) => [{ type: 'wait', until, timeout_seconds: 60, ...extra }];
    expect(codes(rule(trig, [], wait({ type: 'timer_finished', timer_id: 't1' })), known)).toEqual(['invalid_value@actions[0].until']);
    expect(codes(rule(trig, [], wait({ type: 'availability', capability_id: 'c-lamp', to: 'unavailable', for_seconds: 60 })), known)).toEqual(['invalid_value@actions[0].until.for_seconds']);
    expect(codes(rule(trig, [], wait({ type: 'timer', timer_id: 't1', to: 'idle' }, { timeout_seconds: 0 })), known)).toEqual([]);
  });

  test('for_seconds of availability and health triggers', () => {
    const t = (n: Record<string, unknown>) => codes(rule([n]), known);
    expect(t({ type: 'availability', capability_id: 'c-lamp', to: 'unavailable', for_seconds: 1800 })).toEqual([]);
    expect(t({ type: 'health', kind: 'unavailable', for_seconds: 600 })).toEqual([]);
    expect(t({ type: 'availability', capability_id: 'c-lamp', to: 'unavailable', for_seconds: -1 })).toEqual(['invalid_value@triggers[0].for_seconds']);
    expect(t({ type: 'health', kind: 'unavailable', for_seconds: 7 * 86400 + 1 })).toEqual(['invalid_value@triggers[0].for_seconds']);
    expect(t({ type: 'health', kind: 'mass_outage', for_seconds: 60 })).toEqual(['invalid_value@triggers[0].for_seconds']);
    expect(t({ type: 'health', kind: 'command_unconfirmed', for_seconds: 60 })).toEqual(['invalid_value@triggers[0].for_seconds']);
  });

  test('summaries', () => {
    const r: SummaryRefs = { ...refs, timer: (id) => (id === 't1' ? 'Waschmaschine' : undefined) };
    expect(describeTrigger(r, { type: 'timer_finished', timer_id: 't1' })).toBe('Timer Waschmaschine abläuft');
    expect(describeTrigger(r, { type: 'timer_finished', timer_id: 'zz' })).toBe('Timer (unbekannter Timer) abläuft');
    expect(describeCondition(r, { type: 'timer', timer_id: 't1', to: 'paused' })).toBe('Timer Waschmaschine ist pausiert');
    expect(describeAction(r, act({ seconds: 5400 }) as never)).toBe('Timer Waschmaschine starten (1 h 30 min)');
    expect(describeAction(r, act({ action: 'finish' }) as never)).toBe('Timer Waschmaschine beenden');
    expect(describeTrigger(r, { type: 'availability', capability_id: 'c-lamp', to: 'unavailable', for_seconds: 1800 })).toContain('30 min');
    expect(describeTrigger(r, { type: 'health', kind: 'unavailable' })).not.toContain('mindestens');
  });
});

describe('relative brightness and room targets', () => {
  const known = { areaExists: (id: string) => id === 'room1' };
  const step = (extra: Record<string, unknown>) => ({ type: 'brightness_step', capability_id: 'c-lamp', step: 10, ...extra });
  const trig = [{ type: 'interval', minutes: 5 }];
  const at = (a: unknown, extra: Record<string, unknown> = {}) => codes(rule(trig, [], [a]), { ...known, ...extra });

  test('valid steps and room commands', () => {
    expect(at(step({}))).toEqual([]);
    expect(at(step({ step: -100 }))).toEqual([]);
    expect(at({ type: 'brightness_step', area_id: 'room1', step: 5, continue_on_error: true })).toEqual([]);
    expect(at({ type: 'command', area_id: 'room1', name: 'set_brightness', args: { value: 30 } })).toEqual([]);
    expect(newNode('action', 'brightness_step')).toEqual({ type: 'brightness_step', capability_id: '', step: 10 });
  });

  test('findings', () => {
    expect(at(step({ step: 0 }))).toEqual(['invalid_value@actions[0].step']);
    expect(at(step({ step: 101 }))).toEqual(['invalid_value@actions[0].step']);
    expect(at(step({ step: 2.5 }))).toEqual(['invalid_value@actions[0].step']);
    expect(at(step({ step: undefined }))).toEqual(['invalid_value@actions[0].step']);
    expect(at(step({ capability_id: '' }))).toEqual(['missing_field@actions[0].capability_id']);
    expect(at(step({ capability_id: 'zz' }))).toEqual(['unknown_ref@actions[0].capability_id']);
    expect(at(step({ area_id: 'room1' }))).toEqual(['invalid_value@actions[0].area_id']);
    expect(at(step({ capability_id: undefined, area_id: 'zz' }))).toEqual(['unknown_ref@actions[0].area_id']);
    expect(at(step({ capability_id: undefined, area_id: '' }))).toEqual(['missing_field@actions[0].area_id']);
    expect(at({ type: 'command', area_id: 'room1', name: 'lock' })).toEqual(['invalid_value@actions[0].name']);
    expect(at({ type: 'command', area_id: 'room1' })).toEqual(['missing_field@actions[0].name']);
    expect(at({ type: 'command', area_id: 'room1', capability_id: 'c-lamp', name: 'turn_off' })).toEqual(['invalid_value@actions[0].area_id']);
    expect(at({ type: 'command', area_id: 'zz', name: 'turn_off' })).toEqual(['unknown_ref@actions[0].area_id']);
    // Without the room list (not loaded) nothing is judged unknown.
    expect(codes(rule(trig, [], [{ type: 'command', area_id: 'zz', name: 'turn_off' }]))).toEqual([]);
  });

  test('a security relevant light needs the permission, as for a command', () => {
    const d = rule(trig, [], [step({ capability_id: 'c-lock' })]);
    const withLock = { ...lookup, ...known, capability: (id: string) => (id === 'c-lock' ? { security_relevant: true, require_pin: false } : lookup.capability(id)) };
    expect(validateDraft(d, { refs: withLock }).map((i) => i.code)).toEqual(['security_not_allowed']);
    d.allow_security = true;
    expect(validateDraft(d, { refs: withLock })).toEqual([]);
  });

  test('the target of a state rule is one capability', () => {
    const d = newDraft('state', 'u1');
    d.name = 'Zustand';
    d.definition = { version: 1, condition: { type: 'mode', mode_id: 'm-night' }, target: { type: 'command', area_id: 'room1', name: 'turn_off' }, else_target: null, delay_seconds: 0 };
    expect(validateDraft(d, { refs: { ...lookup, ...known } }).map((i) => `${i.code}@${i.path}`)).toEqual(['invalid_value@target.area_id']);
  });

  test('summaries', () => {
    const r: SummaryRefs = { ...refs, area: (id) => (id === 'room1' ? 'Erdgeschoss · Küche' : undefined) };
    expect(describeAction(r, step({ step: 15 }) as never)).toBe('Helligkeit +15 %: Lampe Flur');
    expect(describeAction(r, step({ step: -20, capability_id: undefined, area_id: 'room1' }) as never)).toBe('Helligkeit −20 %: alle Lichter in Erdgeschoss · Küche');
    expect(describeAction(r, { type: 'command', area_id: 'room1', name: 'turn_off' } as never)).toBe('Ausschalten: alle Lichter in Erdgeschoss · Küche');
    expect(describeAction(r, { type: 'command', area_id: 'zz', name: 'turn_off' } as never)).toContain('unbekannter Raum');
  });
});

describe('MQTT publish', () => {
  const trig = [{ type: 'interval', minutes: 5 }];
  const mqtt = (extra: Record<string, unknown>) => ({ type: 'mqtt_publish', topic: 'home/light', payload: 'on', ...extra });
  const at = (a: unknown, opts: { ownerIsAdmin?: boolean; allowSecurity?: boolean } = {}) => {
    const d = rule(trig, [], [a]);
    d.allow_security = opts.allowSecurity ?? true;
    return validateDraft(d, { refs: lookup, ownerIsAdmin: opts.ownerIsAdmin }).map((i) => `${i.code}@${i.path}`);
  };

  test('valid messages', () => {
    expect(at(mqtt({}))).toEqual([]);
    expect(at(mqtt({ payload: '', retain: true, qos: 2, continue_on_error: true }))).toEqual([]);
    expect(at(mqtt({ format: 'json', payload: '{"d":"{device}","v":"{value}","n":1}' }))).toEqual([]);
    expect(at(mqtt({ payload: '{state:c-lamp} {unknown}' }))).toEqual([]);
    expect(newNode('action', 'mqtt_publish')).toEqual({ type: 'mqtt_publish', topic: '', payload: '' });
  });

  test('findings', () => {
    expect(at(mqtt({ topic: '' }))).toEqual(['missing_field@actions[0].topic']);
    expect(at(mqtt({ topic: 'a/#' }))).toEqual(['invalid_value@actions[0].topic']);
    expect(at(mqtt({ topic: 'a/+/b' }))).toEqual(['invalid_value@actions[0].topic']);
    expect(at(mqtt({ topic: '$SYS/x' }))).toEqual(['invalid_value@actions[0].topic']);
    expect(at(mqtt({ topic: 'x'.repeat(513) }))).toEqual(['invalid_value@actions[0].topic']);
    expect(at(mqtt({ qos: 3 }))).toEqual(['invalid_value@actions[0].qos']);
    expect(at(mqtt({ qos: 0.5 }))).toEqual(['invalid_value@actions[0].qos']);
    expect(at(mqtt({ format: 'xml' }))).toEqual(['invalid_value@actions[0].format']);
    expect(at(mqtt({ payload: 'x'.repeat(65 * 1024) }))).toEqual(['invalid_value@actions[0].payload']);
    expect(at(mqtt({ payload: '{state:c-ghost}' }))).toEqual(['unknown_ref@actions[0].payload']);
  });

  test('a JSON payload must be JSON with every placeholder inside a string', () => {
    expect(at(mqtt({ format: 'json', payload: 'on' }))).toEqual(['invalid_value@actions[0].payload']);
    expect(at(mqtt({ format: 'json', payload: '{"t": {value}}' }))).toEqual(['invalid_value@actions[0].payload']);
    expect(at(mqtt({ format: 'text', payload: '{"t": {value}}' }))).toEqual([]);
  });

  test('only for rules of administrators, and only with the security permission', () => {
    expect(at(mqtt({}), { ownerIsAdmin: false })).toEqual(['owner_not_admin@actions[0]']);
    expect(at(mqtt({}), { allowSecurity: false })).toEqual(['security_not_allowed@actions[0]']);
  });

  test('topics of the core are refused (those of plugins by the core)', () => {
    expect(at(mqtt({ topic: 'smarthome/x' }))).toEqual(['invalid_value@actions[0].topic']);
    expect(at(mqtt({ topic: 'homesphere' }))).toEqual(['invalid_value@actions[0].topic']);
    expect(at(mqtt({ topic: 'smarthomex/x' }))).toEqual([]);
  });

  test('summary', () => {
    expect(describeAction(refs, mqtt({}) as never)).toBe('MQTT-Nachricht an home/light');
  });
});
