import { expect, test } from 'vitest';
import { MAX_REFRESH_MS, MIN_REFRESH_MS, refreshDelay } from './refresh';

const hour = 3_600_000;

test('refreshDelay uses expires_in, not the client clock', () => {
  const serverNow = Date.parse('2026-11-23T10:00:00Z');
  const expiresAt = new Date(serverNow + 12 * hour).toISOString();
  // The client's clock runs a day ahead: expires_at looks past.
  const skewed = serverNow + 24 * hour;
  expect(refreshDelay({ expires_in: 12 * 3600, expires_at: expiresAt }, skewed)).toBe(12 * hour - 60_000);
  // And a day behind: expires_at looks far away.
  expect(refreshDelay({ expires_in: 3600, expires_at: expiresAt }, serverNow - 24 * hour)).toBe(hour - 60_000);
});

test('refreshDelay is clamped', () => {
  expect(refreshDelay({ expires_in: 10 })).toBe(MIN_REFRESH_MS);
  expect(refreshDelay({ expires_in: 48 * 3600 })).toBe(MAX_REFRESH_MS);
  // An older core without expires_in, with a skewed clock: no tight loop.
  expect(refreshDelay({ expires_at: new Date(Date.now() - hour).toISOString() })).toBe(MIN_REFRESH_MS);
  expect(refreshDelay({})).toBe(MAX_REFRESH_MS);
});
