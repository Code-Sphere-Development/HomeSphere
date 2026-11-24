import { describe, expect, test } from 'vitest';
import type { CapabilityState } from '$lib/devices';
import { average, isActive } from './aggregate';

const st = (reported: unknown, availability = 'available'): CapabilityState => ({
  availability,
  reported,
  reported_at: null,
  desired: null,
  desired_at: null,
  pending: false,
  unconfirmed: false
});

describe('isActive: the fixed "active" table', () => {
  const table: [string, unknown, unknown][] = [
    // display type, an active state, an inactive state
    ['light', { on: true, brightness: 40 }, { on: false }],
    ['switch', { on: true }, { on: false }],
    ['door', { on: true }, { on: false }],
    ['window', { on: true }, { on: false }],
    ['motion', { on: true }, { on: false }],
    ['water', { on: true }, { on: false }],
    ['lock', { locked: false }, { locked: true }],
    ['media_player', { on: true, playing: true }, { on: true, playing: false }]
  ];
  for (const [dt, on, off] of table) {
    test(dt, () => {
      expect(isActive(dt, st(on))).toBe(true);
      expect(isActive(dt, st(off))).toBe(false);
      expect(isActive(dt, st(null))).toBe(false); // nothing reported yet
      expect(isActive(dt, st(on, 'unavailable'))).toBe(false); // an unreachable device counts as nothing
    });
  }

  test('a media player that is off is not active, even with a stale playing flag (as its tile shows "Aus")', () => {
    expect(isActive('media_player', st({ on: false, playing: true }))).toBe(false);
  });

  test('a display type outside the table is never active', () => {
    expect(isActive('temperature', st({ on: true, value: 21 }))).toBe(false);
    expect(isActive('cover', st({ position: 100 }))).toBe(false);
  });
});

describe('average', () => {
  test('of nothing is null', () => expect(average([])).toBeNull());
  test('of numbers is their mean', () => {
    expect(average([20, 22])).toBe(21);
    expect(average([21.5])).toBe(21.5);
  });
  test('ignores values that are not finite numbers', () => {
    expect(average([20, Number.NaN, 22, Number.POSITIVE_INFINITY])).toBe(21);
    expect(average([Number.NaN])).toBeNull();
  });
});
