import { describe, expect, test } from 'vitest';
import type { CapabilityState } from '$lib/devices';
import type { Device } from '$lib/devices';
import { aggregated, average, isActive } from './aggregate';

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
    ['cover', { position: 40 }, { position: 0 }],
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
    expect(isActive('desk', st({ position: 100 }))).toBe(false);
  });
});

describe('the cover chip ("x offen")', () => {
  test('a cover on its way counts as open; one without a position is closed', () => {
    expect(isActive('cover', st({ state: 'opening' }))).toBe(true);
    expect(isActive('cover', st({ state: 'closing', position: 0 }))).toBe(true);
    expect(isActive('cover', st({}))).toBe(false);
  });

  const cap = (id: string, display_type: string) => ({ id, key: id, display_type, level: 'control' }) as unknown as Device['capabilities'][number];
  const device = (id: string, ...caps: Device['capabilities']) => ({ id, is_group: false, area: null, capabilities: caps }) as unknown as Device;

  test('counts every window covering, not garage doors, gates, desks or lights', () => {
    const devs = [
      device('a', cap('c1', 'shade'), cap('c2', 'blind'), cap('c3', 'cover')),
      device('b', cap('c4', 'curtain'), cap('c5', 'awning'), cap('c6', 'window_cover')),
      device('c', cap('c7', 'garage'), cap('c8', 'gate'), cap('c9', 'desk'), cap('c10', 'light'))
    ];
    const got = aggregated({ type: 'info_count', config: { display_type: 'cover' } }, devs).map((b) => b.cap.id);
    expect(got).toEqual(['c1', 'c2', 'c3', 'c4', 'c5', 'c6']);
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
