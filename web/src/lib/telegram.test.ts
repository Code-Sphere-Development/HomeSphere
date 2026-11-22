import { describe, expect, test } from 'vitest';
import { botLink, codeExpired, minutesLeft, startCommand } from './telegram';

describe('telegram helpers', () => {
  test('start command carries the code', () => {
    expect(startCommand('ABC234DEF5')).toBe('/start ABC234DEF5');
  });
  test('bot link only for safe names and codes', () => {
    expect(botLink('home_bot', 'ABC234DEF5')).toBe('https://t.me/home_bot?start=ABC234DEF5');
    expect(botLink('', 'ABC234DEF5')).toBe('');
    expect(botLink('home bot/../x', 'ABC234DEF5')).toBe('');
    expect(botLink('home_bot', 'A&b=1')).toBe('');
  });
  test('minutes left round up and never go negative', () => {
    const now = new Date('2026-01-01T12:00:00Z');
    expect(minutesLeft('2026-01-01T12:10:00Z', now)).toBe(10);
    expect(minutesLeft('2026-01-01T12:00:30Z', now)).toBe(1);
    expect(minutesLeft('2026-01-01T11:00:00Z', now)).toBe(0);
    expect(minutesLeft('garbage', now)).toBe(0);
  });
});

test('an expired code stops the polling (and shows as expired)', () => {
  const now = new Date('2026-01-01T12:00:00Z');
  expect(codeExpired('2026-01-01T12:00:01Z', now)).toBe(false);
  expect(codeExpired('2026-01-01T12:00:00Z', now)).toBe(true);
  expect(codeExpired('garbage', now)).toBe(true);
});
