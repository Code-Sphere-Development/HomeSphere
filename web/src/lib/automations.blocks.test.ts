import { beforeEach, describe, expect, test } from 'vitest';
import {
  describeAction,
  describeCondition,
  newDraft,
  newNode,
  simulatedTrigger,
  validateDraft,
  type CapRef,
  type Draft,
  type SummaryRefs
} from './automations';
import { setLocale } from './i18n';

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

// Used by the later blocks of this file.
export { codes, describeAction, lookup, refs, rule };
