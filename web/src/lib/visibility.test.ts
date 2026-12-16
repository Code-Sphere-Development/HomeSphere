import { describe, expect, it } from 'vitest';
import { isVisible, stateValue, visibleIfOf, type VisibleIf } from './visibility';

const st = (reported: unknown, availability = 'available') => ({ availability, reported });
const cond = (op: VisibleIf['op'], value: VisibleIf['value']): VisibleIf => ({ capability_id: 'c', op, value });

describe('stateValue', () => {
  it('reads value, on, locked, state and mode', () => {
    expect(stateValue({ value: 21.5 })).toBe(21.5);
    expect(stateValue({ on: true })).toBe('on');
    expect(stateValue({ on: false })).toBe('off');
    expect(stateValue({ locked: true })).toBe('locked');
    expect(stateValue({ mode: 'heat' })).toBe('heat');
    expect(stateValue({})).toBeUndefined();
    expect(stateValue(null)).toBeUndefined();
  });
});

describe('isVisible', () => {
  it('shows without a condition', () => {
    expect(isVisible(undefined, undefined)).toBe(true);
  });
  it('compares text without case and booleans as on/off', () => {
    expect(isVisible(cond('eq', 'ON'), st({ on: true }))).toBe(true);
    expect(isVisible(cond('eq', true), st({ on: true }))).toBe(true);
    expect(isVisible(cond('ne', 'on'), st({ on: true }))).toBe(false);
    expect(isVisible(cond('eq', 'home'), st({ value: 'Home' }))).toBe(true);
  });
  it('compares numbers numerically', () => {
    expect(isVisible(cond('gt', 20), st({ value: 21.5 }))).toBe(true);
    expect(isVisible(cond('lt', 20), st({ value: 21.5 }))).toBe(false);
    expect(isVisible(cond('eq', 5), st({ value: '5.0' }))).toBe(true);
    expect(isVisible(cond('gt', 5), st({ value: 'warm' }))).toBe(false);
  });
  it('hides without a state, when unavailable or without a comparable value', () => {
    expect(isVisible(cond('ne', 'on'), undefined)).toBe(false);
    expect(isVisible(cond('eq', 'on'), st({ on: true }, 'unavailable'))).toBe(false);
    expect(isVisible(cond('ne', 'on'), st({}))).toBe(false);
  });
});

describe('visibleIfOf', () => {
  it('accepts a well-formed condition only', () => {
    expect(visibleIfOf({ visible_if: { capability_id: 'a', op: 'gt', value: 3 } })).toEqual({ capability_id: 'a', op: 'gt', value: 3 });
    expect(visibleIfOf({})).toBeUndefined();
    expect(visibleIfOf({ visible_if: { capability_id: '', op: 'eq', value: 1 } })).toBeUndefined();
    expect(visibleIfOf({ visible_if: { capability_id: 'a', op: 'like', value: 1 } })).toBeUndefined();
    expect(visibleIfOf({ visible_if: { capability_id: 'a', op: 'eq', value: null } })).toBeUndefined();
  });
});

describe('the timer helper (a select reporting option, duration, remaining, finishes_at)', () => {
  const timer = (option: string) => st({ option, duration: 5400, remaining: 1200, finishes_at: '2026-12-16T12:00:00Z' });
  it('delivers its state', () => {
    expect(stateValue({ option: 'active', duration: 5400, remaining: 1200 })).toBe('active');
    expect(stateValue({ option: 'paused', duration: 5400, remaining: 1200 })).toBe('paused');
  });
  it('"runs" is active only; "runs or paused" is not idle', () => {
    expect(isVisible(cond('eq', 'active'), timer('active'))).toBe(true);
    expect(isVisible(cond('eq', 'active'), timer('paused'))).toBe(false);
    expect(isVisible(cond('eq', 'active'), timer('idle'))).toBe(false);
    expect(isVisible(cond('ne', 'idle'), timer('active'))).toBe(true);
    expect(isVisible(cond('ne', 'idle'), timer('paused'))).toBe(true);
    expect(isVisible(cond('ne', 'idle'), timer('idle'))).toBe(false);
  });
});
