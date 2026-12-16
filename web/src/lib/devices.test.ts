// @vitest-environment happy-dom
import { beforeEach, expect, test } from 'vitest';
import { formatEvent, lightLikeGroup } from './devices';
import { locale, t } from './i18n';

beforeEach(() => locale.set('de'));

// Local time, so the expected "10:31" does not depend on the machine's zone.
const at = new Date(2026, 10, 21, 10, 31).toISOString();

test('formatEvent names the last event and its time', () => {
  expect(formatEvent({ reported: { event: 'double_press', seq: 3 }, reported_at: at }, t)).toBe(
    'Zuletzt: Doppelt gedrückt, 10:31'
  );
  expect(formatEvent({ reported: { event: 'press', seq: 1 }, reported_at: at }, t)).toBe('Zuletzt: Gedrückt, 10:31');
  expect(formatEvent({ reported: { event: 'long_press', seq: 1 }, reported_at: at }, t)).toBe('Zuletzt: Lang gedrückt, 10:31');
});

test('formatEvent shows unknown event names raw and handles missing data', () => {
  expect(formatEvent({ reported: { event: 'rotate_left', seq: 1 }, reported_at: at }, t)).toBe('Zuletzt: rotate_left, 10:31');
  expect(formatEvent({ reported: { event: 'none', seq: 1 }, reported_at: at }, t)).toBe('Zuletzt: none, 10:31');
  expect(formatEvent({ reported: { event: 'press', seq: 1 }, reported_at: null }, t)).toBe('Zuletzt: Gedrückt');
  expect(formatEvent({ reported: {}, reported_at: at }, t)).toBe('');
  expect(formatEvent({ reported: null, reported_at: null }, t)).toBe('');
});

test('formatEvent speaks English', () => {
  locale.set('en');
  expect(formatEvent({ reported: { event: 'double_press', seq: 2 }, reported_at: at }, t)).toMatch(/^Last: Double pressed, 10:31/);
});

test('formatEvent names a lock event with how the lock was operated', () => {
  expect(formatEvent({ reported: { event: 'unlocked', seq: 4, source: 'keypad' }, reported_at: at }, t)).toBe('Zuletzt: Aufgesperrt · Tastenfeld, 10:31');
  expect(formatEvent({ reported: { event: 'jammed', seq: 5 }, reported_at: at }, t)).toBe('Zuletzt: Schloss blockiert, 10:31');
  expect(formatEvent({ reported: { event: 'locked', seq: 6, source: 'unspecified' }, reported_at: at }, t)).toBe('Zuletzt: Zugesperrt, 10:31');
});

test('formatEvent counts the detents of a wheel event', () => {
  expect(formatEvent({ reported: { event: 'rotate_cw', seq: 2, steps: 3 }, reported_at: at }, t)).toBe('Zuletzt: Rechts gedreht · 3 Schritte, 10:31');
  expect(formatEvent({ reported: { event: 'rotate_ccw', seq: 3, steps: 1 }, reported_at: at }, t)).toBe('Zuletzt: Links gedreht, 10:31');
});

test('a group is operated like a light when it is one or when it offers brightness or colour', () => {
  expect(lightLikeGroup({ type: 'light', commands: ['turn_on', 'turn_off', 'toggle'] })).toBe(true);
  // mixed members: typed switch by the core, but the lights in it dim (the group "Ambiente")
  expect(lightLikeGroup({ type: 'switch', commands: ['turn_on', 'turn_off', 'toggle', 'set_brightness', 'set_color_temp', 'set_color'] })).toBe(true);
  expect(lightLikeGroup({ type: 'switch', commands: ['turn_on', 'turn_off', 'toggle', 'set_color'] })).toBe(true);
  // plain switches and contact groups stay what they are
  expect(lightLikeGroup({ type: 'switch', commands: ['turn_on', 'turn_off', 'toggle'] })).toBe(false);
  expect(lightLikeGroup({ type: 'switch' })).toBe(false);
  expect(lightLikeGroup({ type: 'binary_sensor', commands: [] })).toBe(false);
});
